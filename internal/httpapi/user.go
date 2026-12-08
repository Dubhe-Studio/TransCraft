package httpapi

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/auth"
	"transcraft/internal/language"
	"transcraft/internal/model"
	"transcraft/internal/store"
)

func (d *Deps) GetMe(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	view, err := d.Auth.BuildUserView(ctx, user)
	if err != nil {
		handleDomainError(c, "读取用户信息", err)
		return
	}
	c.JSON(consts.StatusOK, view)
}

func (d *Deps) UpdateMe(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body struct {
		DisplayName        string   `json:"displayName"`
		AvatarURL          string   `json:"avatarUrl"`
		PrimaryLanguage    string   `json:"primaryLanguage"`
		SecondaryLanguages []string `json:"secondaryLanguages"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	displayName := strings.TrimSpace(body.DisplayName)
	if displayName == "" || len(displayName) > 128 {
		respondError(c, consts.StatusBadRequest, "显示名不能为空且不超过 128 个字符")
		return
	}
	avatarURL := strings.TrimSpace(body.AvatarURL)
	if len(avatarURL) > 512 {
		respondError(c, consts.StatusBadRequest, "头像地址长度不能超过 512 个字符")
		return
	}
	if avatarURL != "" {
		parsedAvatar, parseErr := url.Parse(avatarURL)
		if parseErr != nil || (parsedAvatar.Scheme != "http" && parsedAvatar.Scheme != "https") || parsedAvatar.Host == "" {
			respondError(c, consts.StatusBadRequest, "头像地址仅支持 http 或 https 链接")
			return
		}
	}
	if !language.IsValid(body.PrimaryLanguage) {
		respondError(c, consts.StatusBadRequest, "不支持的第一语言代码")
		return
	}
	secondary := make([]string, 0, len(body.SecondaryLanguages))
	seen := make(map[string]bool, len(body.SecondaryLanguages))
	for _, code := range body.SecondaryLanguages {
		if !language.IsValid(code) {
			respondError(c, consts.StatusBadRequest, "包含不支持的辅助语言代码")
			return
		}
		if code == body.PrimaryLanguage || seen[code] {
			continue
		}
		seen[code] = true
		secondary = append(secondary, code)
	}

	updated, err := d.Users.UpdateProfile(ctx, user.ID, store.ProfilePatch{
		DisplayName:        displayName,
		AvatarURL:          avatarURL,
		PrimaryLanguage:    body.PrimaryLanguage,
		SecondaryLanguages: secondary,
	})
	if err != nil {
		handleDomainError(c, "更新个人资料", err)
		return
	}
	view, err := d.Auth.BuildUserView(ctx, updated)
	if err != nil {
		handleDomainError(c, "读取更新后用户信息", err)
		return
	}
	c.JSON(consts.StatusOK, view)
}

func (d *Deps) ChangePassword(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := d.Auth.ChangePassword(ctx, user.ID, currentToken(c), body.OldPassword, body.NewPassword); err != nil {
		handleDomainError(c, "修改密码", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) SendBindEmailCode(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := d.Auth.SendBindEmailCode(ctx, user.ID, body.Email); err != nil {
		handleDomainError(c, "发送邮箱绑定验证码", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) BindEmail(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body auth.BindEmailInput
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	view, err := d.Auth.BindEmail(ctx, user.ID, currentToken(c), body)
	if err != nil {
		handleDomainError(c, "绑定邮箱", err)
		return
	}
	c.JSON(consts.StatusOK, view)
}

func (d *Deps) StartBindGitHubDevice(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	res, err := d.Auth.StartBindGitHubDeviceFlow(ctx, user.ID)
	if err != nil {
		handleDomainError(c, "启动 GitHub 设备绑定", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) PollBindGitHubDevice(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body struct {
		DeviceCode string `json:"deviceCode"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	res, err := d.Auth.PollBindGitHubDeviceFlow(ctx, user.ID, body.DeviceCode)
	if err != nil {
		handleDomainError(c, "查询 GitHub 设备绑定状态", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) StartBindGitHubOAuth(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body struct {
		Redirect string `json:"redirect"`
	}
	if len(c.Request.Body()) > 0 {
		if err := c.BindJSON(&body); err != nil {
			respondError(c, consts.StatusBadRequest, "请求参数格式错误")
			return
		}
	}
	res, err := d.Auth.StartBindGitHubOAuthAuthorize(ctx, user.ID, d.requestOrigin(c), body.Redirect)
	if err != nil {
		handleDomainError(c, "发起 GitHub OAuth 绑定", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) UnbindGitHub(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	view, err := d.Auth.UnbindGitHub(ctx, user.ID)
	if err != nil {
		handleDomainError(c, "解绑 GitHub", err)
		return
	}
	c.JSON(consts.StatusOK, view)
}

func (d *Deps) SearchUsers(ctx context.Context, c *app.RequestContext) {
	keyword := c.Query("q")
	list, err := d.Users.Search(ctx, keyword)
	if err != nil {
		handleDomainError(c, "检索站内用户", err)
		return
	}
	missingIDs := make([]uint64, 0)
	for _, item := range list {
		if strings.TrimSpace(item.AvatarURL) == "" {
			missingIDs = append(missingIDs, item.ID)
		}
	}
	ghByUser := make(map[uint64]model.UserIdentity, len(missingIDs))
	if len(missingIDs) > 0 {
		idents, idErr := d.Users.ListIdentitiesByUserIDs(ctx, missingIDs, "github")
		if idErr != nil {
			handleDomainError(c, "检索用户绑定身份", idErr)
			return
		}
		for _, ident := range idents {
			ghByUser[ident.UserID] = ident
		}
	}
	type userOption struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		AvatarURL   string `json:"avatarUrl"`
	}
	out := make([]userOption, 0, len(list))
	for _, item := range list {
		gh := ghByUser[item.ID]
		out = append(out, userOption{
			Username:    item.Username,
			DisplayName: item.DisplayName,
			AvatarURL:   model.ResolveAvatarURL(item.AvatarURL, gh.ExternalID, gh.ExternalAvatarURL),
		})
	}
	c.JSON(consts.StatusOK, out)
}

func (d *Deps) PublicProfile(ctx context.Context, c *app.RequestContext) {
	username := pathParam(c, "username")
	user, err := d.Users.FindByUsername(ctx, username)
	if err != nil {
		handleDomainError(c, "读取用户公开主页", err)
		return
	}
	if user.ArchivedAt != nil {
		respondError(c, consts.StatusNotFound, "用户不存在")
		return
	}
	avatarURL := strings.TrimSpace(user.AvatarURL)
	if avatarURL == "" {
		ident, idErr := d.Users.FindIdentityByUser(ctx, user.ID, "github")
		if idErr != nil && !errors.Is(idErr, store.ErrNotFound) {
			handleDomainError(c, "读取用户绑定身份", idErr)
			return
		}
		if ident != nil {
			avatarURL = model.GitHubAvatarURL(ident.ExternalID, ident.ExternalAvatarURL)
		}
	}
	secondary := []string(user.SecondaryLanguages)
	if secondary == nil {
		secondary = []string{}
	}
	followedOut := make([]projectSummaryView, 0)
	if d.Projects != nil {
		followedList, listErr := d.Projects.ListFollowed(ctx, user.ID)
		if listErr != nil {
			handleDomainError(c, "读取用户关注项目", listErr)
			return
		}
		for i := range followedList {
			followedOut = append(followedOut, toProjectSummaryView(&followedList[i], true))
		}
	}
	c.JSON(consts.StatusOK, struct {
		Username           string               `json:"username"`
		DisplayName        string               `json:"displayName"`
		AvatarURL          string               `json:"avatarUrl"`
		PrimaryLanguage    string               `json:"primaryLanguage"`
		SecondaryLanguages []string             `json:"secondaryLanguages"`
		Followed           []projectSummaryView `json:"followed"`
	}{
		Username:           user.Username,
		DisplayName:        user.DisplayName,
		AvatarURL:          avatarURL,
		PrimaryLanguage:    user.PrimaryLanguage,
		SecondaryLanguages: secondary,
		Followed:           followedOut,
	})
}
