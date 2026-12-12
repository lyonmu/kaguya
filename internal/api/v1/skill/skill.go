package skill

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	discovery "github.com/lyonmu/kaguya/internal/agent/skills"
	"github.com/lyonmu/kaguya/internal/dto/code"
	dto "github.com/lyonmu/kaguya/internal/dto/skill"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/service/project"
	skillsvc "github.com/lyonmu/kaguya/internal/service/skill"
)

type SkillApiV1Group struct{}

var svc skillsvc.Service

func respond(c *gin.Context, value any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case err == nil:
		code.SystemSuccess.Success(value, c)
	case errors.Is(err, skillsvc.ErrScope), errors.Is(err, discovery.ErrInvalid):
		code.SkillInvalid.Failure(c)
	case errors.Is(err, skillsvc.ErrNotFound):
		code.SkillNotFound.Failure(c)
	case errors.Is(err, project.ErrNotFound):
		code.ProjectNotFound.Failure(c)
	case errors.Is(err, skillsvc.ErrConflict), errors.Is(err, discovery.ErrChanged):
		code.SkillConflict.Failure(c)
	case errors.Is(err, skillsvc.ErrReadOnly):
		code.SkillReadOnly.Failure(c)
	case errors.Is(err, skillsvc.ErrQuota):
		code.SkillQuotaExceeded.Failure(c)
	case errors.Is(err, skillsvc.ErrRemoval):
		code.SkillRemovalFailed.Failure(c)
	default:
		global.Logger.Sugar().Warnf("skill operation failed: route=%s error_type=%T", c.FullPath(), err)
		code.SkillFailure.Failure(c)
	}
}

// SkillList godoc
// @Tags Skill
// @Summary 列出全局或项目 Skill
// @Param scope query dto.ScopeReq false "Skill 管理范围"
// @Success 200 {object} code.Response{data=dto.ListResp}
// @Router /v1/skills [get]
func (SkillApiV1Group) SkillList(c *gin.Context) {
	var req dto.ScopeReq
	if c.ShouldBindQuery(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	result, err := svc.List(c.Request.Context(), req.ProjectID)
	respond(c, result, err)
}

// SkillEffective godoc
// @Tags Skill
// @Summary 列出本轮可用的 Skill
// @Param scope query dto.EffectiveReq false "会话或项目范围"
// @Success 200 {object} code.Response{data=dto.EffectiveResp}
// @Router /v1/skills/effective [get]
func (SkillApiV1Group) SkillEffective(c *gin.Context) {
	var req dto.EffectiveReq
	if c.ShouldBindQuery(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	result, err := svc.Effective(c.Request.Context(), req)
	respond(c, result, err)
}

// SkillDetail godoc
// @Tags Skill
// @Summary 预览 Skill 正文
// @Param id path string true "Skill ID"
// @Param scope query dto.ScopeReq false "Skill 所属范围"
// @Success 200 {object} code.Response{data=dto.DetailResp}
// @Router /v1/skills/{id} [get]
func (SkillApiV1Group) SkillDetail(c *gin.Context) {
	id, scope, ok := bindID(c)
	if !ok {
		return
	}
	result, err := svc.Detail(c.Request.Context(), scope.ProjectID, id.ID)
	respond(c, result, err)
}

// SkillCreate godoc
// @Tags Skill
// @Summary 新建或复制 Skill
// @Param data body dto.CreateReq true "新建内容或复制来源与目标"
// @Success 200 {object} code.Response{data=dto.Item}
// @Router /v1/skills [post]
func (SkillApiV1Group) SkillCreate(c *gin.Context) {
	var req dto.CreateReq
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	result, err := svc.Create(c.Request.Context(), req)
	respond(c, result, err)
}

// SkillSetState godoc
// @Tags Skill
// @Summary 启用或停用 Skill
// @Param id path string true "Skill ID"
// @Param scope query dto.ScopeReq false "Skill 所属范围"
// @Param data body dto.StateReq true "启停状态"
// @Success 200 {object} code.Response{data=dto.Item}
// @Router /v1/skills/{id}/state [put]
func (SkillApiV1Group) SkillSetState(c *gin.Context) {
	id, scope, ok := bindID(c)
	if !ok {
		return
	}
	var req dto.StateReq
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	result, err := svc.SetEnabled(c.Request.Context(), scope.ProjectID, id.ID, *req.Enabled)
	respond(c, result, err)
}

// SkillDelete godoc
// @Tags Skill
// @Summary 删除用户或项目 Skill
// @Param id path string true "Skill ID"
// @Param scope query dto.ScopeReq false "Skill 所属范围"
// @Param If-Match header string true "详情接口返回的修订标识"
// @Success 200 {object} code.Response{data=dto.DeleteResp}
// @Router /v1/skills/{id} [delete]
func (SkillApiV1Group) SkillDelete(c *gin.Context) {
	id, scope, ok := bindID(c)
	if !ok {
		return
	}
	revision := strings.Trim(c.GetHeader("If-Match"), "\"")
	raw, err := hex.DecodeString(revision)
	if err != nil || len(raw) != 32 {
		code.RequestParameterError.Failure(c)
		return
	}
	result, err := svc.Delete(c.Request.Context(), scope.ProjectID, id.ID, revision)
	respond(c, result, err)
}

func bindID(c *gin.Context) (dto.IDReq, dto.ScopeReq, bool) {
	var id dto.IDReq
	var scope dto.ScopeReq
	if c.ShouldBindUri(&id) != nil || c.ShouldBindQuery(&scope) != nil {
		code.RequestParameterError.Failure(c)
		return id, scope, false
	}
	return id, scope, true
}

// ConversationSkills godoc
// @Tags Skill
// @Summary 查询会话 Skill 开关
// @Param id path string true "会话 ID"
// @Success 200 {object} code.Response{data=dto.ConversationSkills}
// @Router /v1/chat/conversation/{id}/skills [get]
func (SkillApiV1Group) ConversationSkills(c *gin.Context) {
	result, err := svc.Conversation(c.Request.Context(), c.Param("id"), "", nil)
	respond(c, result, err)
}

// ConversationSkillState godoc
// @Tags Skill
// @Summary 仅更改当前会话的 Skill
// @Param id path string true "会话 ID"
// @Param skill_id path string true "Skill ID"
// @Param data body dto.ConversationChange true "会话偏好"
// @Success 200 {object} code.Response{data=dto.ConversationSkills}
// @Router /v1/chat/conversation/{id}/skills/{skill_id} [put]
func (SkillApiV1Group) ConversationSkillState(c *gin.Context) {
	var req dto.ConversationChange
	if c.ShouldBindJSON(&req) != nil {
		code.RequestParameterError.Failure(c)
		return
	}
	result, err := svc.Conversation(c.Request.Context(), c.Param("id"), c.Param("skill_id"), &req)
	respond(c, result, err)
}
