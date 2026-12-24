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
	before := toRequestResponse(request)

	final, err := h.requests.ApproveByID(ctx, request.ID, actor, comment)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if !final {
		updated, getErr := h.requests.Get(ctx, request.ID)
		if getErr != nil {
			h.handleError(c, getErr)
			return
		}
		recordAudit(c, h.audit, "approval.request.approve", "approval_request", request.ID, before, toRequestResponse(updated))
		httpx.OK(c, toRequestResponse(updated))
		return
	}

	h.runExecution(c, request, actor.UserID, "approval.request.approve", before, func(ctx context.Context) error {
		return executor.ExecuteApproved(ctx, request.DocumentID, request.ID)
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
	before := toRequestResponse(request)

	if err := h.requests.RejectByID(ctx, request.ID, actor, comment); err != nil {
		h.handleError(c, err)
		return
	}

	h.runExecution(c, request, actor.UserID, "approval.request.reject", before, func(ctx context.Context) error {
		return executor.ExecuteRejected(ctx, request.DocumentID, request.ID)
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
	before := toRequestResponse(request)

	if err := h.requests.CancelByID(ctx, request.ID, actor.UserID, comment); err != nil {
		h.handleError(c, err)
		return
	}

	h.runExecution(c, request, actor.UserID, "approval.request.cancel", before, func(ctx context.Context) error {
		if cancelExecutor, ok := executor.(app.CancelExecutor); ok {
			return cancelExecutor.ExecuteCancelled(ctx, request.DocumentID, request.ID)
		}
		return executor.ExecuteRejected(ctx, request.DocumentID, request.ID)
	})
}

func (h *Handler) executeRequest(c *gin.Context) {
	request, executor, ok := h.loadExecutableRequest(c)
	if !ok {
		return
	}
	if request.Status != domain.RequestApproved {
		h.handleError(c, domain.ErrInvalidStatus)
		return
	}
	if request.ExecutionStatus == domain.ExecutionExecuted {
		httpx.OK(c, toRequestResponse(request))
		return
	}

	ctx := c.Request.Context()
	actor := actorFromContext(ctx)
	before := toRequestResponse(request)

	h.runExecution(c, request, actor.UserID, "approval.request.execute", before, func(ctx context.Context) error {
		return executor.ExecuteApproved(ctx, request.DocumentID, request.ID)
	})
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
