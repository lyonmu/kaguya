package code

import (
	"errors"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
)

var (
	ChatGPTUnavailable   = Response{Code: 106007, Message: "ChatGPT 授权服务尚未就绪"}
	ChatGPTLoginBusy     = Response{Code: 106008, Message: "已有 ChatGPT 登录正在进行"}
	ChatGPTLoginMissing  = Response{Code: 106009, Message: "登录请求不存在或已过期"}
	ChatGPTLoginRequired = Response{Code: 106010, Message: "请重新登录 ChatGPT"}
	ChatGPTPlanDisabled  = Response{Code: 106011, Message: "尚未授权使用 ChatGPT 套餐"}
	ChatGPTLimit         = Response{Code: 106012, Message: "已达到应用或套餐用量上限，请前往 ChatGPT 设置管理用量"}
	ChatGPTRefresh       = Response{Code: 106016, Message: "ChatGPT 登录续期失败，请检查网络后重试。如果持续失败，请重新登录。"}
	ChatGPTTemporary     = Response{Code: 106013, Message: "ChatGPT 服务暂不可用，请稍后重试"}
	ChatGPTModel         = Response{Code: 106014, Message: "ChatGPT 模型或参数不可用，请刷新模型列表"}
	ChatGPTAccess        = Response{Code: 106015, Message: "当前 ChatGPT 账户或工作区未允许此操作"}
)

// ChatGPTFailure 仅映射已知错误，绝不透传上游正文。
func ChatGPTFailure(err error) (Response, bool) {
	switch {
	case errors.Is(err, chatgpt.ErrUnavailable):
		return ChatGPTUnavailable, true
	case errors.Is(err, chatgpt.ErrBusy):
		return ChatGPTLoginBusy, true
	case errors.Is(err, chatgpt.ErrMissing):
		return ChatGPTLoginMissing, true
	case errors.Is(err, chatgpt.ErrLogin):
		return ChatGPTLoginRequired, true
	case errors.Is(err, chatgpt.ErrPlan):
		return ChatGPTPlanDisabled, true
	case errors.Is(err, chatgpt.ErrLimit):
		return ChatGPTLimit, true
	case errors.Is(err, chatgpt.ErrRefresh):
		resp := ChatGPTRefresh
		var forbidden *chatgpt.RefreshForbidden
		if errors.As(err, &forbidden) {
			resp.Message = forbidden.Error()
		}
		return resp, true
	case errors.Is(err, chatgpt.ErrService):
		return ChatGPTTemporary, true
	case errors.Is(err, chatgpt.ErrModel):
		return ChatGPTModel, true
	case errors.Is(err, chatgpt.ErrAccess):
		return ChatGPTAccess, true
	}
	return Response{}, false
}
