package vcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type httpPullRequestHost struct {
	apiBaseURL       string
	httpClient       *http.Client
	forkPollInterval time.Duration
}

// NewHTTPPullRequestHost 构造基于 GitHub REST API 的拉取请求客户端。
func NewHTTPPullRequestHost(apiBaseURL string) PullRequestHost {
	base := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	return &httpPullRequestHost{
		apiBaseURL:       base,
		httpClient:       &http.Client{Timeout: 20 * time.Second},
		forkPollInterval: time.Second,
	}
}

type gitHubRepoPayload struct {
	Name     string `json:"name"`
	CloneURL string `json:"clone_url"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (h *httpPullRequestHost) resolveAuthenticatedLogin(ctx context.Context, token string) (string, error) {
	endpoint := h.apiBaseURL + "/user"
	raw, _, err := h.doJSONWithStatus(ctx, http.MethodGet, endpoint, token, nil)
	if err != nil {
		return "", fmt.Errorf("查询 GitHub 令牌所属账号失败: %w", err)
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(raw, &user); err != nil {
		return "", fmt.Errorf("解析 GitHub 用户响应失败: %w", err)
	}
	login := strings.TrimSpace(user.Login)
	if login == "" {
		return "", errors.New("无法识别 GitHub 访问令牌对应的用户名")
	}
	return login, nil
}

func (h *httpPullRequestHost) EnsureFork(ctx context.Context, token, upstreamOwner, upstreamRepo, forkOwner string) (*ForkInfo, error) {
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return nil, errors.New("检查或自动创建 GitHub Fork 仓库需要有效的访问令牌")
	}
	targetOwner := strings.TrimSpace(forkOwner)
	authLogin := ""
	if targetOwner == "" {
		resolvedLogin, err := h.resolveAuthenticatedLogin(ctx, trimmedToken)
		if err != nil {
			return nil, err
		}
		authLogin = resolvedLogin
		targetOwner = resolvedLogin
	}
	if strings.EqualFold(targetOwner, strings.TrimSpace(upstreamOwner)) {
		return nil, errors.New("Fork 所有者不能与上游仓库所有者相同；如需在原仓库提 PR，请切换为原仓库分支模式")
	}

	checkURL := fmt.Sprintf("%s/repos/%s/%s", h.apiBaseURL, url.PathEscape(targetOwner), url.PathEscape(upstreamRepo))
	existingRaw, statusCode, getErr := h.doJSONWithStatus(ctx, http.MethodGet, checkURL, trimmedToken, nil)
	if getErr == nil {
		var existing gitHubRepoPayload
		if err := json.Unmarshal(existingRaw, &existing); err != nil {
			return nil, fmt.Errorf("解析 GitHub Fork 仓库响应失败: %w", err)
		}
		ownerLogin := strings.TrimSpace(existing.Owner.Login)
		if ownerLogin == "" {
			ownerLogin = targetOwner
		}
		cloneURL := strings.TrimSpace(existing.CloneURL)
		if cloneURL == "" {
			cloneURL = fmt.Sprintf("https://github.com/%s/%s.git", ownerLogin, upstreamRepo)
		}
		return &ForkInfo{Owner: ownerLogin, CloneURL: cloneURL}, nil
	}
	if statusCode != http.StatusNotFound {
		return nil, getErr
	}

	if authLogin == "" {
		resolvedLogin, err := h.resolveAuthenticatedLogin(ctx, trimmedToken)
		if err != nil {
			return nil, err
		}
		authLogin = resolvedLogin
	}

	forkEndpoint := fmt.Sprintf("%s/repos/%s/%s/forks", h.apiBaseURL, url.PathEscape(upstreamOwner), url.PathEscape(upstreamRepo))
	payload := map[string]string{}
	if !strings.EqualFold(targetOwner, authLogin) {
		payload["organization"] = targetOwner
	}
	createdRaw, _, postErr := h.doJSONWithStatus(ctx, http.MethodPost, forkEndpoint, trimmedToken, payload)
	if postErr != nil {
		return nil, fmt.Errorf("自动创建 GitHub Fork 仓库失败: %w", postErr)
	}
	var created gitHubRepoPayload
	if err := json.Unmarshal(createdRaw, &created); err != nil {
		return nil, fmt.Errorf("解析新建 GitHub Fork 响应失败: %w", err)
	}
	createdOwner := strings.TrimSpace(created.Owner.Login)
	if createdOwner == "" {
		createdOwner = targetOwner
	}
	createdName := strings.TrimSpace(created.Name)
	if createdName == "" {
		createdName = upstreamRepo
	}
	cloneURL := strings.TrimSpace(created.CloneURL)
	if cloneURL == "" {
		cloneURL = fmt.Sprintf("https://github.com/%s/%s.git", createdOwner, createdName)
	}

	pollURL := fmt.Sprintf("%s/repos/%s/%s", h.apiBaseURL, url.PathEscape(createdOwner), url.PathEscape(createdName))
	pollInterval := h.forkPollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(pollInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		pollRaw, pollStatus, pollErr := h.doJSONWithStatus(ctx, http.MethodGet, pollURL, trimmedToken, nil)
		if pollErr == nil {
			var polled gitHubRepoPayload
			if err := json.Unmarshal(pollRaw, &polled); err == nil {
				if strings.TrimSpace(polled.Owner.Login) != "" {
					createdOwner = strings.TrimSpace(polled.Owner.Login)
				}
				if strings.TrimSpace(polled.CloneURL) != "" {
					cloneURL = strings.TrimSpace(polled.CloneURL)
				}
			}
			return &ForkInfo{Owner: createdOwner, CloneURL: cloneURL}, nil
		}
		if pollStatus != http.StatusNotFound {
			return nil, pollErr
		}
	}
	return nil, fmt.Errorf("GitHub Fork 仓库 %s/%s 初始化超时，请稍后重试推送", createdOwner, createdName)
}

func (h *httpPullRequestHost) EnsurePullRequest(ctx context.Context, token string, spec PullRequestSpec) (*PullRequestInfo, error) {
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("创建或更新 GitHub 拉取请求需要有效的访问令牌")
	}

	// 同仓库 PR 在 GET /pulls?head= 中也需携带 owner:branch 前缀才能准确命中既有 PR
	listHead := spec.Head
	if !strings.Contains(listHead, ":") {
		listHead = spec.Owner + ":" + listHead
	}
	query := url.Values{}
	query.Set("state", "open")
	query.Set("head", listHead)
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
	raw, _, err := h.doJSONWithStatus(ctx, method, endpoint, token, payload)
	return raw, err
}

func (h *httpPullRequestHost) doJSONWithStatus(ctx context.Context, method, endpoint, token string, payload any) ([]byte, int, error) {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TransCraft/1.0")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("调用 GitHub 接口失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("读取 GitHub 响应失败: %w", err)
	}
	if resp.StatusCode >= 400 {
		return raw, resp.StatusCode, fmt.Errorf("GitHub 接口返回异常状态 %d: %s", resp.StatusCode, redactSecrets(strings.TrimSpace(string(raw)), token))
	}
	return raw, resp.StatusCode, nil
}
