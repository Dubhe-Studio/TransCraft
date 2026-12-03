// Package migration 提供与 Weblate 官方 REST 接口对接的实例探测、异步数据迁移与失败重试引擎。
package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxPaginationPages = 500

// WeblateSiteMeta 描述探测到的 Weblate 站点版本、标题与用户数。
type WeblateSiteMeta struct {
	Version   string
	SiteTitle string
	UserCount int
}

// WeblateProject 描述 Weblate 接口返回的项目摘要。
type WeblateProject struct {
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	Web               string `json:"web"`
	SourceLanguageRaw any    `json:"source_language"`
}

// WeblateComponent 描述 Weblate 接口返回的部件配置与仓库信息。
type WeblateComponent struct {
	Slug               string `json:"slug"`
	Name               string `json:"name"`
	Repo               string `json:"repo"`
	Branch             string `json:"branch"`
	FileMask           string `json:"filemask"`
	Template           string `json:"template"`
	ProjectSlug        string `json:"-"`
	SourceLanguageCode string `json:"-"`
	Project            any    `json:"project"`
	SourceLanguageRaw  any    `json:"source_language"`
}

// WeblateTranslation 描述部件下单个语言的翻译清单项。
type WeblateTranslation struct {
	LanguageCode string
	Total        int
}

// WeblateUnit 描述单个词条在特定语言下的原文、译文、审校状态及建议。
type WeblateUnit struct {
	Context     string
	Key         string
	Source      string
	Target      string
	Approved    bool
	Translated  bool
	Suggestions []WeblateSuggestion
}

// WeblateSuggestion 描述尚未处理的外部翻译建议。
type WeblateSuggestion struct {
	Author  string
	Value   string
	Created string
}

// WeblateUser 描述从 Weblate 拉取的用户资料记录。
type WeblateUser struct {
	Username    string `json:"username"`
	FullName    string `json:"full_name"`
	Email       string `json:"email"`
	IsSuperuser bool   `json:"is_superuser"`
}

// WeblateClient 抽象 Weblate REST API 访问契约，便于单测注入模拟服务端。
type WeblateClient interface {
	// FetchSiteMeta 校验实例连通性与 API 令牌权限，并返回站点标题、版本与用户规模。
	FetchSiteMeta(ctx context.Context, baseURL, apiToken string) (*WeblateSiteMeta, error)
	// ListProjects 分页拉取全部项目清单。
	ListProjects(ctx context.Context, baseURL, apiToken string) ([]WeblateProject, error)
	// ListComponents 分页拉取全部部件清单。
	ListComponents(ctx context.Context, baseURL, apiToken string) ([]WeblateComponent, error)
	// ListTranslations 拉取指定部件下全部目标语言概览。
	ListTranslations(ctx context.Context, baseURL, apiToken, projectSlug, componentSlug string) ([]WeblateTranslation, error)
	// ListUnits 分页拉取指定部件在某个语言下的全部翻译单元（含待处理建议）。
	ListUnits(ctx context.Context, baseURL, apiToken, projectSlug, componentSlug, langCode string) ([]WeblateUnit, error)
	// ListUsers 分页拉取站点用户资料，用于在迁移中可选重建用户账号。
	ListUsers(ctx context.Context, baseURL, apiToken string) ([]WeblateUser, error)
}

type httpWeblateClient struct {
	httpClient *http.Client
}

// NewHTTPWeblateClient 构造连接真实 Weblate API 的分页 HTTP 客户端，禁止跨域重定向防令牌泄露。
func NewHTTPWeblateClient() WeblateClient {
	return &httpWeblateClient{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("Weblate 重定向次数过多")
				}
				if len(via) > 0 && !sameOriginURL(via[0].URL, req.URL) {
					return errors.New("拒绝跟踪跨域重定向，防止 API 令牌泄露")
				}
				return nil
			},
		},
	}
}

func normalizedHostPort(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port == "" {
		return host
	}
	return host + ":" + port
}

func sameOriginURL(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && normalizedHostPort(a) == normalizedHostPort(b)
}

// ValidateBaseURL 校验 Weblate 访问根地址仅使用 http 或 https 协议且包含合法主机。
func ValidateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("Weblate 地址格式不正确: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("请输入以 http:// 或 https:// 开头的合法 Weblate 地址")
	}
	if parsed.Host == "" {
		return "", errors.New("Weblate 地址缺少主机名")
	}
	return trimmed, nil
}

func scrubToken(msg, token string) string {
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "***")
}

func resolveSameOriginNext(baseURL, nextRaw string) (string, bool) {
	if strings.TrimSpace(nextRaw) == "" {
		return "", false
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", false
	}
	nextParsed, err := url.Parse(nextRaw)
	if err != nil {
		return "", false
	}
	resolved := base.ResolveReference(nextParsed)
	if !sameOriginURL(base, resolved) {
		return "", false
	}
	return resolved.String(), true
}

func (c *httpWeblateClient) getJSON(ctx context.Context, baseURL, endpoint, apiToken string) ([]byte, http.Header, error) {
	target := endpoint
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		target = baseURL + endpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Token "+apiToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "TransCraft/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("连接 Weblate 实例失败: %s", scrubToken(err.Error(), apiToken))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("读取 Weblate 响应失败: %s", scrubToken(err.Error(), apiToken))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, nil, errors.New("Weblate API 令牌无效或权限不足（需管理员令牌）")
	}
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("Weblate 接口返回状态 %d: %s", resp.StatusCode, scrubToken(strings.TrimSpace(string(body)), apiToken))
	}
	return body, resp.Header, nil
}

func (c *httpWeblateClient) FetchSiteMeta(ctx context.Context, baseURL, apiToken string) (*WeblateSiteMeta, error) {
	cleanURL, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	raw, headers, err := c.getJSON(ctx, cleanURL, "/api/projects/?page_size=1", apiToken)
	if err != nil {
		return nil, err
	}
	var rootProbe struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(raw, &rootProbe); err != nil {
		return nil, fmt.Errorf("目标地址未返回合法的 Weblate 项目 JSON 接口: %w", err)
	}

	userCount := 0
	userRaw, _, uErr := c.getJSON(ctx, cleanURL, "/api/users/?page_size=1", apiToken)
	if uErr != nil {
		log.Printf("[migration] 查询 Weblate 用户数失败（可能无用户列表权限）: %v", uErr)
	} else {
		var uPage struct {
			Count int `json:"count"`
		}
		if jsonErr := json.Unmarshal(userRaw, &uPage); jsonErr != nil {
			log.Printf("[migration] 解析 Weblate 用户数响应失败: %v", jsonErr)
		} else {
			userCount = uPage.Count
		}
	}

	version := strings.TrimSpace(headers.Get("X-Weblate-Version"))
	if version == "" {
		version = "Weblate API"
	}
	parsed, parseErr := url.Parse(cleanURL)
	if parseErr != nil {
		return nil, parseErr
	}
	siteTitle := "Weblate"
	if parsed.Hostname() != "" {
		siteTitle = parsed.Hostname()
	}
	return &WeblateSiteMeta{
		Version:   version,
		SiteTitle: siteTitle,
		UserCount: userCount,
	}, nil
}

func extractSlugField(v any) string {
	switch val := v.(type) {
	case string:
		trimmed := strings.TrimRight(val, "/")
		if idx := strings.LastIndex(trimmed, "/"); idx >= 0 {
			return trimmed[idx+1:]
		}
		return trimmed
	case map[string]any:
		if s, ok := val["slug"].(string); ok && s != "" {
			return s
		}
		if s, ok := val["code"].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func (c *httpWeblateClient) ListProjects(ctx context.Context, baseURL, apiToken string) ([]WeblateProject, error) {
	cleanURL, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	nextURL := cleanURL + "/api/projects/?page_size=100"
	visited := make(map[string]bool)
	out := make([]WeblateProject, 0)
	for pageNum := 0; nextURL != "" && pageNum < maxPaginationPages; pageNum++ {
		if visited[nextURL] {
			break
		}
		visited[nextURL] = true
		raw, _, err := c.getJSON(ctx, cleanURL, nextURL, apiToken)
		if err != nil {
			return nil, err
		}
		var page struct {
			Next    string           `json:"next"`
			Results []WeblateProject `json:"results"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("解析 Weblate 项目列表失败: %w", err)
		}
		out = append(out, page.Results...)
		next, ok := resolveSameOriginNext(cleanURL, page.Next)
		if !ok {
			break
		}
		nextURL = next
	}
	return out, nil
}

func (c *httpWeblateClient) ListComponents(ctx context.Context, baseURL, apiToken string) ([]WeblateComponent, error) {
	cleanURL, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	nextURL := cleanURL + "/api/components/?page_size=100"
	visited := make(map[string]bool)
	out := make([]WeblateComponent, 0)
	for pageNum := 0; nextURL != "" && pageNum < maxPaginationPages; pageNum++ {
		if visited[nextURL] {
			break
		}
		visited[nextURL] = true
		raw, _, err := c.getJSON(ctx, cleanURL, nextURL, apiToken)
		if err != nil {
			return nil, err
		}
		var page struct {
			Next    string             `json:"next"`
			Results []WeblateComponent `json:"results"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("解析 Weblate 部件列表失败: %w", err)
		}
		for _, item := range page.Results {
			item.ProjectSlug = extractSlugField(item.Project)
			item.SourceLanguageCode = extractSlugField(item.SourceLanguageRaw)
			out = append(out, item)
		}
		next, ok := resolveSameOriginNext(cleanURL, page.Next)
		if !ok {
			break
		}
		nextURL = next
	}
	return out, nil
}

func (c *httpWeblateClient) ListTranslations(ctx context.Context, baseURL, apiToken, projectSlug, componentSlug string) ([]WeblateTranslation, error) {
	cleanURL, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/api/components/%s/%s/translations/?page_size=100", cleanURL, url.PathEscape(projectSlug), url.PathEscape(componentSlug))
	visited := make(map[string]bool)
	out := make([]WeblateTranslation, 0)
	for pageNum := 0; endpoint != "" && pageNum < maxPaginationPages; pageNum++ {
		if visited[endpoint] {
			break
		}
		visited[endpoint] = true
		raw, _, err := c.getJSON(ctx, cleanURL, endpoint, apiToken)
		if err != nil {
			return nil, err
		}
		var page struct {
			Next    string `json:"next"`
			Results []struct {
				LanguageCode string `json:"language_code"`
				Language     any    `json:"language"`
				Total        int    `json:"total"`
			} `json:"results"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("解析 Weblate 语言列表失败: %w", err)
		}
		for _, r := range page.Results {
			code := strings.TrimSpace(r.LanguageCode)
			if code == "" {
				code = extractSlugField(r.Language)
			}
			if code != "" {
				out = append(out, WeblateTranslation{LanguageCode: code, Total: r.Total})
			}
		}
		next, ok := resolveSameOriginNext(cleanURL, page.Next)
		if !ok {
			break
		}
		endpoint = next
	}
	return out, nil
}

func extractTextField(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case []any:
		if len(val) > 0 {
			if s, ok := val[0].(string); ok {
				return s
			}
		}
	}
	return ""
}

func (c *httpWeblateClient) ListUnits(ctx context.Context, baseURL, apiToken, projectSlug, componentSlug, langCode string) ([]WeblateUnit, error) {
	cleanURL, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/api/translations/%s/%s/%s/units/?page_size=200", cleanURL, url.PathEscape(projectSlug), url.PathEscape(componentSlug), url.PathEscape(langCode))
	visited := make(map[string]bool)
	out := make([]WeblateUnit, 0)
	for pageNum := 0; endpoint != "" && pageNum < maxPaginationPages; pageNum++ {
		if visited[endpoint] {
			break
		}
		visited[endpoint] = true
		raw, _, err := c.getJSON(ctx, cleanURL, endpoint, apiToken)
		if err != nil {
			return nil, err
		}
		var page struct {
			Next    string `json:"next"`
			Results []struct {
				Context     string `json:"context"`
				Key         string `json:"key"`
				Source      any    `json:"source"`
				Target      any    `json:"target"`
				Approved    bool   `json:"approved"`
				Translated  bool   `json:"translated"`
				Suggestions []struct {
					User    string `json:"user"`
					Value   string `json:"value"`
					Created string `json:"created"`
				} `json:"suggestions"`
			} `json:"results"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("解析 Weblate 词条单元失败: %w", err)
		}
		for _, u := range page.Results {
			entryKey := strings.TrimSpace(u.Context)
			if entryKey == "" {
				entryKey = strings.TrimSpace(u.Key)
			}
			if entryKey == "" {
				continue
			}
			suggs := make([]WeblateSuggestion, 0, len(u.Suggestions))
			for _, sg := range u.Suggestions {
				if strings.TrimSpace(sg.Value) != "" {
					suggs = append(suggs, WeblateSuggestion{
						Author:  strings.TrimSpace(sg.User),
						Value:   sg.Value,
						Created: sg.Created,
					})
				}
			}
			out = append(out, WeblateUnit{
				Context:     u.Context,
				Key:         entryKey,
				Source:      extractTextField(u.Source),
				Target:      extractTextField(u.Target),
				Approved:    u.Approved,
				Translated:  u.Translated,
				Suggestions: suggs,
			})
		}
		next, ok := resolveSameOriginNext(cleanURL, page.Next)
		if !ok {
			break
		}
		endpoint = next
	}
	return out, nil
}

func (c *httpWeblateClient) ListUsers(ctx context.Context, baseURL, apiToken string) ([]WeblateUser, error) {
	cleanURL, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	endpoint := cleanURL + "/api/users/?page_size=100"
	visited := make(map[string]bool)
	out := make([]WeblateUser, 0)
	for pageNum := 0; endpoint != "" && pageNum < maxPaginationPages; pageNum++ {
		if visited[endpoint] {
			break
		}
		visited[endpoint] = true
		raw, _, err := c.getJSON(ctx, cleanURL, endpoint, apiToken)
		if err != nil {
			return nil, err
		}
		var page struct {
			Next    string        `json:"next"`
			Results []WeblateUser `json:"results"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("解析 Weblate 用户列表失败: %w", err)
		}
		out = append(out, page.Results...)
		next, ok := resolveSameOriginNext(cleanURL, page.Next)
		if !ok {
			break
		}
		endpoint = next
	}
	return out, nil
}
