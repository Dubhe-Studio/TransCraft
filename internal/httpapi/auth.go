package httpapi

import (
	"context"
	"errors"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/auth"
	"transcraft/internal/store"
)

func (d *Deps) RegisterConfig(ctx context.Context, c *app.RequestContext) {
	required, err := d.Auth.RegisterInviteRequired(ctx)
	if err != nil {
		handleDomainError(c, "读取注册配置", err)
		return
	}
	c.JSON(consts.StatusOK, struct {
		InviteRequired bool `json:"inviteRequired"`
	}{InviteRequired: required})
}

func (d *Deps) SendEmailCode(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Email string `json:"email"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := d.Auth.SendEmailCode(ctx, body.Email); err != nil {
		handleDomainError(c, "发送邮箱验证码", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) Register(ctx context.Context, c *app.RequestContext) {
	var body auth.RegisterInput
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	res, err := d.Auth.Register(ctx, body)
	if err != nil {
		handleDomainError(c, "用户注册", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) Login(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Account  string `json:"account"`
		Password string `json:"password"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	res, err := d.Auth.Login(ctx, body.Account, body.Password)
	if err != nil {
		handleDomainError(c, "用户登录", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) Logout(ctx context.Context, c *app.RequestContext) {
	if err := d.Auth.Logout(ctx, currentToken(c)); err != nil {
		handleDomainError(c, "退出登录", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) GitHubPublicConfig(ctx context.Context, c *app.RequestContext) {
	cfg, err := d.Auth.GetGitHubPublicConfig(ctx)
	if err != nil {
		handleDomainError(c, "读取 GitHub 登录公开配置", err)
		return
	}
	c.JSON(consts.StatusOK, cfg)
}

func (d *Deps) GitHubDeviceStart(ctx context.Context, c *app.RequestContext) {
	res, err := d.Auth.StartGitHubDeviceFlow(ctx)
	if err != nil {
		handleDomainError(c, "启动 GitHub 设备登录", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) GitHubDevicePoll(ctx context.Context, c *app.RequestContext) {
	var body struct {
		DeviceCode string `json:"deviceCode"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	res, err := d.Auth.PollGitHubDeviceFlow(ctx, body.DeviceCode)
	if err != nil {
		handleDomainError(c, "查询 GitHub 设备授权结果", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) GitHubOAuthAuthorize(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Redirect string `json:"redirect"`
	}
	if len(c.Request.Body()) > 0 {
		if err := c.BindJSON(&body); err != nil {
			respondError(c, consts.StatusBadRequest, "请求参数格式错误")
			return
		}
	}
	res, err := d.Auth.StartGitHubOAuthAuthorize(ctx, d.requestOrigin(c), body.Redirect)
	if err != nil {
		handleDomainError(c, "发起 GitHub Web OAuth 登录", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) SendPasswordResetCode(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Email string `json:"email"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := d.Auth.SendPasswordResetCode(ctx, body.Email); err != nil {
		handleDomainError(c, "发送密码重置验证码", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ResetPassword(ctx context.Context, c *app.RequestContext) {
	var body auth.ResetPasswordInput
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := d.Auth.ResetPassword(ctx, body); err != nil {
		handleDomainError(c, "重置登录密码", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) GitHubCompleteSignup(ctx context.Context, c *app.RequestContext) {
	var body struct {
		InviteToken string `json:"inviteToken"`
		InviteCode  string `json:"inviteCode"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	res, err := d.Auth.CompleteGitHubSignup(ctx, body.InviteToken, body.InviteCode)
	if err != nil {
		handleDomainError(c, "补充邀请码完成 GitHub 注册", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) GitHubOAuthCallback(ctx context.Context, c *app.RequestContext) {
	var body struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	var sessionUserID uint64
	if token := parseBearerToken(c); token != "" {
		user, err := d.Auth.ResolveSession(ctx, token)
		if err != nil {
			if errors.Is(err, auth.ErrAccountArchived) || errors.Is(err, auth.ErrAccountDisabled) {
				respondError(c, consts.StatusUnauthorized, "登录状态已失效，请重新登录")
				return
			}
			if !errors.Is(err, auth.ErrInvalidState) && !errors.Is(err, store.ErrNotFound) {
				handleDomainError(c, "解析当前登录会话", err)
				return
			}
		} else if user != nil {
			sessionUserID = user.ID
		}
	}
	res, err := d.Auth.CompleteGitHubOAuthCallback(ctx, d.requestOrigin(c), body.Code, body.State, sessionUserID)
	if err != nil {
		handleDomainError(c, "兑换 GitHub Web OAuth 授权", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}
