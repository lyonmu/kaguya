package channel

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/lyonmu/kaguya/internal/agent/ilink"
	"github.com/lyonmu/kaguya/internal/dto/code"
	"github.com/lyonmu/kaguya/internal/ent"
	svc "github.com/lyonmu/kaguya/internal/service/channel"
	store "github.com/lyonmu/kaguya/internal/service/channelstore"
)

type api struct{ m *svc.Manager }

func respond(c *gin.Context, data any, err error) {
	switch {
	case err == nil:
		code.SystemSuccess.Success(data, c)
	case errors.Is(err, svc.ErrSession):
		code.ChannelSession.Failure(c)
	case errors.Is(err, svc.ErrBusy):
		code.ChannelBusy.Failure(c)
	case errors.Is(err, svc.ErrModel):
		code.ChannelModel.Failure(c)
	case errors.Is(err, svc.ErrIdentity):
		code.ChannelIdentity.Failure(c)
	case errors.Is(err, store.ErrStale), ent.IsNotFound(err):
		code.ChannelConflict.Failure(c)
	case errors.Is(err, store.ErrSecret):
		code.ChannelSecret.Failure(c)
	case errors.Is(err, ilink.ErrExpired):
		code.ChannelAuth.Failure(c)
	case errors.Is(err, ilink.ErrNetwork):
		code.ChannelNetwork.Failure(c)
	default:
		code.ChannelFailure.Failure(c)
	}
}

func (a api) result(c *gin.Context, id string, err error) {
	if err != nil {
		respond(c, nil, err)
		return
	}
	row, err := a.m.Binding(c.Request.Context(), id)
	respond(c, row, err)
}
func Register(g *gin.RouterGroup, m *svc.Manager) {
	a := api{m}
	g.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() })
	g.GET("/catalog", a.catalog)
	g.GET("/bindings", a.bindings)
	g.GET("/bindings/:id", a.binding)
	g.PUT("/bindings/:id/settings", a.settings)
	g.PUT("/bindings/:id/state", a.state)
	g.POST("/bindings/:id/conversation/reset", a.reset)
	g.POST("/bindings/:id/conversation/reload", a.reload)
	g.DELETE("/bindings/:id", a.remove)
	g.GET("/activities", a.activities)
	g.PUT("/bindings/:id/activities/:exchange/received", a.received)
	g.POST("/wechat/qr-sessions", a.startQR)
	g.GET("/wechat/qr-sessions/:sid", a.statusQR)
	g.DELETE("/wechat/qr-sessions/:sid", a.cancelQR)
	g.POST("/wechat/qr-sessions/:sid/confirm", a.confirmQR)
}

// @Tags 消息渠道
// @Summary 渠道目录
// @Success 200 {object} code.Response{data=svc.Catalog}
// @Router /v1/system/message-channels/catalog [get]
func (a api) catalog(c *gin.Context) {

	respond(c, svc.Channels(), nil)
}

// @Tags 消息渠道
// @Summary 绑定列表
// @Param kind query string false "渠道类型"
// @Success 200 {object} code.Response{data=svc.Bindings}
// @Router /v1/system/message-channels/bindings [get]
func (a api) bindings(c *gin.Context) {

	v, err := a.m.Bindings(c.Request.Context(), c.Query("kind"))
	respond(c, v, err)
}

// @Tags 消息渠道
// @Summary 查看绑定
// @Param id path string true "绑定 ID"
// @Success 200 {object} code.Response{data=svc.Binding}
// @Router /v1/system/message-channels/bindings/{id} [get]
func (a api) binding(c *gin.Context) {

	a.result(c, c.Param("id"), nil)
}

// @Tags 消息渠道
// @Summary 修改回复设置
// @Param id path string true "绑定 ID"
// @Param req body svc.Change true "请求参数"
// @Success 200 {object} code.Response{data=svc.Binding}
// @Router /v1/system/message-channels/bindings/{id}/settings [put]
func (a api) settings(c *gin.Context) {
	var req svc.Change
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	id := c.Param("id")
	a.result(c, id, a.m.Change(c.Request.Context(), id, "settings", req))
}

// @Tags 消息渠道
// @Summary 暂停或恢复
// @Param id path string true "绑定 ID"
// @Param req body svc.Change true "请求参数"
// @Success 200 {object} code.Response{data=svc.Binding}
// @Router /v1/system/message-channels/bindings/{id}/state [put]
func (a api) state(c *gin.Context) {
	var req svc.Change
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	id := c.Param("id")
	a.result(c, id, a.m.Change(c.Request.Context(), id, "state", req))
}

// @Tags 消息渠道
// @Summary 开启新会话
// @Param id path string true "绑定 ID"
// @Param req body svc.Change true "请求参数"
// @Success 200 {object} code.Response{data=svc.Binding}
// @Router /v1/system/message-channels/bindings/{id}/conversation/reset [post]
func (a api) reset(c *gin.Context) {
	var req svc.Change
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	id := c.Param("id")
	a.result(c, id, a.m.Change(c.Request.Context(), id, "reset", req))
}

// @Tags 消息渠道
// @Summary 重载当前会话
// @Param id path string true "绑定 ID"
// @Param req body svc.Change true "请求参数"
// @Success 200 {object} code.Response{data=svc.Binding}
// @Router /v1/system/message-channels/bindings/{id}/conversation/reload [post]
func (a api) reload(c *gin.Context) {
	var req svc.Change
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	id := c.Param("id")
	a.result(c, id, a.m.Change(c.Request.Context(), id, "reload", req))
}

// @Tags 消息渠道
// @Summary 解绑
// @Param id path string true "绑定 ID"
// @Param revision query int true "修订号"
// @Success 200 {object} code.Response
// @Router /v1/system/message-channels/bindings/{id} [delete]
func (a api) remove(c *gin.Context) {

	rev, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || rev < 1 {
		code.RequestParameterError.Failure(c)
		return
	}
	respond(c, nil, a.m.Change(c.Request.Context(), c.Param("id"), "delete", svc.Change{Revision: rev}))
}

// @Tags 消息渠道
// @Summary 查询近期活动
// @Param req query svc.Filter false "请求参数"
// @Success 200 {object} code.Response{data=svc.Activities}
// @Router /v1/system/message-channels/activities [get]
func (a api) activities(c *gin.Context) {
	var req svc.Filter
	if c.ShouldBindQuery(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	v, err := a.m.Activities(c.Request.Context(), req)
	respond(c, v, err)
}

// @Tags 消息渠道
// @Summary 标记本人已在微信收到回复，仅更新本机记录
// @Param id path string true "绑定 ID"
// @Param exchange path string true "收发记录 ID"
// @Success 200 {object} code.Response
// @Router /v1/system/message-channels/bindings/{id}/activities/{exchange}/received [put]
func (a api) received(c *gin.Context) {
	respond(c, nil, a.m.MarkReceived(c.Request.Context(), c.Param("id"), c.Param("exchange")))
}

// @Tags 消息渠道
// @Summary 申请微信二维码
// @Param req body svc.QRRequest true "请求参数"
// @Success 200 {object} code.Response{data=svc.QRState}
// @Router /v1/system/message-channels/wechat/qr-sessions [post]
func (a api) startQR(c *gin.Context) {
	var req svc.QRRequest
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	v, err := a.m.StartQR(c.Request.Context(), req)
	respond(c, v, err)
}

// @Tags 消息渠道
// @Summary 查询扫码进度
// @Param sid path string true "扫码任务 ID"
// @Success 200 {object} code.Response{data=svc.QRState}
// @Router /v1/system/message-channels/wechat/qr-sessions/{sid} [get]
func (a api) statusQR(c *gin.Context) {

	v, err := a.m.QR(c.Param("sid"))
	respond(c, v, err)
}

// @Tags 消息渠道
// @Summary 取消扫码
// @Param sid path string true "扫码任务 ID"
// @Success 200 {object} code.Response
// @Router /v1/system/message-channels/wechat/qr-sessions/{sid} [delete]
func (a api) cancelQR(c *gin.Context) {

	a.m.CancelQR(c.Param("sid"))
	respond(c, nil, nil)
}

// @Tags 消息渠道
// @Summary 确认微信绑定
// @Param sid path string true "扫码任务 ID"
// @Param req body svc.ConfirmRequest true "请求参数"
// @Success 200 {object} code.Response{data=svc.Binding}
// @Router /v1/system/message-channels/wechat/qr-sessions/{sid}/confirm [post]
func (a api) confirmQR(c *gin.Context) {
	var req svc.ConfirmRequest
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	id, err := a.m.Confirm(c.Request.Context(), c.Param("sid"), req)
	a.result(c, id, err)
}
