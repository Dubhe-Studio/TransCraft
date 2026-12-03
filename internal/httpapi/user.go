package httpapi

import (
	"context"
	"net/url"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/auth"
	"transcraft/internal/language"
	"transcraft/internal/store"
)

func (d *Deps) GetMe(_ context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	c.JSON(consts.StatusOK, auth.ToUserView(user))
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
	c.JSON(consts.StatusOK, auth.ToUserView(updated))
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

func (d *Deps) SearchUsers(ctx context.Context, c *app.RequestContext) {
	keyword := c.Query("q")
	list, err := d.Users.Search(ctx, keyword)
	if err != nil {
		handleDomainError(c, "检索站内用户", err)
		return
	}
	type userOption struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		AvatarURL   string `json:"avatarUrl"`
	}
	out := make([]userOption, 0, len(list))
	for _, item := range list {
		out = append(out, userOption{
			Username:    item.Username,
			DisplayName: item.DisplayName,
			AvatarURL:   item.AvatarURL,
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
		AvatarURL:          user.AvatarURL,
		PrimaryLanguage:    user.PrimaryLanguage,
		SecondaryLanguages: secondary,
		Followed:           followedOut,
	})
}
