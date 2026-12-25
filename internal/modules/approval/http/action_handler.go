package approvalhttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

const codeExecutorNotFound = "APPROVAL_EXECUTOR_NOT_FOUND"

func (h *Handler) approveRequest(c *gin.Context) {
	request, executor, ok := h.loadExecutableRequest(c)
	if !ok {
		return
	}
	comment, ok := parseActionComment(c)
	if !ok {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid approval payload")
		return
	}

	ctx := c.Request.Context()
	actor := actorFromContext(ctx)

	h.runWithActionLock(c, request.ID, func(ctx context.Context) error {
		current, err := h.requests.Get(ctx, request.ID)
		if err != nil {
			return err
		}
		before := toRequestResponse(current)

		final, err := h.requests.ApproveByID(ctx, current.ID, actor, comment)
		if err != nil {
			return err
		}
		if !final {
			updated, err := h.requests.Get(ctx, current.ID)
			if err != nil {
				return err
			}
			recordAudit(c, h.audit, "approval.request.approve", "approval_request", current.ID, before, toRequestResponse(updated))
			httpx.OK(c, toRequestResponse(updated))
			return nil
		}

		h.runExecution(c, current, actor.UserID, "approval.request.approve", before, func(ctx context.Context) error {
			return executor.ExecuteApproved(ctx, current.DocumentID, current.ID)
		})
		return nil
	})
}

func (h *Handler) rejectRequest(c *gin.Context) {
	request, executor, ok := h.loadExecutableRequest(c)
	if !ok {
		return
	}
	comment, ok := parseActionComment(c)
	if !ok {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid rejection payload")
		return
	}
	if comment == "" {
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "rejection reason is required")
		return
	}

	ctx := c.Request.Context()
	actor := actorFromContext(ctx)

	h.runWithActionLock(c, request.ID, func(ctx context.Context) error {
		current, err := h.requests.Get(ctx, request.ID)
		if err != nil {
			return err
		}
		before := toRequestResponse(current)

		if err := h.requests.RejectByID(ctx, current.ID, actor, comment); err != nil {
			return err
		}

		h.runExecution(c, current, actor.UserID, "approval.request.reject", before, func(ctx context.Context) error {
			return executor.ExecuteRejected(ctx, current.DocumentID, current.ID)
		})
		return nil
	})
}

func (h *Handler) cancelRequest(c *gin.Context) {
	request, executor, ok := h.loadExecutableRequest(c)
	if !ok {
		return
	}
	comment, ok := parseActionComment(c)
	if !ok {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid cancellation payload")
		return
	}
	if comment == "" {
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "cancellation reason is required")
		return
	}

	ctx := c.Request.Context()
	actor := actorFromContext(ctx)

	h.runWithActionLock(c, request.ID, func(ctx context.Context) error {
		current, err := h.requests.Get(ctx, request.ID)
		if err != nil {
			return err
		}
		if guard, ok := executor.(app.CancelGuard); ok {
			if err := guard.ValidateCancel(ctx, current.DocumentID, current.ID); err != nil {
				return err
			}
		}
		before := toRequestResponse(current)

		if err := h.requests.CancelByID(ctx, current.ID, actor.UserID, comment); err != nil {
			return err
		}

		h.runExecution(c, current, actor.UserID, "approval.request.cancel", before, func(ctx context.Context) error {
			if cancelExecutor, ok := executor.(app.CancelExecutor); ok {
				return cancelExecutor.ExecuteCancelled(ctx, current.DocumentID, current.ID)
			}
			return executor.ExecuteRejected(ctx, current.DocumentID, current.ID)
		})
		return nil
	})
}

func (h *Handler) executeRequest(c *gin.Context) {
	request, executor, ok := h.loadExecutableRequest(c)
	if !ok {
		return
	}

	ctx := c.Request.Context()
	actor := actorFromContext(ctx)

	h.runWithActionLock(c, request.ID, func(ctx context.Context) error {
		current, err := h.requests.Get(ctx, request.ID)
		if err != nil {
			return err
		}
		if current.Status != domain.RequestApproved {
			return domain.ErrInvalidStatus
		}
		if current.ExecutionStatus == domain.ExecutionExecuted {
			httpx.OK(c, toRequestResponse(current))
			return nil
		}
		before := toRequestResponse(current)

		h.runExecution(c, current, actor.UserID, "approval.request.execute", before, func(ctx context.Context) error {
			return executor.ExecuteApproved(ctx, current.DocumentID, current.ID)
		})
		return nil
	})
}

// runWithActionLock reloads the request and executes the action under a
// database-scoped lock on the request, so approve/execute/cancel cannot
// interleave finance side effects with another action's status transition.
func (h *Handler) runWithActionLock(c *gin.Context, requestID string, fn func(ctx context.Context) error) {
	ctx := c.Request.Context()
	err := h.requests.WithActionLock(ctx, requestID, func() error {
		if err := fn(ctx); err != nil {
			h.handleError(c, err)
		}
		return nil
	})
	if err != nil {
		h.log.Error("lock approval action failed",
			"request_id", requestID,
			"error", err,
		)
		if !c.Writer.Written() {
			h.handleError(c, err)
		}
	}
}

func (h *Handler) loadExecutableRequest(c *gin.Context) (*domain.Request, app.Executor, bool) {
	request, err := h.requests.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return nil, nil, false
	}
	executor, ok := h.executors.Get(request.DocumentType)
	if !ok {
		httpx.Error(c, http.StatusBadRequest, codeExecutorNotFound, "approval executor not found")
		return nil, nil, false
	}
	return request, executor, true
}

func (h *Handler) runExecution(
	c *gin.Context,
	request *domain.Request,
	actorID, auditAction string,
	before requestResponse,
	run func(context.Context) error,
) {
	ctx := c.Request.Context()
	status := domain.ExecutionExecuted
	errMsg := ""
	if err := run(ctx); err != nil {
		status = domain.ExecutionFailed
		errMsg = err.Error()
		h.log.Error("approval executor failed",
			"request_id", request.ID,
			"document_type", string(request.DocumentType),
			"document_id", request.DocumentID,
			"error", err,
		)
	}

	if err := h.requests.MarkExecution(ctx, request.ID, status, errMsg, actorID); err != nil {
		h.log.Error("mark approval execution failed",
			"request_id", request.ID,
			"status", status,
			"error", err,
		)
		h.handleError(c, err)
		return
	}

	updated, err := h.requests.Get(ctx, request.ID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	recordAudit(c, h.audit, auditAction, "approval_request", request.ID, before, toRequestResponse(updated))
	httpx.OK(c, toRequestResponse(updated))
}

func actorFromContext(ctx context.Context) domain.Actor {
	actor, _ := auth.ActorFrom(ctx)
	return domain.Actor{UserID: actor.UserID, IsSuperAdmin: actor.IsSuperAdmin}
}

func parseActionComment(c *gin.Context) (string, bool) {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return "", true
	}
	var payload struct {
		Comment string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil {
		if errors.Is(err, io.EOF) {
			return "", true
		}
		return "", false
	}
	return strings.TrimSpace(payload.Comment), true
}
