package httpapi

import (
	"context"
	"errors"
	"log"
	"net/url"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/utils"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/auth"
	"transcraft/internal/model"
	"transcraft/internal/store"
)

const (
	ctxUserKey  = "tc.current_user"
	ctxTokenKey = "tc.current_token"
)

func respondError(c *app.RequestContext, status int, msg string) {
	c.AbortWithStatusJSON(status, utils.H{"message": msg})
}

func handleDomainError(c *app.RequestContext, op string, err error) {
	var inputErr *auth.InputError
	if errors.As(err, &inputErr) {
		respondError(c, inputErr.Status, inputErr.Message)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		respondError(c, consts.StatusNotFound, "目标记录不存在")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		respondError(c, consts.StatusConflict, "数据已存在，请勿重复创建")
		return
	}
	if errors.Is(err, store.ErrLastOwner) {
		respondError(c, consts.StatusBadRequest, "必须保留至少一名站点所有者")
		return
	}
	log.Printf("[httpapi] %s 失败: %v", op, err)
	respondError(c, consts.StatusInternalServerError, "服务器内部错误")
}

func parseBearerToken(c *app.RequestContext) string {
	header := strings.TrimSpace(string(c.GetHeader("Authorization")))
	if len(header) < 7 || !strings.EqualFold(header[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(header[7:])
}

func (d *Deps) requireAuth(ctx context.Context, c *app.RequestContext) {
	if d.Auth == nil {
		respondError(c, consts.StatusServiceUnavailable, "认证组件未就绪")
		return
	}
	token := parseBearerToken(c)
	if token == "" {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	user, err := d.Auth.ResolveSession(ctx, token)
	if err != nil {
		if errors.Is(err, auth.ErrAccountArchived) {
			respondError(c, consts.StatusUnauthorized, "该账号已归档，登录会话已失效")
			return
		}
		if errors.Is(err, auth.ErrAccountDisabled) {
			respondError(c, consts.StatusUnauthorized, "该账号已被禁用，登录会话已失效")
			return
		}
		if errors.Is(err, auth.ErrInvalidState) || errors.Is(err, store.ErrNotFound) {
			respondError(c, consts.StatusUnauthorized, "登录状态已过期，请重新登录")
			return
		}
		handleDomainError(c, "解析登录会话", err)
		return
	}
	c.Set(ctxUserKey, user)
	c.Set(ctxTokenKey, token)
	c.Next(ctx)
}

func (d *Deps) requireAdmin(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	if user.Role != "admin" && user.Role != "owner" {
		respondError(c, consts.StatusForbidden, "仅站点管理员可执行此操作")
		return
	}
	c.Next(ctx)
}

func currentUser(c *app.RequestContext) (*model.User, bool) {
	val, ok := c.Get(ctxUserKey)
	if !ok {
		return nil, false
	}
	user, ok := val.(*model.User)
	return user, ok && user != nil
}

func currentToken(c *app.RequestContext) string {
	val, ok := c.Get(ctxTokenKey)
	if !ok {
		return ""
	}
	tok, _ := val.(string)
	return tok
}

func sanitizeOriginHost(raw string) (string, bool) {
	host := strings.TrimSpace(raw)
	if host == "" || len(host) > 255 || strings.ContainsAny(host, ",/\\@?# \t\r\n") {
		return "", false
	}
	for _, r := range host {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	parsed, err := url.Parse("http://" + host)
	if err != nil || parsed.Host != host || parsed.User != nil || parsed.Path != "" {
		return "", false
	}
	return host, true
}

func (d *Deps) fallbackOriginHost() string {
	addr := strings.TrimSpace(d.ServerAddr)
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	if host, ok := sanitizeOriginHost(addr); ok {
		return host
	}
	return "127.0.0.1:8080"
}

func (d *Deps) requestOrigin(c *app.RequestContext) string {
	if trimmed := strings.TrimRight(strings.TrimSpace(d.PublicURL), "/"); trimmed != "" {
		return trimmed
	}

	proto := strings.TrimSpace(string(c.Request.URI().Scheme()))
	host := string(c.Host())
	if d.TrustedProxy {
		if forwardedProto := strings.TrimSpace(string(c.GetHeader("X-Forwarded-Proto"))); forwardedProto != "" {
			proto = strings.TrimSpace(strings.Split(forwardedProto, ",")[0])
		}
		if forwardedHost := strings.TrimSpace(string(c.GetHeader("X-Forwarded-Host"))); forwardedHost != "" {
			host = strings.TrimSpace(strings.Split(forwardedHost, ",")[0])
		}
	}
	if proto != "http" && proto != "https" {
		proto = "http"
	}
	safeHost, ok := sanitizeOriginHost(host)
	if !ok {
		safeHost = d.fallbackOriginHost()
	}
	return proto + "://" + safeHost
}

func pathParam(c *app.RequestContext, key string) string {
	raw := c.Param(key)
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}
