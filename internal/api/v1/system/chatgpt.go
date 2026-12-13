package system

import (
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	dtocode "github.com/lyonmu/kaguya/internal/dto/code"
	"github.com/lyonmu/kaguya/internal/global"
	servicesystem "github.com/lyonmu/kaguya/internal/service/system"
)

type ChatGPTLoginRequest struct {
	ProviderName string `json:"provider_name"`
	ProviderID   string `json:"provider_id"`
}
type ChatGPTAccountResponse struct {
	Status       string `json:"status"`
	Email        string `json:"email"`
	PlanEnabled  bool   `json:"plan_enabled"`
	CanAuthorize bool   `json:"can_authorize"`
}
type ChatGPTModelsResponse struct {
	Items []chatgpt.Model `json:"items"`
}
type ChatGPTLogoutResponse struct {
	Status    string `json:"status"`
	Confirmed bool   `json:"revocation_confirmed"`
}

func localChatGPTRequest(r *http.Request) bool {
	if !global.Cfg.Web {
		return true
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(peer).IsLoopback() && (net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost")) && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("Forwarded") == ""
}

func withChatGPT(c *gin.Context, action func(*chatgpt.Manager) (any, error)) {
	c.Header("Cache-Control", "no-store")
	m := systemsvc.ChatGPT()
	if m == nil || !localChatGPTRequest(c.Request) {
		dtocode.ChatGPTUnavailable.Failure(c)
		return
	}
	data, err := action(m)
	if err == nil {
		dtocode.SystemSuccess.Success(data, c)
		return
	}
	if resp, ok := dtocode.ChatGPTFailure(err); ok {
		resp.Failure(c)
		return
	}
	if errors.Is(err, servicesystem.ErrProviderNotFound) {
		dtocode.ProviderNotFound.Failure(c)
		return
	}
	if errors.Is(err, dtocode.RequestParameterError) {
		dtocode.RequestParameterError.Failure(c)
		return
	}
	dtocode.ChatGPTTemporary.Failure(c)
}

// @Tags System Provider
// @Summary 发起本机 ChatGPT 授权
// @Param data body ChatGPTLoginRequest true "新提供商名称或原提供商 ID"
// @Success 200 {object} dtocode.Response{data=chatgpt.Login}
// @Router /v1/system/chatgpt/login [post]
func (b *SystemApiV1Group) ChatGPTLogin(c *gin.Context) {
	withChatGPT(c, func(m *chatgpt.Manager) (any, error) {
		var req ChatGPTLoginRequest
		if c.ShouldBindJSON(&req) != nil {
			return nil, dtocode.RequestParameterError
		}
		name, id := strings.TrimSpace(req.ProviderName), strings.TrimSpace(req.ProviderID)
		if (name == "") == (id == "") {
			return nil, dtocode.RequestParameterError
		}
		return m.Start(c.Request.Context(), name, id)
	})
}

// @Tags System Provider
// @Summary 查询或取消 ChatGPT 授权
// @Param login_id path string true "登录尝试 ID"
// @Success 200 {object} dtocode.Response{data=chatgpt.Result}
// @Router /v1/system/chatgpt/login/{login_id} [get]
// @Router /v1/system/chatgpt/login/{login_id} [delete]
func (b *SystemApiV1Group) ChatGPTLoginStatus(c *gin.Context) {
	withChatGPT(c, func(m *chatgpt.Manager) (any, error) {
		return m.Status(c.Param("login_id"), c.Request.Method == http.MethodDelete)
	})
}

// @Tags System Provider
// @Summary 获取 ChatGPT 连接状态
// @Param id path string true "提供商 ID"
// @Success 200 {object} dtocode.Response{data=ChatGPTAccountResponse}
// @Router /v1/system/provider/{id}/chatgpt [get]
func (b *SystemApiV1Group) ChatGPTAccount(c *gin.Context) {
	withChatGPT(c, func(m *chatgpt.Manager) (any, error) {
		a, e := m.Session(c.Param("id")).Account(c.Request.Context())
		if e != nil {
			return nil, e
		}
		return ChatGPTAccountResponse{a.Status, a.Email, a.Status == chatgpt.Ready, true}, nil
	})
}

// @Tags System Provider
// @Summary 刷新 ChatGPT 账户可用模型
// @Param id path string true "提供商 ID"
// @Success 200 {object} dtocode.Response{data=ChatGPTModelsResponse}
// @Router /v1/system/provider/{id}/chatgpt/models [get]
func (b *SystemApiV1Group) ChatGPTModels(c *gin.Context) {
	withChatGPT(c, func(m *chatgpt.Manager) (any, error) {
		models, e := m.Session(c.Param("id")).Models(c.Request.Context(), true)
		return ChatGPTModelsResponse{models}, e
	})
}

// @Tags System Provider
// @Summary 退出 ChatGPT 并撤销会话
// @Param id path string true "提供商 ID"
// @Success 200 {object} dtocode.Response{data=ChatGPTLogoutResponse}
// @Router /v1/system/provider/{id}/chatgpt/logout [post]
func (b *SystemApiV1Group) ChatGPTLogout(c *gin.Context) {
	withChatGPT(c, func(m *chatgpt.Manager) (any, error) {
		ok, e := m.Session(c.Param("id")).Logout(c.Request.Context())
		return ChatGPTLogoutResponse{chatgpt.SignedOut, ok}, e
	})
}
