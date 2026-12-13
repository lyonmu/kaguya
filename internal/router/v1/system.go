package v1

import (
	"github.com/gin-gonic/gin"
	apiv1 "github.com/lyonmu/kaguya/internal/api/v1"
)

type SystemRouter struct{}

func (r *SystemRouter) InitSystemRouter(group *gin.RouterGroup, apiGroup apiv1.ApiV1Group) {
	systemRouter := group.Group("v1/system")
	{
		systemRouter.GET("usage", apiGroup.SystemTokenUsage)
		systemRouter.GET("info", apiGroup.SystemInfo)
		systemRouter.PUT("info", apiGroup.SystemInfoUpdate)
		systemRouter.PUT("info/agents-paths", apiGroup.SystemInfoAgentsPaths)
		systemRouter.GET("web-search", apiGroup.SystemWebSearch)
		systemRouter.PUT("web-search", apiGroup.SystemWebSearchUpdate)

		systemRouter.GET("mcp/page", apiGroup.SystemMCPPage)
		systemRouter.GET("mcp/:id", apiGroup.SystemMCPDetail)
		systemRouter.GET("mcp/:id/tools", apiGroup.SystemMCPToolDetails)
		systemRouter.POST("mcp", apiGroup.SystemMCPCreate)
		systemRouter.PUT("mcp/:id", apiGroup.SystemMCPUpdate)
		systemRouter.PUT("mcp/:id/state", apiGroup.SystemMCPSetEnabled)
		systemRouter.POST("mcp/:id/reconnect", apiGroup.SystemMCPReconnect)
		systemRouter.DELETE("mcp/:id", apiGroup.SystemMCPDelete)

		systemRouter.POST("chatgpt/login", apiGroup.ChatGPTLogin)
		systemRouter.GET("chatgpt/login/:login_id", apiGroup.ChatGPTLoginStatus)
		systemRouter.DELETE("chatgpt/login/:login_id", apiGroup.ChatGPTLoginStatus)
		systemRouter.GET("provider/:id/chatgpt", apiGroup.ChatGPTAccount)
		systemRouter.GET("provider/:id/chatgpt/models", apiGroup.ChatGPTModels)
		systemRouter.POST("provider/:id/chatgpt/logout", apiGroup.ChatGPTLogout)

		systemRouter.GET("provider/page", apiGroup.SystemProviderPage)
		systemRouter.GET("provider/label", apiGroup.SystemProviderLabels)
		systemRouter.GET("provider/catalog", apiGroup.SystemProviderCatalog)
		systemRouter.GET("provider/:id", apiGroup.SystemProviderDetail)
		systemRouter.GET("provider/:id/api-key", apiGroup.SystemProviderAPIKey)
		systemRouter.POST("provider", apiGroup.SystemProviderCreate)
		systemRouter.PUT("provider/:id", apiGroup.SystemProviderUpdate)
		systemRouter.DELETE("provider/:id", apiGroup.SystemProviderDelete)

		systemRouter.GET("model/page", apiGroup.SystemModelPage)
		systemRouter.GET("model/label", apiGroup.SystemModelLabels)
		systemRouter.GET("model/catalog", apiGroup.SystemModelCatalog)
		systemRouter.POST("model/sync", apiGroup.SystemModelSync)
		systemRouter.GET("model/:id", apiGroup.SystemModelDetail)
		systemRouter.POST("model", apiGroup.SystemModelCreate)
		systemRouter.POST("model/test", apiGroup.SystemModelTest)
		systemRouter.PUT("model/:id", apiGroup.SystemModelUpdate)
		systemRouter.DELETE("model/:id", apiGroup.SystemModelDelete)
	}
}
