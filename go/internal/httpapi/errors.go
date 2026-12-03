package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/domain"
)

// apiError 是统一的错误响应体：{"code": "...", "message": "..."}。
// 与 Java 的 ApiExceptionHandler#ApiError 一致，前端的 `data.message || data.error` 能直接取到。
type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// 业务错误：用哨兵值而不是层层包装，HTTP 层只在一处做映射。
var (
	errUnauthorized   = errors.New("缺少或无效的身份令牌")
	errRateLimited    = errors.New("说得太快了，缓一下再继续")
	errNotImplemented = errors.New("这一部分在 Go 骨架里还没接")
)

// writeJSON 输出 JSON。序列化失败说明结构写错了，只能记日志——此时响应头已经发出。
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("响应序列化失败", "err", err)
	}
}

// writeError 把错误映射成状态码。映射规则与 Java 版逐条对齐：
// 不存在一律 404（包括"不是你的会话"），状态冲突 409，参数问题 422。
func writeError(w http.ResponseWriter, err error) {
	var invalid domain.ErrInvalid
	var conflict domain.ErrConflict
	var missing domain.ErrNotFoundMsg
	switch {
	case errors.As(err, &missing):
		writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: missing.Msg})
	case errors.As(err, &invalid):
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: invalid.Msg})
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, apiError{Code: "CONFLICT", Message: conflict.Msg})
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, agent.ErrWrongDoor),
		errors.Is(err, agent.ErrFreeNotFound):
		writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: "会话不存在"})
	case errors.Is(err, agent.ErrConfirmNotAllowed):
		writeJSON(w, http.StatusConflict, apiError{Code: "CONFLICT", Message: err.Error()})
	case errors.Is(err, agent.ErrFreeStopped):
		writeJSON(w, http.StatusConflict, apiError{Code: "CONFLICT", Message: err.Error()})
	case errors.Is(err, agent.ErrMessageTooLong), errors.Is(err, agent.ErrNothingToSay):
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
	case errors.Is(err, errUnauthorized):
		writeJSON(w, http.StatusUnauthorized, apiError{Code: "UNAUTHORIZED", Message: err.Error()})
	case errors.Is(err, errRateLimited):
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, apiError{Code: "TOO_MANY_REQUESTS", Message: err.Error()})
	case errors.Is(err, errNotImplemented):
		writeJSON(w, http.StatusNotImplemented, apiError{Code: "NOT_IMPLEMENTED", Message: err.Error()})
	default:
		// 兜底：不把内部错误原文吐给用户（可能含 SQL 或路径），只留日志。
		slog.Error("未处理的接口错误", "err", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Code: "INTERNAL", Message: "服务暂时不可用"})
	}
}

// decodeJSON 读请求体。空体当 {} 处理——Java 那边大量接口用 @RequestBody(required = false)。
func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(r.Body)
	// 不启用 DisallowUnknownFields：Spring 默认忽略未知字段，
	// Go 这边若更严格，同一个前端换后端就会 422——两侧行为要一致才能对比。
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}
