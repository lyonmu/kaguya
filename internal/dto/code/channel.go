package code

var (
	ChannelFailure  = Response{Code: 110000, Message: "消息渠道操作失败，请检查连接与本地配置"}
	ChannelSession  = Response{Code: 110001, Message: "二维码已失效，请重新扫码"}
	ChannelConflict = Response{Code: 110002, Message: "绑定已变更，请刷新后重试"}
	ChannelBusy     = Response{Code: 110003, Message: "已有绑定或消息正在处理，请检查状态后重试"}
	ChannelModel    = Response{Code: 110004, Message: "请选择支持工具调用的可用模型"}
	ChannelIdentity = Response{Code: 110005, Message: "微信账号与原绑定不一致，请使用原账号扫码"}
	ChannelSecret   = Response{Code: 110006, Message: "无法读取渠道凭据，请检查本地密钥"}
	ChannelAuth     = Response{Code: 110007, Message: "微信授权已失效，请重新扫码"}
	ChannelNetwork  = Response{Code: 110008, Message: "无法连接微信服务，请稍后重试"}
)
