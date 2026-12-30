package fieldmw

import (
	"bufio"
	"bytes"
	"log/slog"
	"net"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

const permissionVersionHeader = "X-Permission-Version"

// Middleware loads effective field access and the tenant permission version,
// enforces protected-field write permissions and filters 2xx JSON response
// payloads before they are sent to the client.
func Middleware(loader fieldperm.AccessLoader, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := auth.ActorFrom(c.Request.Context())
		if !ok {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "authentication required")
			c.Abort()
			return
		}

		ctx := c.Request.Context()
		access, err := loader.EffectiveFieldAccess(ctx, actor.TenantID, actor.UserID, actor.OrgID, actor.RoleIDs, actor.IsSuperAdmin)
		if err != nil {
			log.Error("load effective field access failed", "error", err, "user_id", actor.UserID)
			httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "failed to load field permissions")
			c.Abort()
			return
		}
		version, err := loader.PermissionVersion(ctx, actor.TenantID)
		if err != nil {
			log.Error("load permission version failed", "error", err, "tenant_id", actor.TenantID)
			httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "failed to load permission version")
			c.Abort()
			return
		}

		actor.PermissionVersion = version
		ctx = auth.WithActor(ctx, actor)
		ctx = fieldperm.WithAccess(ctx, access)
		c.Request = c.Request.WithContext(ctx)

		c.Header(permissionVersionHeader, strconv.FormatInt(version, 10))

		if err := fieldperm.CheckWriteRequest(access, c.Request.Method, c.Request.URL.Path); err != nil {
			httpx.Error(c, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN", err.Error())
			c.Abort()
			return
		}

		original := c.Writer
		buffer := newBufferWriter(original)
		c.Writer = buffer
		defer func() {
			if c.Writer == buffer {
				c.Writer = original
			}
		}()

		c.Next()

		c.Writer = original
		if !buffer.Written() && !buffer.HeaderWritten() {
			return
		}
		status := buffer.Status()
		body := buffer.Body()
		if status >= http.StatusOK && status < http.StatusMultipleChoices && len(body) > 0 {
			if filtered, changed := fieldperm.FilterEnvelope(access, c.Request.URL.Path, body); changed {
				original.Header().Del("Content-Length")
				original.WriteHeader(status)
				original.WriteHeaderNow()
				_, _ = original.Write(filtered)
				return
			}
		}
		original.WriteHeader(status)
		original.WriteHeaderNow()
		if len(body) > 0 {
			_, _ = original.Write(body)
		}
	}
}

type bufferWriter struct {
	gin.ResponseWriter
	status    int
	body      bytes.Buffer
	written   bool
	headerSet bool
}

func newBufferWriter(original gin.ResponseWriter) *bufferWriter {
	return &bufferWriter{ResponseWriter: original, status: http.StatusOK}
}

func (w *bufferWriter) WriteHeader(code int) {
	if code > 0 && !w.written {
		w.status = code
		w.headerSet = true
	}
}

func (w *bufferWriter) WriteHeaderNow() {
	if !w.written && w.status == 0 {
		w.status = http.StatusOK
	}
	w.written = true
}

func (w *bufferWriter) Write(data []byte) (int, error) {
	if !w.written {
		w.WriteHeaderNow()
	}
	return w.body.Write(data)
}

func (w *bufferWriter) WriteString(data string) (int, error) {
	if !w.written {
		w.WriteHeaderNow()
	}
	return w.body.WriteString(data)
}

func (w *bufferWriter) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *bufferWriter) Size() int {
	if !w.written {
		return -1
	}
	return w.body.Len()
}

func (w *bufferWriter) Written() bool {
	return w.written
}

func (w *bufferWriter) HeaderWritten() bool {
	return w.headerSet || w.written
}

func (w *bufferWriter) Body() []byte {
	return w.body.Bytes()
}

func (w *bufferWriter) Flush() {}

func (w *bufferWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.ResponseWriter.Hijack()
}

func (w *bufferWriter) CloseNotify() <-chan bool {
	return w.ResponseWriter.CloseNotify()
}

func (w *bufferWriter) Pusher() http.Pusher {
	return w.ResponseWriter.Pusher()
}

var _ gin.ResponseWriter = (*bufferWriter)(nil)
