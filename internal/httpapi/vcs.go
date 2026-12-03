package httpapi

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/utils"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
)

func (d *Deps) PartVcsStatus(ctx context.Context, c *app.RequestContext) {
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	status, err := d.VCS.Status(ctx, partID)
	if err != nil {
		handleDomainError(c, "查询版本控制状态", err)
		return
	}
	c.JSON(consts.StatusOK, status)
}

func (d *Deps) PullPartVcs(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取部件信息", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "仅部件维护者或管理员可执行拉取同步")
		return
	}
	res, err := d.VCS.PullPart(ctx, partID)
	if err != nil {
		respondError(c, consts.StatusBadRequest, err.Error())
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) PushPartVcs(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取部件信息", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "仅部件维护者或管理员可执行提交推送")
		return
	}
	res, err := d.VCS.PushPart(ctx, partID, user)
	if err != nil {
		respondError(c, consts.StatusBadRequest, err.Error())
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) UpdatePartVcsToken(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取部件信息", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有配置部件令牌的权限")
		return
	}
	var body struct {
		Token string `json:"token"`
		Clear bool   `json:"clear"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "令牌参数格式错误")
		return
	}
	rawToken := strings.TrimSpace(body.Token)
	if body.Clear {
		rawToken = ""
	}
	if err := d.VCS.SetPartToken(ctx, partID, rawToken); err != nil {
		handleDomainError(c, "保存部件访问令牌", err)
		return
	}
	status, err := d.VCS.Status(ctx, partID)
	if err != nil {
		handleDomainError(c, "查询版本控制状态", err)
		return
	}
	c.JSON(consts.StatusOK, status)
}

func (d *Deps) UpdateProjectVcsToken(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if _, err := d.Projects.FindByID(ctx, projectID); err != nil {
		handleDomainError(c, "读取项目信息", err)
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验项目管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有配置项目令牌的权限")
		return
	}
	var body struct {
		Token string `json:"token"`
		Clear bool   `json:"clear"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "令牌参数格式错误")
		return
	}
	rawToken := strings.TrimSpace(body.Token)
	if body.Clear {
		rawToken = ""
	}
	if err := d.VCS.SetProjectToken(ctx, projectID, rawToken); err != nil {
		handleDomainError(c, "保存项目访问令牌", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) GitWebhook(ctx context.Context, c *app.RequestContext) {
	partID, err := strconv.ParseUint(c.Param("partId"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "查询部件信息", err)
		return
	}

	rawBody := c.Request.Body()
	authorized := false
	if tok := parseBearerToken(c); tok != "" && d.Auth != nil {
		user, uErr := d.Auth.ResolveSession(ctx, tok)
		if uErr == nil {
			if canManage, mErr := d.Access.CanManagePart(ctx, user, part); mErr == nil && canManage {
				authorized = true
			}
		}
	}
	if !authorized {
		sig := strings.TrimSpace(string(c.GetHeader("X-Hub-Signature-256")))
		sigOK, sigErr := d.VCS.VerifyWebhookSignature(ctx, part, rawBody, sig)
		if sigErr != nil {
			handleDomainError(c, "校验 Webhook 签名", sigErr)
			return
		}
		if !sigOK {
			respondError(c, consts.StatusUnauthorized, "Webhook 签名或鉴权凭证无效")
			return
		}
	}

	event := strings.TrimSpace(string(c.GetHeader("X-GitHub-Event")))
	if event == "ping" {
		c.JSON(consts.StatusOK, utils.H{"pong": true})
		return
	}
	if event != "push" {
		respondError(c, consts.StatusBadRequest, "仅支持 X-GitHub-Event: push 事件")
		return
	}
	var payload struct {
		Ref string `json:"ref"`
	}
	if len(rawBody) == 0 || json.Unmarshal(rawBody, &payload) != nil || strings.TrimSpace(payload.Ref) == "" {
		respondError(c, consts.StatusBadRequest, "Webhook 负载缺少有效的 ref 字段")
		return
	}
	if payload.Ref != "refs/heads/"+strings.TrimSpace(part.Branch) {
		c.JSON(consts.StatusOK, utils.H{"ignored": true, "reason": "branch mismatch"})
		return
	}

	res, err := d.VCS.PullPart(ctx, partID)
	if err != nil {
		respondError(c, consts.StatusBadRequest, err.Error())
		return
	}
	c.JSON(consts.StatusOK, res)
}
