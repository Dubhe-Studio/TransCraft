package vcs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type httpPullRequestHost struct {
	apiBaseURL string
	httpClient *http.Client
}

// NewHTTPPullRequestHost 构造基于 GitHub REST API 的拉取请求客户端。
func NewHTTPPullRequestHost(apiBaseURL string) PullRequestHost {
	base := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	return &httpPullRequestHost{
		apiBaseURL: base,
		httpClient: &http.Client{Timeout: 20 * time.Second},
	}
}

func (h *httpPullRequestHost) EnsurePullRequest(ctx context.Context, token string, spec PullRequestSpec) (*PullRequestInfo, error) {
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("创建或更新 GitHub 拉取请求需要有效的访问令牌")
	}

	// 先检索是否已存在同源且仍处于 open 状态的拉取请求，避免重复发 PR
	query := url.Values{}
	query.Set("state", "open")
	query.Set("head", spec.Head)
	query.Set("base", spec.Base)
	listURL := fmt.Sprintf("%s/repos/%s/%s/pulls?%s", h.apiBaseURL, url.PathEscape(spec.Owner), url.PathEscape(spec.Repo), query.Encode())

	existing, err := h.doJSON(ctx, http.MethodGet, listURL, token, nil)
	if err != nil {
		return nil, fmt.Errorf("检索已有 GitHub 拉取请求失败: %w", err)
	}
	var list []struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(existing, &list); err != nil {
		return nil, fmt.Errorf("解析 GitHub 拉取请求列表失败: %w", err)
	}
	if len(list) > 0 {
		return &PullRequestInfo{Number: list[0].Number, URL: list[0].HTMLURL}, nil
	}

	createURL := fmt.Sprintf("%s/repos/%s/%s/pulls", h.apiBaseURL, url.PathEscape(spec.Owner), url.PathEscape(spec.Repo))
	payload := map[string]string{
		"title": spec.Title,
		"head":  spec.Head,
		"base":  spec.Base,
		"body":  spec.Body,
	}
	raw, err := h.doJSON(ctx, http.MethodPost, createURL, token, payload)
	if err != nil {
		return nil, err
	}
	var created struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return nil, fmt.Errorf("解析 GitHub 拉取请求响应失败: %w", err)
	}
	return &PullRequestInfo{
		Number: created.Number,
		URL:    created.HTMLURL,
	}, nil
}

func (h *httpPullRequestHost) doJSON(ctx context.Context, method, endpoint, token string, payload any) ([]byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TransCraft/1.0")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用 GitHub PR 接口失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub PR 响应失败: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("GitHub PR 接口返回异常状态 %d: %s", resp.StatusCode, redactSecrets(strings.TrimSpace(string(raw)), token))
	}
	return raw, nil
}
