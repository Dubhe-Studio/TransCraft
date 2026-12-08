package vcs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"transcraft/internal/auth"
	"transcraft/internal/model"
)

const (
	// SettingGitConfig 存储管理后台动态配置的站点级 Git 默认行为与加密令牌。
	SettingGitConfig = "vcs.git"
	// DefaultPRBranchPrefix 为未显式填写分支名时创建 Pull Request 使用的默认分支前缀。
	DefaultPRBranchPrefix = "transcraft"

	// PushModeInherit 表示部件不覆盖推送方式，跟随管理后台全局配置。
	PushModeInherit = ""
	// PushModeDirect 表示直接向目标仓库目标分支提交并推送变更。
	PushModeDirect = "direct"
	// PushModePR 表示通过提交专用分支并在 GitHub 发起 Pull Request 同步变更。
	PushModePR = "pr"

	// PRForkModeInherit 表示部件不覆盖创建 Pull Request 时的 Fork 策略，跟随全局配置。
	PRForkModeInherit = ""
	// PRForkModeFork 表示推送至 Fork 仓库并发起跨仓库 Pull Request。
	PRForkModeFork = "fork"
	// PRForkModeSameRepo 表示直接在上游原仓库创建专用 PR 分支并发起同仓库 Pull Request。
	PRForkModeSameRepo = "same_repo"
)

// GitAdminConfig 为管理后台展示的脱敏站点全局 Git 配置视图，绝不回传明文令牌。
type GitAdminConfig struct {
	AuthorName     string `json:"authorName"`
	AuthorEmail    string `json:"authorEmail"`
	HasToken       bool   `json:"hasToken"`
	TokenSource    string `json:"tokenSource"`
	PushMode       string `json:"pushMode"`
	PRUseFork      bool   `json:"prUseFork"`
	ForkOwner      string `json:"forkOwner"`
	PRBranchPrefix string `json:"prBranchPrefix"`
	// Source 标明当前生效配置来源：database（管理后台保存）或 file（启动配置文件）。
	Source string `json:"source"`
}

// GitConfigUpdate 封装管理员提交保存站点全局 Git 默认配置与访问令牌时的参数。
type GitConfigUpdate struct {
	AuthorName     string  `json:"authorName"`
	AuthorEmail    string  `json:"authorEmail"`
	GitHubToken    *string `json:"githubToken"`
	ClearToken     bool    `json:"clearToken"`
	PushMode       string  `json:"pushMode"`
	PRUseFork      bool    `json:"prUseFork"`
	ForkOwner      string  `json:"forkOwner"`
	PRBranchPrefix string  `json:"prBranchPrefix"`
}

type storedGitConfig struct {
	AuthorName     string `json:"authorName"`
	AuthorEmail    string `json:"authorEmail"`
	EncryptedToken string `json:"encryptedToken"`
	PushMode       string `json:"pushMode"`
	PRUseFork      bool   `json:"prUseFork"`
	ForkOwner      string `json:"forkOwner"`
	PRBranchPrefix string `json:"prBranchPrefix"`
}

type siteGitConfigMeta struct {
	source         string
	authorName     string
	authorEmail    string
	encryptedToken string
	fallbackToken  string
	hasToken       bool
	tokenSource    string
	pushMode       string
	prUseFork      bool
	forkOwner      string
	prBranchPrefix string
}

type resolvedPushBehavior struct {
	effectivePushMode  string
	pushModeSource     string
	effectivePRUseFork bool
	prForkModeSource   string
	effectiveForkOwner string
	effectivePRBranch  string
}

func containsGitControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// NormalizePushMode 校验并规范化部件级推送策略（空串或 inherit 均规范为空串表示继承全局）。
func NormalizePushMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "inherit":
		return PushModeInherit, nil
	case PushModeDirect:
		return PushModeDirect, nil
	case PushModePR:
		return PushModePR, nil
	default:
		return "", &auth.InputError{Status: 400, Message: "推送方式仅支持跟随全局、direct（直接提交）或 pr（创建 PR）"}
	}
}

// NormalizePRForkMode 校验并规范化部件级 PR Fork 策略（空串或 inherit 规范为空串表示继承全局）。
func NormalizePRForkMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "inherit":
		return PRForkModeInherit, nil
	case PRForkModeFork:
		return PRForkModeFork, nil
	case PRForkModeSameRepo:
		return PRForkModeSameRepo, nil
	default:
		return "", &auth.InputError{Status: 400, Message: "PR Fork 策略仅支持跟随全局、fork（Fork 仓库）或 same_repo（原仓库分支）"}
	}
}

// NormalizeGlobalPushMode 校验并规范化站点全局默认推送方式（缺省为 direct）。
func NormalizeGlobalPushMode(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == PushModeDirect {
		return PushModeDirect, nil
	}
	if trimmed == PushModePR {
		return PushModePR, nil
	}
	return "", &auth.InputError{Status: 400, Message: "全局默认推送方式仅支持 direct（直接提交）或 pr（创建 PR）"}
}

// NormalizeForkOwner 校验并清理 GitHub Fork 所有者用户名或组织名称。
func NormalizeForkOwner(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 128 {
		return "", &auth.InputError{Status: 400, Message: "Fork 所有者名称长度不能超过 128 个字符"}
	}
	if containsGitControlChars(trimmed) || strings.ContainsAny(trimmed, " \t/\\") {
		return "", &auth.InputError{Status: 400, Message: "Fork 所有者名称格式不正确，请填写有效的 GitHub 用户名或组织名"}
	}
	return trimmed, nil
}

// NormalizePRBranchPrefix 校验并规范化创建 PR 时的默认分支前缀。
func NormalizePRBranchPrefix(raw string) (string, error) {
	trimmed := strings.Trim(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return DefaultPRBranchPrefix, nil
	}
	if len(trimmed) > 64 {
		return "", &auth.InputError{Status: 400, Message: "PR 分支前缀长度不能超过 64 个字符"}
	}
	if _, err := ValidateBranchName(trimmed + "/check"); err != nil {
		return "", &auth.InputError{Status: 400, Message: fmt.Sprintf("PR 分支前缀 %q 不合法", trimmed)}
	}
	return trimmed, nil
}

func normalizeAuthorIdentity(rawName, rawEmail, defaultName, defaultEmail string) (string, string, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		name = defaultName
	}
	if len(name) > 128 || containsGitControlChars(name) {
		return "", "", &auth.InputError{Status: 400, Message: "Git 提交作者名长度不能超过 128 字符且不能包含控制字符"}
	}

	email := strings.TrimSpace(rawEmail)
	if email == "" {
		email = defaultEmail
	}
	if len(email) > 255 || containsGitControlChars(email) {
		return "", "", &auth.InputError{Status: 400, Message: "Git 提交作者邮箱长度不能超过 255 字符且不能包含控制字符"}
	}
	if parsed, err := mail.ParseAddress(email); err != nil || parsed.Address != email || !strings.Contains(email, "@") {
		return "", "", &auth.InputError{Status: 400, Message: "Git 提交作者邮箱格式不正确"}
	}
	return name, email, nil
}

func (s *PartSyncer) readSiteGitConfigMeta(ctx context.Context) (siteGitConfigMeta, error) {
	if s.admin != nil {
		raw, found, err := s.admin.GetSetting(ctx, SettingGitConfig)
		if err != nil {
			return siteGitConfigMeta{}, err
		}
		if found {
			var stored storedGitConfig
			if err := json.Unmarshal([]byte(raw), &stored); err != nil {
				return siteGitConfigMeta{}, fmt.Errorf("解析站点 Git 配置失败: %w", err)
			}
			authorName := strings.TrimSpace(stored.AuthorName)
			if authorName == "" {
				authorName = s.opts.AuthorName
			}
			authorEmail := strings.TrimSpace(stored.AuthorEmail)
			if authorEmail == "" {
				authorEmail = s.opts.AuthorEmail
			}
			pushMode, pErr := NormalizeGlobalPushMode(stored.PushMode)
			if pErr != nil {
				pushMode = PushModeDirect
			}
			prPrefix, preErr := NormalizePRBranchPrefix(stored.PRBranchPrefix)
			if preErr != nil {
				prPrefix = DefaultPRBranchPrefix
			}
			hasToken := strings.TrimSpace(stored.EncryptedToken) != ""
			tokenSource := "none"
			if hasToken {
				tokenSource = "database"
			}
			return siteGitConfigMeta{
				source:         "database",
				authorName:     authorName,
				authorEmail:    authorEmail,
				encryptedToken: stored.EncryptedToken,
				hasToken:       hasToken,
				tokenSource:    tokenSource,
				pushMode:       pushMode,
				prUseFork:      stored.PRUseFork,
				forkOwner:      strings.TrimSpace(stored.ForkOwner),
				prBranchPrefix: prPrefix,
			}, nil
		}
	}

	fallbackToken := strings.TrimSpace(s.opts.SiteGitHubToken)
	hasToken := fallbackToken != ""
	tokenSource := "none"
	if hasToken {
		tokenSource = "file"
	}
	return siteGitConfigMeta{
		source:         "file",
		authorName:     s.opts.AuthorName,
		authorEmail:    s.opts.AuthorEmail,
		fallbackToken:  fallbackToken,
		hasToken:       hasToken,
		tokenSource:    tokenSource,
		pushMode:       PushModeDirect,
		prUseFork:      false,
		forkOwner:      "",
		prBranchPrefix: DefaultPRBranchPrefix,
	}, nil
}

func (s *PartSyncer) decryptSiteToken(meta siteGitConfigMeta) (string, error) {
	if meta.source == "database" {
		if strings.TrimSpace(meta.encryptedToken) == "" {
			return "", nil
		}
		if s.cipher == nil {
			return "", errors.New("缺少密钥解密器，无法读取站点 GitHub 访问令牌")
		}
		plain, err := s.cipher.Decrypt(meta.encryptedToken)
		if err != nil {
			return "", fmt.Errorf("解密站点 GitHub 访问令牌失败: %w", err)
		}
		return strings.TrimSpace(plain), nil
	}
	if meta.source == "file" {
		return meta.fallbackToken, nil
	}
	return "", nil
}

// GetAdminGitConfig 返回管理后台展示的脱敏站点全局 Git 行为配置与令牌来源。
func (s *PartSyncer) GetAdminGitConfig(ctx context.Context) (*GitAdminConfig, error) {
	meta, err := s.readSiteGitConfigMeta(ctx)
	if err != nil {
		return nil, err
	}
	return &GitAdminConfig{
		AuthorName:     meta.authorName,
		AuthorEmail:    meta.authorEmail,
		HasToken:       meta.hasToken,
		TokenSource:    meta.tokenSource,
		PushMode:       meta.pushMode,
		PRUseFork:      meta.prUseFork,
		ForkOwner:      meta.forkOwner,
		PRBranchPrefix: meta.prBranchPrefix,
		Source:         meta.source,
	}, nil
}

// UpdateAdminGitConfig 校验并持久化站点全局 Git 行为设置及加密后的全局 GitHub 令牌。
func (s *PartSyncer) UpdateAdminGitConfig(ctx context.Context, input GitConfigUpdate) (*GitAdminConfig, error) {
	if s.admin == nil {
		return nil, errors.New("站点配置存储未初始化")
	}
	authorName, authorEmail, err := normalizeAuthorIdentity(
		input.AuthorName,
		input.AuthorEmail,
		s.opts.AuthorName,
		s.opts.AuthorEmail,
	)
	if err != nil {
		return nil, err
	}
	pushMode, err := NormalizeGlobalPushMode(input.PushMode)
	if err != nil {
		return nil, err
	}
	forkOwner, err := NormalizeForkOwner(input.ForkOwner)
	if err != nil {
		return nil, err
	}
	prBranchPrefix, err := NormalizePRBranchPrefix(input.PRBranchPrefix)
	if err != nil {
		return nil, err
	}

	current, err := s.readSiteGitConfigMeta(ctx)
	if err != nil {
		return nil, err
	}

	encryptedToken := ""
	if !input.ClearToken {
		if input.GitHubToken != nil && strings.TrimSpace(*input.GitHubToken) != "" {
			plainToken := strings.TrimSpace(*input.GitHubToken)
			if len(plainToken) > 512 || containsGitControlChars(plainToken) {
				return nil, &auth.InputError{Status: 400, Message: "GitHub 访问令牌格式不正确或超出长度限制"}
			}
			if s.cipher == nil {
				return nil, errors.New("缺少密钥加密器，无法保存全局 GitHub 访问令牌")
			}
			encrypted, encErr := s.cipher.Encrypt(plainToken)
			if encErr != nil {
				return nil, fmt.Errorf("加密全局 GitHub 访问令牌失败: %w", encErr)
			}
			encryptedToken = encrypted
		} else if current.hasToken {
			if current.source == "database" {
				encryptedToken = current.encryptedToken
			} else if current.source == "file" {
				if s.cipher == nil {
					return nil, errors.New("缺少密钥加密器，无法迁移配置文件中的全局 GitHub 访问令牌")
				}
				encrypted, encErr := s.cipher.Encrypt(current.fallbackToken)
				if encErr != nil {
					return nil, fmt.Errorf("加密配置文件全局 GitHub 访问令牌失败: %w", encErr)
				}
				encryptedToken = encrypted
			}
		}
	}

	next := storedGitConfig{
		AuthorName:     authorName,
		AuthorEmail:    authorEmail,
		EncryptedToken: encryptedToken,
		PushMode:       pushMode,
		PRUseFork:      input.PRUseFork,
		ForkOwner:      forkOwner,
		PRBranchPrefix: prBranchPrefix,
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if err := s.admin.SetSetting(ctx, SettingGitConfig, string(raw)); err != nil {
		return nil, err
	}
	return s.GetAdminGitConfig(ctx)
}

func resolvePushBehavior(site siteGitConfigMeta, part *model.Part) resolvedPushBehavior {
	effectivePushMode := site.pushMode
	pushModeSource := "site"
	if part.PushMode == PushModeDirect || part.PushMode == PushModePR {
		effectivePushMode = part.PushMode
		pushModeSource = "part"
	}

	effectivePRUseFork := site.prUseFork
	prForkModeSource := "site"
	if part.PRForkMode == PRForkModeFork {
		effectivePRUseFork = true
		prForkModeSource = "part"
	} else if part.PRForkMode == PRForkModeSameRepo {
		effectivePRUseFork = false
		prForkModeSource = "part"
	}

	effectiveForkOwner := strings.TrimSpace(part.ForkOwner)
	if effectiveForkOwner == "" {
		effectiveForkOwner = strings.TrimSpace(site.forkOwner)
	}

	prBranch := strings.TrimSpace(part.ForkBranch)
	if prBranch == "" {
		slug := strings.TrimSpace(part.Slug)
		if slug == "" {
			slug = fmt.Sprintf("part-%d", part.ID)
		}
		prefix := strings.Trim(strings.TrimSpace(site.prBranchPrefix), "/")
		if prefix == "" {
			prefix = DefaultPRBranchPrefix
		}
		prBranch = prefix + "/" + slug
		if base := strings.TrimSpace(part.Branch); base != "" && prBranch == base {
			prBranch += "-l10n"
		}
	}

	return resolvedPushBehavior{
		effectivePushMode:  effectivePushMode,
		pushModeSource:     pushModeSource,
		effectivePRUseFork: effectivePRUseFork,
		prForkModeSource:   prForkModeSource,
		effectiveForkOwner: effectiveForkOwner,
		effectivePRBranch:  prBranch,
	}
}
