package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/auth"
	"transcraft/internal/language"
	"transcraft/internal/model"
)

const settingSiteLinks = "site.links"

// SiteLinksConfig 对应站点顶栏“更多”菜单展示的外链配置，空串代表隐藏该入口。
type SiteLinksConfig struct {
	Contact    string `json:"contact"`
	Docs       string `json:"docs"`
	Contribute string `json:"contribute"`
	Support    string `json:"support"`
}

func (d *Deps) Languages(_ context.Context, c *app.RequestContext) {
	c.JSON(consts.StatusOK, language.All())
}

func (d *Deps) GetSiteLinks(ctx context.Context, c *app.RequestContext) {
	var links SiteLinksConfig
	if d.Admin != nil {
		raw, found, err := d.Admin.GetSetting(ctx, settingSiteLinks)
		if err != nil {
			handleDomainError(c, "读取站点链接", err)
			return
		}
		if found {
			if err := json.Unmarshal([]byte(raw), &links); err != nil {
				handleDomainError(c, "解析站点链接", err)
				return
			}
		}
	}
	c.JSON(consts.StatusOK, links)
}

func (d *Deps) AdminUsers(ctx context.Context, c *app.RequestContext) {
	users, err := d.Users.ListAll(ctx)
	if err != nil {
		handleDomainError(c, "查询用户列表", err)
		return
	}
	views, err := d.Auth.BuildUserViews(ctx, users)
	if err != nil {
		handleDomainError(c, "组装用户绑定信息", err)
		return
	}
	type adminUserView struct {
		auth.UserView
		CreatedAt string `json:"createdAt"`
	}
	out := make([]adminUserView, 0, len(users))
	for i := range users {
		out = append(out, adminUserView{
			UserView:  views[i],
			CreatedAt: users[i].CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	c.JSON(consts.StatusOK, out)
}

func (d *Deps) UpdateUserRole(ctx context.Context, c *app.RequestContext) {
	username := pathParam(c, "username")
	var body struct {
		Role string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	switch body.Role {
	case "admin", "owner", "user":
	default:
		respondError(c, consts.StatusBadRequest, "角色取值不合法")
		return
	}
	if err := d.Users.UpdateRole(ctx, username, body.Role); err != nil {
		handleDomainError(c, "调整用户角色", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) AdminGetRegisterConfig(ctx context.Context, c *app.RequestContext) {
	d.RegisterConfig(ctx, c)
}

func (d *Deps) AdminUpdateRegisterConfig(ctx context.Context, c *app.RequestContext) {
	var body struct {
		InviteRequired *bool `json:"inviteRequired"`
	}
	if err := c.BindJSON(&body); err != nil || body.InviteRequired == nil {
		respondError(c, consts.StatusBadRequest, "配置格式错误")
		return
	}
	if err := d.Auth.SetRegisterInviteRequired(ctx, *body.InviteRequired); err != nil {
		handleDomainError(c, "保存注册配置", err)
		return
	}
	c.JSON(consts.StatusOK, struct {
		InviteRequired bool `json:"inviteRequired"`
	}{InviteRequired: *body.InviteRequired})
}

type inviteCodeView struct {
	Code      string `json:"code"`
	CreatedAt string `json:"createdAt"`
	UsedBy    string `json:"usedBy"`
}

func (d *Deps) ListInvites(ctx context.Context, c *app.RequestContext) {
	items, err := d.Admin.ListInvites(ctx)
	if err != nil {
		handleDomainError(c, "查询邀请码列表", err)
		return
	}
	out := make([]inviteCodeView, 0, len(items))
	for _, item := range items {
		out = append(out, inviteCodeView{
			Code:      item.Code,
			CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339),
			UsedBy:    item.UsedBy,
		})
	}
	c.JSON(consts.StatusOK, out)
}

func (d *Deps) CreateInvite(ctx context.Context, c *app.RequestContext) {
	user, _ := currentUser(c)
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		handleDomainError(c, "生成邀请码随机串", err)
		return
	}
	code := "INVITE-" + strings.ToUpper(hex.EncodeToString(buf))
	var creatorID uint64
	if user != nil {
		creatorID = user.ID
	}
	invite := &model.InviteCode{
		Code:      code,
		CreatedBy: creatorID,
	}
	if err := d.Admin.CreateInvite(ctx, invite); err != nil {
		handleDomainError(c, "创建邀请码", err)
		return
	}
	c.JSON(consts.StatusOK, inviteCodeView{
		Code:      invite.Code,
		CreatedAt: invite.CreatedAt.UTC().Format(time.RFC3339),
		UsedBy:    invite.UsedBy,
	})
}

func (d *Deps) DeleteInvite(ctx context.Context, c *app.RequestContext) {
	code := pathParam(c, "code")
	if err := d.Admin.DeleteInvite(ctx, code); err != nil {
		handleDomainError(c, "撤销邀请码", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ListSiteGroups(ctx context.Context, c *app.RequestContext) {
	groups, err := d.Admin.ListSiteGroups(ctx)
	if err != nil {
		handleDomainError(c, "查询站点用户组", err)
		return
	}
	c.JSON(consts.StatusOK, groups)
}

func (d *Deps) CreateSiteGroup(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "用户组字段格式错误")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 128 || body.Members == nil {
		respondError(c, consts.StatusBadRequest, "用户组名称不完整（1-128 字符）或缺少成员列表")
		return
	}
	groups, err := d.Admin.CreateSiteGroup(ctx, name, body.Members)
	if err != nil {
		handleDomainError(c, "创建站点用户组", err)
		return
	}
	c.JSON(consts.StatusOK, groups)
}

func (d *Deps) UpdateSiteGroup(ctx context.Context, c *app.RequestContext) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		respondError(c, consts.StatusBadRequest, "用户组编号不合法")
		return
	}
	var body struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "用户组字段格式错误")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 128 || body.Members == nil {
		respondError(c, consts.StatusBadRequest, "用户组名称不完整（1-128 字符）或缺少成员列表")
		return
	}
	groups, err := d.Admin.UpdateSiteGroup(ctx, id, name, body.Members)
	if err != nil {
		handleDomainError(c, "更新站点用户组", err)
		return
	}
	c.JSON(consts.StatusOK, groups)
}

func (d *Deps) DeleteSiteGroup(ctx context.Context, c *app.RequestContext) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		respondError(c, consts.StatusBadRequest, "用户组编号不合法")
		return
	}
	if err := d.Admin.DeleteSiteGroup(ctx, id); err != nil {
		handleDomainError(c, "删除站点用户组", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) UpdateSiteLinks(ctx context.Context, c *app.RequestContext) {
	var body SiteLinksConfig
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "链接字段格式错误")
		return
	}
	raw, err := json.Marshal(body)
	if err != nil {
		handleDomainError(c, "编码站点链接", err)
		return
	}
	if err := d.Admin.SetSetting(ctx, settingSiteLinks, string(raw)); err != nil {
		handleDomainError(c, "保存站点链接", err)
		return
	}
	c.JSON(consts.StatusOK, body)
}

func (d *Deps) AdminGetGitHubAuth(ctx context.Context, c *app.RequestContext) {
	cfg, err := d.Auth.GetGitHubAdminConfig(ctx, d.requestOrigin(c))
	if err != nil {
		handleDomainError(c, "读取 GitHub 登录配置", err)
		return
	}
	c.JSON(consts.StatusOK, cfg)
}

func (d *Deps) AdminUpdateGitHubAuth(ctx context.Context, c *app.RequestContext) {
	var body auth.GitHubConfigUpdate
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "GitHub 登录配置格式错误")
		return
	}
	cfg, err := d.Auth.UpdateGitHubAdminConfig(ctx, body, d.requestOrigin(c))
	if err != nil {
		handleDomainError(c, "保存 GitHub 登录配置", err)
		return
	}
	c.JSON(consts.StatusOK, cfg)
}

func (d *Deps) AdminGetSMTP(ctx context.Context, c *app.RequestContext) {
	if d.Mailer == nil {
		respondError(c, consts.StatusServiceUnavailable, "邮件配置服务未就绪")
		return
	}
	cfg, err := d.Mailer.GetAdminConfig(ctx)
	if err != nil {
		handleDomainError(c, "读取 SMTP 配置", err)
		return
	}
	c.JSON(consts.StatusOK, cfg)
}

func (d *Deps) AdminUpdateSMTP(ctx context.Context, c *app.RequestContext) {
	if d.Mailer == nil {
		respondError(c, consts.StatusServiceUnavailable, "邮件配置服务未就绪")
		return
	}
	var body auth.SMTPConfigUpdate
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "SMTP 配置格式错误")
		return
	}
	cfg, err := d.Mailer.UpdateAdminConfig(ctx, body)
	if err != nil {
		handleDomainError(c, "保存 SMTP 配置", err)
		return
	}
	c.JSON(consts.StatusOK, cfg)
}

func (d *Deps) AdminTestSMTP(ctx context.Context, c *app.RequestContext) {
	if d.Mailer == nil {
		respondError(c, consts.StatusServiceUnavailable, "邮件配置服务未就绪")
		return
	}
	var body auth.SMTPTestInput
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "测试邮件参数格式错误")
		return
	}
	if err := d.Mailer.SendTestEmail(ctx, body); err != nil {
		handleDomainError(c, "发送 SMTP 测试邮件", err)
		return
	}
	c.Status(consts.StatusNoContent)
}
