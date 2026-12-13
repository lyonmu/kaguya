package system

import (
	"errors"

	"github.com/gin-gonic/gin"
	dtocode "github.com/lyonmu/kaguya/internal/dto/code"
	dtosystem "github.com/lyonmu/kaguya/internal/dto/system"
	"github.com/lyonmu/kaguya/internal/global"
	servicesystem "github.com/lyonmu/kaguya/internal/service/system"
)

// SystemModelCatalog
// @Tags System Model
// @Summary 查询已同步的 models.dev 模型目录
// @Param data query dtosystem.SystemModelCatalogReq true "请求参数"
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelCatalogListResp}
// @Router /v1/system/model/catalog [get]
func (b *SystemApiV1Group) SystemModelCatalog(c *gin.Context) {
	var req dtosystem.SystemModelCatalogReq
	if err := c.ShouldBindQuery(&req); err != nil {
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelCatalog(c.Request.Context(), &req)
	if err != nil {
		global.Logger.Sugar().Errorf("query model catalog failed: %v", err)
		dtocode.ModelQueryFailure.Failure(c)
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelSync
// @Tags System Model
// @Summary 立即从 models.dev 同步模型目录
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelSyncResp}
// @Router /v1/system/model/sync [post]
func (b *SystemApiV1Group) SystemModelSync(c *gin.Context) {
	resp, err := servicesystem.DefaultModelCatalogSyncer.Sync(c.Request.Context())
	if err != nil {
		global.Logger.Warn("manual model catalog sync failed")
		dtocode.ModelCatalogSyncFailure.Failure(c)
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelPage
// @Tags System Model
// @Summary 获取模型分页列表
// @Param data query dtosystem.SystemModelPageReq true "请求参数"
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelListResp}
// @Router /v1/system/model/page [get]
func (b *SystemApiV1Group) SystemModelPage(c *gin.Context) {
	var req dtosystem.SystemModelPageReq
	if err := c.ShouldBindQuery(&req); err != nil {
		global.Logger.Sugar().Warnf("bind model page request failed: %v", err)
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelPage(c.Request.Context(), &req)
	if err != nil {
		dtocode.ModelQueryFailure.Failure(c)
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelDetail
// @Tags System Model
// @Summary 获取模型详情
// @Param id path string true "模型 ID"
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelResp}
// @Router /v1/system/model/{id} [get]
func (b *SystemApiV1Group) SystemModelDetail(c *gin.Context) {
	var req dtosystem.SystemIDReq
	if err := c.ShouldBindUri(&req); err != nil {
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelDetail(c.Request.Context(), req.ID)
	if err != nil {
		if errors.Is(err, servicesystem.ErrModelNotFound) {
			dtocode.ModelNotFound.Failure(c)
		} else {
			dtocode.ModelQueryFailure.Failure(c)
		}
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelCreate
// @Tags System Model
// @Summary 创建模型
// @Param data body dtosystem.SystemModelSaveReq true "请求参数"
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelResp}
// @Router /v1/system/model [post]
func (b *SystemApiV1Group) SystemModelCreate(c *gin.Context) {
	var req dtosystem.SystemModelSaveReq
	if err := c.ShouldBindJSON(&req); err != nil {
		global.Logger.Sugar().Warnf("bind model create request failed: %v", err)
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelCreate(c.Request.Context(), &req)
	if err != nil {
		if resp, ok := dtocode.ChatGPTFailure(err); ok {
			resp.Failure(c)
			return
		}
		switch {
		case errors.Is(err, servicesystem.ErrProviderNotFound):
			dtocode.ProviderNotFound.Failure(c)
		case errors.Is(err, servicesystem.ErrModelDuplicate):
			dtocode.ModelIDAlreadyExist.Failure(c)
		case errors.Is(err, servicesystem.ErrModelRequestPath):
			dtocode.RequestParameterError.Failure(c)
		default:
			dtocode.ModelCreateFailure.Failure(c)
		}
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelTest
// @Tags System Model
// @Summary 用待保存的模型配置发起一次真实调用，测试提供商与模型是否可用
// @Param data body dtosystem.SystemModelSaveReq true "请求参数"
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelTestResp}
// @Router /v1/system/model/test [post]
func (b *SystemApiV1Group) SystemModelTest(c *gin.Context) {
	var req dtosystem.SystemModelSaveReq
	if err := c.ShouldBindJSON(&req); err != nil {
		global.Logger.Sugar().Warnf("bind model test request failed: %v", err)
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelTest(c.Request.Context(), &req)
	if err != nil {
		if resp, ok := dtocode.ChatGPTFailure(err); ok {
			resp.Failure(c)
			return
		}
		switch {
		case errors.Is(err, servicesystem.ErrProviderNotFound):
			dtocode.ProviderNotFound.Failure(c)
		case errors.Is(err, servicesystem.ErrProviderSecret):
			dtocode.ProviderSecretInvalid.Failure(c)
		case errors.Is(err, servicesystem.ErrModelRequestPath):
			dtocode.RequestParameterError.Failure(c)
		case errors.Is(err, servicesystem.ErrModelTest):
			// 上游错误可回显凭据和响应正文，日志与响应都不能保存原始 cause。
			if global.Logger != nil {
				global.Logger.Warn("model test failed")
			}
			dtocode.ModelTestFailure.Failure(c)
		default:
			dtocode.ModelTestFailure.Failure(c)
		}
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelUpdate
// @Tags System Model
// @Summary 修改模型
// @Param id path string true "模型 ID"
// @Param data body dtosystem.SystemModelSaveReq true "请求参数"
// @Success 200 {object} dtocode.Response{data=dtosystem.SystemModelResp}
// @Router /v1/system/model/{id} [put]
func (b *SystemApiV1Group) SystemModelUpdate(c *gin.Context) {
	var uri dtosystem.SystemIDReq
	var req dtosystem.SystemModelSaveReq
	if err := c.ShouldBindUri(&uri); err != nil {
		dtocode.RequestParameterError.Failure(c)
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		global.Logger.Sugar().Warnf("bind model update request failed: id=%s, err=%v", uri.ID, err)
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelUpdate(c.Request.Context(), uri.ID, &req)
	if err != nil {
		if resp, ok := dtocode.ChatGPTFailure(err); ok {
			resp.Failure(c)
			return
		}
		switch {
		case errors.Is(err, servicesystem.ErrModelNotFound):
			dtocode.ModelNotFound.Failure(c)
		case errors.Is(err, servicesystem.ErrProviderNotFound):
			dtocode.ProviderNotFound.Failure(c)
		case errors.Is(err, servicesystem.ErrModelDuplicate):
			dtocode.ModelIDAlreadyExist.Failure(c)
		case errors.Is(err, servicesystem.ErrModelRequestPath):
			dtocode.RequestParameterError.Failure(c)
		default:
			dtocode.ModelUpdateFailure.Failure(c)
		}
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}

// SystemModelDelete
// @Tags System Model
// @Summary 删除模型
// @Param id path string true "模型 ID"
// @Success 200 {object} dtocode.Response
// @Router /v1/system/model/{id} [delete]
func (b *SystemApiV1Group) SystemModelDelete(c *gin.Context) {
	var req dtosystem.SystemIDReq
	if err := c.ShouldBindUri(&req); err != nil {
		dtocode.RequestParameterError.Failure(c)
		return
	}
	if err := systemsvc.ModelDelete(c.Request.Context(), req.ID); err != nil {
		if errors.Is(err, servicesystem.ErrModelNotFound) {
			dtocode.ModelNotFound.Failure(c)
		} else {
			dtocode.ModelDeleteFailure.Failure(c)
		}
		return
	}
	dtocode.SystemSuccess.Success(nil, c)
}

// SystemModelLabels
// @Tags System Model
// @Summary 获取模型下拉选项
// @Param data query dtosystem.SystemModelLabelReq false "请求参数"
// @Success 200 {object} dtocode.Response{data=[]dtosystem.SystemModelLabelResp}
// @Router /v1/system/model/label [get]
func (b *SystemApiV1Group) SystemModelLabels(c *gin.Context) {
	var req dtosystem.SystemModelLabelReq
	if err := c.ShouldBindQuery(&req); err != nil {
		dtocode.RequestParameterError.Failure(c)
		return
	}
	resp, err := systemsvc.ModelLabels(c.Request.Context(), &req)
	if err != nil {
		dtocode.ModelQueryFailure.Failure(c)
		return
	}
	dtocode.SystemSuccess.Success(resp, c)
}
