package agent

import (
	"context"
	"errors"
	"net"
	"net/http"

	"charm.land/fantasy"
	agentruntime "github.com/lyonmu/kaguya/internal/agent/runtime"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatturn"
)

var (
	errIncompleteStream = errors.New("model stream did not finish normally")
	errOutputLimit      = errors.New("model output limit reached")
)

// 仅保存本地定义的分类。上游正文、错误字符串和任意 finish_reason 均不可持久化或回传。
func turnFailureReason(status kaguyachatturn.Status, err error) string {
	switch {
	case status == kaguyachatturn.StatusCanceled:
		return "user_stop"
	case errors.Is(err, ErrContextBudgetExceeded):
		return "context_budget"
	case errors.Is(err, ErrReferenceReadFailure):
		return "reference_failed"
	case errors.Is(err, ErrCompactionIncomplete):
		return "summary_incomplete"
	case errors.Is(err, ErrCompactionFailed):
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, agentruntime.ErrStreamIdle) {
			return "summary_timeout"
		}
		if status == kaguyachatturn.StatusInterrupted {
			return "summary_interrupted"
		}
		return "summary_failed"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, agentruntime.ErrStreamIdle):
		return "model_timeout"
	case status == kaguyachatturn.StatusInterrupted:
		return "request_interrupted"
	case errors.Is(err, errOutputLimit):
		return "output_limit"
	case errors.Is(err, errIncompleteStream):
		return "stream_incomplete"
	}
	var provider *fantasy.ProviderError
	if errors.As(err, &provider) {
		switch provider.StatusCode {
		case http.StatusTooManyRequests:
			return "provider_rate_limit"
		case http.StatusUnauthorized, http.StatusForbidden:
			return "provider_access"
		case http.StatusPaymentRequired:
			return "provider_quota"
		case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			return "provider_request"
		}
		if provider.IsRetryable() {
			return "provider_unavailable"
		}
	}
	var network net.Error
	if errors.As(err, &network) || fantasy.IsTransportError(err) {
		return "network_failed"
	}
	return "generation_failed"
}
