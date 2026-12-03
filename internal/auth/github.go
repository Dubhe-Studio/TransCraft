package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// GitHubDeviceCodeResponse 对应 GitHub 设备授权初始接口返回的设备码与用户核验码。
type GitHubDeviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// GitHubTokenResponse 对应 GitHub 设备轮询与 OAuth 换取访问令牌的统一响应结构。
type GitHubTokenResponse struct {
	AccessToken      string `json:"access_token"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Interval         int    `json:"interval"`
}

// GitHubUser 描述从 GitHub 用户接口拉取的身份摘要与已验证主邮箱。
type GitHubUser struct {
	ID            string
	Login         string
	Name          string
	AvatarURL     string
	Email         string
	EmailVerified bool
}

// GitHubClient 抽象 GitHub 设备授权流与网页开放授权所需的上游 HTTP 通信，便于测试替身注入。
type GitHubClient interface {
	// RequestDeviceCode 向 GitHub 申请设备验证码，对应仅配置 Client ID 的无密钥流程。
	RequestDeviceCode(ctx context.Context, clientID string) (*GitHubDeviceCodeResponse, error)
	// PollDeviceToken 查询用户是否已完成设备授权确认。
	PollDeviceToken(ctx context.Context, clientID, deviceCode string) (*GitHubTokenResponse, error)
	// ExchangeOAuthCode 使用授权码与 Client Secret 兑换 GitHub 访问令牌。
	ExchangeOAuthCode(ctx context.Context, clientID, clientSecret, code, redirectURI string) (*GitHubTokenResponse, error)
	// FetchUser 拉取授权账号的 ID、登录名、头像以及已验证邮箱。
	FetchUser(ctx context.Context, accessToken string) (*GitHubUser, error)
	// AuthorizeBaseURL 返回拼接跳转用户授权页的浏览器地址前缀。
	AuthorizeBaseURL() string
}

type httpGitHubClient struct {
	webBaseURL string
	apiBaseURL string
	httpClient *http.Client
}

// NewGitHubClient 构造真实连接 GitHub 官方站点的客户端；传入空地址时默认使用官方域名。
func NewGitHubClient(webBaseURL, apiBaseURL string) GitHubClient {
	web := strings.TrimRight(strings.TrimSpace(webBaseURL), "/")
	if web == "" {
		web = "https://github.com"
	}
	api := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if api == "" {
		api = "https://api.github.com"
	}
	return &httpGitHubClient{
		webBaseURL: web,
		apiBaseURL: api,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *httpGitHubClient) AuthorizeBaseURL() string {
	return c.webBaseURL + "/login/oauth/authorize"
}

func (c *httpGitHubClient) postFormJSON(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "TransCraft/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("请求 GitHub 接口失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("读取 GitHub 响应失败: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("GitHub 接口返回异常状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析 GitHub JSON 响应失败: %w", err)
	}
	return nil
}

func (c *httpGitHubClient) RequestDeviceCode(ctx context.Context, clientID string) (*GitHubDeviceCodeResponse, error) {
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("scope", "read:user user:email")
	var out GitHubDeviceCodeResponse
	if err := c.postFormJSON(ctx, c.webBaseURL+"/login/device/code", form, &out); err != nil {
		return nil, err
	}
	if out.DeviceCode == "" || out.UserCode == "" {
		return nil, fmt.Errorf("GitHub 未返回有效的设备授权码")
	}
	if out.Interval <= 0 {
		out.Interval = 5
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 900
	}
	return &out, nil
}

func (c *httpGitHubClient) PollDeviceToken(ctx context.Context, clientID, deviceCode string) (*GitHubTokenResponse, error) {
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("device_code", deviceCode)
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	var out GitHubTokenResponse
	if err := c.postFormJSON(ctx, c.webBaseURL+"/login/oauth/access_token", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *httpGitHubClient) ExchangeOAuthCode(ctx context.Context, clientID, clientSecret, code, redirectURI string) (*GitHubTokenResponse, error) {
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("code", code)
	if redirectURI != "" {
		form.Set("redirect_uri", redirectURI)
	}
	var out GitHubTokenResponse
	if err := c.postFormJSON(ctx, c.webBaseURL+"/login/oauth/access_token", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *httpGitHubClient) getAPI(ctx context.Context, path, accessToken string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TransCraft/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("请求 GitHub 用户接口失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("读取 GitHub 用户响应失败: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("GitHub 用户接口返回状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析 GitHub 用户信息失败: %w", err)
	}
	return nil
}

func (c *httpGitHubClient) FetchUser(ctx context.Context, accessToken string) (*GitHubUser, error) {
	var raw struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	if err := c.getAPI(ctx, "/user", accessToken, &raw); err != nil {
		return nil, err
	}
	if raw.ID == 0 || raw.Login == "" {
		return nil, fmt.Errorf("GitHub 返回的用户标识为空")
	}

	email := ""
	emailVerified := false
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := c.getAPI(ctx, "/user/emails", accessToken, &emails); err != nil {
		// 若仅获授公开资料范围，记录错误后退回使用个人资料邮箱（但不视为已验证邮箱）
		log.Printf("[github-auth] 拉取用户邮箱列表失败: %v", err)
		email = strings.TrimSpace(raw.Email)
	} else {
		for _, item := range emails {
			if item.Verified && item.Primary {
				email = strings.TrimSpace(item.Email)
				emailVerified = true
				break
			}
		}
		if email == "" {
			for _, item := range emails {
				if item.Verified {
					email = strings.TrimSpace(item.Email)
					emailVerified = true
					break
				}
			}
		}
	}

	displayName := strings.TrimSpace(raw.Name)
	if displayName == "" {
		displayName = raw.Login
	}
	return &GitHubUser{
		ID:            strconv.FormatInt(raw.ID, 10),
		Login:         raw.Login,
		Name:          displayName,
		AvatarURL:     raw.AvatarURL,
		Email:         email,
		EmailVerified: emailVerified,
	}, nil
}
