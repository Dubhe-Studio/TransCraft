package vcs

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"transcraft/internal/model"
	"transcraft/internal/secret"
	"transcraft/internal/store"
	"transcraft/internal/translation"
)

const vcsLockTTL = 3 * time.Minute

var releaseRedisLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0
`)

// SyncerOptions 封装仓库同步器的基础设施配置与可选的测试扩展点。
type SyncerOptions struct {
	WorkspaceDir    string
	AuthorName      string
	AuthorEmail     string
	SiteGitHubToken string
	Admin           store.AdminStore
	AllowLocalRepo  bool
	ForkURLResolver func(upstreamURL, forkOwner string) (string, error)
}

// PartSyncer 负责协调部品仓库工作区、Redis 分布式锁、拉取导入与推送发 PR 流程。
type PartSyncer struct {
	projects                  store.ProjectStore
	parts                     store.PartStore
	trans                     store.TranslationStore
	admin                     store.AdminStore
	cipher                    secret.Cipher
	redis                     *redis.Client
	git                       GitRunner
	prHost                    PullRequestHost
	opts                      SyncerOptions
	forkURLResolverCustomized bool

	mu        sync.Mutex
	partLocks map[uint64]*sync.Mutex
}

// NewPartSyncer 构造部件 Git 同步协调器。
func NewPartSyncer(
	projects store.ProjectStore,
	parts store.PartStore,
	trans store.TranslationStore,
	cipher secret.Cipher,
	redisClient *redis.Client,
	gitRunner GitRunner,
	prHost PullRequestHost,
	opts SyncerOptions,
) *PartSyncer {
	if opts.WorkspaceDir == "" {
		opts.WorkspaceDir = "./data/repos"
	}
	if opts.AuthorName == "" {
		opts.AuthorName = "TransCraft"
	}
	if opts.AuthorEmail == "" {
		opts.AuthorEmail = "bot@transcraft.local"
	}
	customizedForkResolver := opts.ForkURLResolver != nil
	if opts.ForkURLResolver == nil {
		opts.ForkURLResolver = BuildForkRepoURL
	}
	return &PartSyncer{
		projects:                  projects,
		parts:                     parts,
		trans:                     trans,
		admin:                     opts.Admin,
		cipher:                    cipher,
		redis:                     redisClient,
		git:                       gitRunner,
		prHost:                    prHost,
		opts:                      opts,
		forkURLResolverCustomized: customizedForkResolver,
		partLocks:                 make(map[uint64]*sync.Mutex),
	}
}

// AllowLocalRepo 返回当前实例是否允许本地文件系统仓库路径（仅用于集成测试）。
func (s *PartSyncer) AllowLocalRepo() bool {
	return s.opts.AllowLocalRepo
}

func (s *PartSyncer) lockPart(ctx context.Context, partID uint64) (func(), error) {
	s.mu.Lock()
	pm, ok := s.partLocks[partID]
	if !ok {
		pm = &sync.Mutex{}
		s.partLocks[partID] = pm
	}
	s.mu.Unlock()

	pm.Lock()

	var lockKey, lockVal string
	if s.redis != nil {
		buf := make([]byte, 12)
		if _, err := rand.Read(buf); err != nil {
			pm.Unlock()
			return nil, fmt.Errorf("生成分布式锁令牌失败: %w", err)
		}
		lockKey = fmt.Sprintf("tc:vcs_lock:%d", partID)
		lockVal = hex.EncodeToString(buf)
		acquired, err := s.redis.SetNX(ctx, lockKey, lockVal, vcsLockTTL).Result()
		if err != nil {
			pm.Unlock()
			return nil, fmt.Errorf("获取仓库同步锁失败: %w", err)
		}
		if !acquired {
			pm.Unlock()
			return nil, errors.New("当前部件正在执行 Git 同步，请稍后重试")
		}
	}

	return func() {
		if s.redis != nil && lockKey != "" {
			unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := releaseRedisLockScript.Run(unlockCtx, s.redis, []string{lockKey}, lockVal).Err(); err != nil {
				log.Printf("[vcs] 释放部件 %d 分布式锁失败: %v", partID, err)
			}
		}
		pm.Unlock()
	}, nil
}

func (s *PartSyncer) resolveToken(ctx context.Context, proj *model.Project, part *model.Part) (token string, source string, err error) {
	if strings.TrimSpace(part.GitHubTokenEncrypted) != "" {
		plain, decErr := s.cipher.Decrypt(part.GitHubTokenEncrypted)
		if decErr != nil {
			return "", "", fmt.Errorf("解密部件 GitHub 令牌失败: %w", decErr)
		}
		if strings.TrimSpace(plain) != "" {
			return strings.TrimSpace(plain), "part", nil
		}
	}
	if strings.TrimSpace(proj.GitHubTokenEncrypted) != "" {
		plain, decErr := s.cipher.Decrypt(proj.GitHubTokenEncrypted)
		if decErr != nil {
			return "", "", fmt.Errorf("解密项目 GitHub 令牌失败: %w", decErr)
		}
		if strings.TrimSpace(plain) != "" {
			return strings.TrimSpace(plain), "project", nil
		}
	}
	siteMeta, siteErr := s.readSiteGitConfigMeta(ctx)
	if siteErr != nil {
		return "", "", siteErr
	}
	siteToken, decErr := s.decryptSiteToken(siteMeta)
	if decErr != nil {
		return "", "", decErr
	}
	if siteToken != "" {
		return siteToken, "site", nil
	}
	return "", "none", nil
}

// VerifyWebhookSignature 按部件 -> 项目 -> 站点的令牌顺序验证 GitHub Webhook HMAC-SHA256 签名。
func (s *PartSyncer) VerifyWebhookSignature(ctx context.Context, part *model.Part, payload []byte, signatureHeader string) (bool, error) {
	proj, err := s.projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		return false, err
	}
	tok, _, err := s.resolveToken(ctx, proj, part)
	if err != nil {
		return false, err
	}
	if tok == "" {
		return false, nil
	}
	const prefix = "sha256="
	sigHex := strings.TrimSpace(signatureHeader)
	if !strings.HasPrefix(sigHex, prefix) {
		return false, nil
	}
	gotMAC, err := hex.DecodeString(strings.TrimPrefix(sigHex, prefix))
	if err != nil {
		return false, nil
	}
	mac := hmac.New(sha256.New, []byte(tok))
	_, _ = mac.Write(payload)
	expectedMAC := mac.Sum(nil)
	return hmac.Equal(gotMAC, expectedMAC), nil
}

func (s *PartSyncer) effectivePaths(proj *model.Project, part *model.Part) (fileMask, templatePath, namespace string) {
	namespace = strings.TrimSpace(part.Namespace)
	if namespace == "" {
		namespace = strings.TrimSpace(proj.Namespace)
	}
	fileMask = strings.TrimSpace(part.FileMask)
	if fileMask == "" {
		fileMask = strings.TrimSpace(proj.FileMask)
	}
	if fileMask == "" {
		fileMask = "assets/<namespace>/lang/*.json"
	}
	templatePath = strings.TrimSpace(part.TemplatePath)
	if templatePath == "" {
		templatePath = strings.TrimSpace(proj.TemplatePath)
	}
	if templatePath == "" {
		templatePath = ResolveMaskPath(fileMask, namespace, proj.ReferenceLanguage)
	}
	return fileMask, templatePath, namespace
}

func (s *PartSyncer) buildStatus(ctx context.Context, proj *model.Project, part *model.Part) (SyncStatus, error) {
	pending, err := s.trans.CountDirtyTranslations(ctx, part.ID)
	if err != nil {
		return SyncStatus{}, err
	}
	tok, source, tokErr := s.resolveToken(ctx, proj, part)
	if tokErr != nil {
		log.Printf("[vcs] 查询部件 %d 状态时解析令牌失败: %v", part.ID, tokErr)
		source = "none"
		tok = ""
	}
	siteMeta, siteErr := s.readSiteGitConfigMeta(ctx)
	if siteErr != nil {
		log.Printf("[vcs] 查询部件 %d 状态时读取全局 Git 配置失败: %v", part.ID, siteErr)
		siteMeta = siteGitConfigMeta{
			source:         "file",
			authorName:     s.opts.AuthorName,
			authorEmail:    s.opts.AuthorEmail,
			pushMode:       PushModeDirect,
			prUseFork:      false,
			prBranchPrefix: DefaultPRBranchPrefix,
		}
	}
	behavior := resolvePushBehavior(siteMeta, part)
	hasToken := tok != ""
	lastAt := ""
	if part.LastSyncedAt != nil && !part.LastSyncedAt.IsZero() {
		lastAt = part.LastSyncedAt.UTC().Format(time.RFC3339)
	}
	return SyncStatus{
		PartID:              part.ID,
		RepoURL:             part.RepoURL,
		Branch:              part.Branch,
		PushMode:            part.PushMode,
		PRForkMode:          part.PRForkMode,
		ForkOwner:           part.ForkOwner,
		ForkBranch:          part.ForkBranch,
		EffectivePushMode:   behavior.effectivePushMode,
		PushModeSource:      behavior.pushModeSource,
		EffectivePRUseFork:  behavior.effectivePRUseFork,
		PRForkModeSource:    behavior.prForkModeSource,
		EffectiveForkOwner:  behavior.effectiveForkOwner,
		EffectivePRBranch:   behavior.effectivePRBranch,
		LastSyncedCommit:    part.LastSyncedCommit,
		LastSyncedAt:        lastAt,
		LastSyncStatus:      part.LastSyncStatus,
		LastSyncError:       part.LastSyncError,
		PullRequestURL:      part.PullRequestURL,
		PullRequestNumber:   part.PullRequestNumber,
		PendingTranslations: pending,
		HasToken:            hasToken,
		TokenSource:         source,
	}, nil
}

// Status 查询部件的当前版本控制同步状态及有效令牌来源。
func (s *PartSyncer) Status(ctx context.Context, partID uint64) (*SyncStatus, error) {
	part, err := s.parts.FindByID(ctx, partID)
	if err != nil {
		return nil, err
	}
	proj, err := s.projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		return nil, err
	}
	st, err := s.buildStatus(ctx, proj, part)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// SetPartToken 加密写入或清空部件级 GitHub 访问令牌。
func (s *PartSyncer) SetPartToken(ctx context.Context, partID uint64, rawToken string) error {
	trimmed := strings.TrimSpace(rawToken)
	encrypted := ""
	if trimmed != "" {
		var err error
		encrypted, err = s.cipher.Encrypt(trimmed)
		if err != nil {
			return fmt.Errorf("加密部件访问令牌失败: %w", err)
		}
	}
	return s.parts.UpdateGitHubToken(ctx, partID, encrypted)
}

// SetProjectToken 加密写入或清空项目级 GitHub 访问令牌。
func (s *PartSyncer) SetProjectToken(ctx context.Context, projectID uint64, rawToken string) error {
	trimmed := strings.TrimSpace(rawToken)
	encrypted := ""
	if trimmed != "" {
		var err error
		encrypted, err = s.cipher.Encrypt(trimmed)
		if err != nil {
			return fmt.Errorf("加密项目访问令牌失败: %w", err)
		}
	}
	return s.projects.UpdateGitHubToken(ctx, projectID, encrypted)
}

func (s *PartSyncer) ensureRepoReady(ctx context.Context, partID uint64, repoURL, branch, token string) (string, error) {
	if err := os.MkdirAll(s.opts.WorkspaceDir, 0o750); err != nil {
		return "", fmt.Errorf("创建工作区根目录失败: %w", err)
	}
	workDir := filepath.Join(s.opts.WorkspaceDir, fmt.Sprintf("part-%d", partID))
	needClone := false
	if _, err := os.Stat(filepath.Join(workDir, ".git")); errors.Is(err, os.ErrNotExist) {
		needClone = true
	} else if currentOrigin, rErr := s.git.RemoteURL(ctx, workDir); rErr != nil || currentOrigin != repoURL {
		log.Printf("[vcs] 部件 %d 仓库地址变更或损坏（origin=%q target=%q err=%v），重建工作区", partID, currentOrigin, repoURL, rErr)
		needClone = true
	}

	if needClone {
		if rmErr := os.RemoveAll(workDir); rmErr != nil {
			log.Printf("[vcs] 清理部件 %d 旧工作区失败: %v", partID, rmErr)
		}
		if cloneErr := s.git.Clone(ctx, repoURL, branch, workDir, token); cloneErr != nil {
			return "", cloneErr
		}
		return workDir, nil
	}
	if fetchErr := s.git.FetchAndReset(ctx, workDir, branch, token); fetchErr != nil {
		return "", fetchErr
	}
	return workDir, nil
}

func (s *PartSyncer) saveSyncFailure(ctx context.Context, partID uint64, syncErr error) {
	if err := s.parts.UpdateSyncState(ctx, partID, "", "error", syncErr.Error(), "", 0); err != nil {
		log.Printf("[vcs] 记录部件 %d 同步错误状态失败: %v", partID, err)
	}
}

func sanitizeTrailerField(val string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(val))
}

// PullPart 从 Git 仓库拉取最新提交并按文件掩码与模板同步源词条和无本地未推送冲突的译文。
func (s *PartSyncer) PullPart(ctx context.Context, partID uint64) (*SyncResult, error) {
	unlock, err := s.lockPart(ctx, partID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	part, err := s.parts.FindByID(ctx, partID)
	if err != nil {
		return nil, err
	}
	proj, err := s.projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		return nil, err
	}

	failAndSave := func(syncErr error) (*SyncResult, error) {
		s.saveSyncFailure(ctx, part.ID, syncErr)
		return nil, syncErr
	}

	repoURL, err := ValidateRepoURL(part.RepoURL, s.opts.AllowLocalRepo)
	if err != nil {
		return failAndSave(err)
	}
	branch, err := ValidateBranchName(part.Branch)
	if err != nil {
		return failAndSave(err)
	}
	token, _, err := s.resolveToken(ctx, proj, part)
	if err != nil {
		return failAndSave(err)
	}

	workDir, err := s.ensureRepoReady(ctx, part.ID, repoURL, branch, token)
	if err != nil {
		return failAndSave(err)
	}

	fileMask, templatePath, namespace := s.effectivePaths(proj, part)
	safeTemplateRel := ResolveMaskPath(templatePath, namespace, proj.ReferenceLanguage)
	templateFile, err := ResolveSafeWorkPath(workDir, safeTemplateRel)
	if err != nil {
		return failAndSave(err)
	}
	tplBytes, err := os.ReadFile(templateFile)
	if err != nil {
		return failAndSave(fmt.Errorf("读取模板文件 %s 失败: %w", safeTemplateRel, err))
	}
	tplItems, err := translation.ParseFlatJSON(tplBytes)
	if err != nil {
		return failAndSave(fmt.Errorf("解析模板文件 %s 失败: %w", safeTemplateRel, err))
	}

	sourceInputs := make([]store.SourceEntryInput, 0, len(tplItems))
	for _, item := range tplItems {
		if len(item.Key) > 191 {
			return failAndSave(fmt.Errorf("模板词条键 %q 长度超过 191 字符上限", item.Key))
		}
		sourceInputs = append(sourceInputs, store.SourceEntryInput{Key: item.Key, Text: item.Value})
	}
	if err := s.trans.SyncSourceEntries(ctx, part.ID, sourceInputs); err != nil {
		return failAndSave(err)
	}
	if err := s.parts.AddLanguage(ctx, part.ID, proj.ReferenceLanguage); err != nil {
		return failAndSave(err)
	}

	langFiles, err := ScanLanguageFiles(workDir, fileMask, namespace)
	if err != nil {
		return failAndSave(err)
	}
	// 模板路径始终优先于文件掩码，避免 fileMask 下存在同名参考语言文件时读取错误源词条
	langFiles[proj.ReferenceLanguage] = templateFile

	importedStrings := 0
	for langCode, absPath := range langFiles {
		raw, rErr := os.ReadFile(absPath)
		if rErr != nil {
			return failAndSave(fmt.Errorf("读取语言文件 %s 失败: %w", langCode, rErr))
		}
		kvList, pErr := translation.ParseFlatJSON(raw)
		if pErr != nil {
			return failAndSave(fmt.Errorf("解析语言文件 %s 失败: %w", langCode, pErr))
		}
		if err := s.parts.AddLanguage(ctx, part.ID, langCode); err != nil {
			return failAndSave(err)
		}
		batch := make([]model.Translation, 0, len(kvList))
		for _, kv := range kvList {
			if strings.TrimSpace(kv.Key) == "" || len(kv.Key) > 191 {
				continue
			}
			batch = append(batch, model.Translation{
				PartID:       part.ID,
				LanguageCode: langCode,
				EntryKey:     kv.Key,
				TargetText:   kv.Value,
				Approved:     kv.Value != "",
				UpdatedBy:    "git",
			})
			if kv.Value != "" {
				importedStrings++
			}
		}
		if err := s.trans.UpsertSyncedTranslations(ctx, part.ID, langCode, batch); err != nil {
			return failAndSave(err)
		}
	}

	commit, err := s.git.HeadCommit(ctx, workDir)
	if err != nil {
		return failAndSave(err)
	}
	if err := s.parts.UpdateSyncState(ctx, part.ID, commit, "synced", "", "", 0); err != nil {
		return nil, err
	}
	updatedPart, err := s.parts.FindByID(ctx, part.ID)
	if err != nil {
		return nil, err
	}
	status, err := s.buildStatus(ctx, proj, updatedPart)
	if err != nil {
		return nil, err
	}
	return &SyncResult{
		Commit:          commit,
		Languages:       len(langFiles),
		Entries:         len(sourceInputs),
		ImportedStrings: importedStrings,
		Status:          status,
	}, nil
}

func resolveLanguageFilePath(fileMask, templatePath, namespace, referenceLang, langCode string) string {
	if langCode == referenceLang && strings.TrimSpace(templatePath) != "" {
		return ResolveMaskPath(templatePath, namespace, referenceLang)
	}
	return ResolveMaskPath(fileMask, namespace, langCode)
}

func mergeDirtyIntoExistingJSON(
	existingItems []translation.KeyValue,
	dirtyByKey map[string]model.Translation,
	sources []model.SourceEntry,
) (merged []translation.KeyValue, changedRows []model.Translation, fileChanged bool) {
	merged = make([]translation.KeyValue, 0, len(existingItems)+len(dirtyByKey))
	handledDirty := make(map[string]bool, len(dirtyByKey))

	for _, item := range existingItems {
		if row, isDirty := dirtyByKey[item.Key]; isDirty {
			handledDirty[item.Key] = true
			if row.TargetText == "" {
				fileChanged = true
				changedRows = append(changedRows, row)
				continue
			}
			if row.TargetText != item.Value {
				merged = append(merged, translation.KeyValue{Key: item.Key, Value: row.TargetText})
				fileChanged = true
				changedRows = append(changedRows, row)
				continue
			}
			merged = append(merged, item)
			continue
		}
		merged = append(merged, item)
	}

	for _, src := range sources {
		if handledDirty[src.EntryKey] {
			continue
		}
		row, isDirty := dirtyByKey[src.EntryKey]
		if !isDirty || row.TargetText == "" {
			continue
		}
		handledDirty[src.EntryKey] = true
		merged = append(merged, translation.KeyValue{Key: src.EntryKey, Value: row.TargetText})
		fileChanged = true
		changedRows = append(changedRows, row)
	}

	extraAddedKeys := make([]string, 0)
	for key, row := range dirtyByKey {
		if handledDirty[key] || row.TargetText == "" {
			continue
		}
		extraAddedKeys = append(extraAddedKeys, key)
	}
	sort.Strings(extraAddedKeys)
	for _, key := range extraAddedKeys {
		row := dirtyByKey[key]
		merged = append(merged, translation.KeyValue{Key: key, Value: row.TargetText})
		fileChanged = true
		changedRows = append(changedRows, row)
	}
	return merged, changedRows, fileChanged
}

// PushPart 将存在实际差异的待推送译文原位写入对应语言或模板文件（新增词条追加末尾并保留文件格式），无实质改动时仅清理冗余脏标记，有改动时生成提交并推送至原仓库或 Fork 分支创建 Pull Request。
func (s *PartSyncer) PushPart(ctx context.Context, partID uint64, actor *model.User) (*SyncResult, error) {
	unlock, err := s.lockPart(ctx, partID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	part, err := s.parts.FindByID(ctx, partID)
	if err != nil {
		return nil, err
	}
	proj, err := s.projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		return nil, err
	}

	failAndSave := func(syncErr error) (*SyncResult, error) {
		s.saveSyncFailure(ctx, part.ID, syncErr)
		return nil, syncErr
	}

	dirtyRows, err := s.trans.ListDirtyTranslations(ctx, part.ID)
	if err != nil {
		return nil, err
	}
	if len(dirtyRows) == 0 {
		status, stErr := s.buildStatus(ctx, proj, part)
		if stErr != nil {
			return nil, stErr
		}
		return &SyncResult{
			Commit:            part.LastSyncedCommit,
			PushedFiles:       0,
			PullRequestURL:    part.PullRequestURL,
			PullRequestNumber: part.PullRequestNumber,
			Status:            status,
		}, nil
	}

	repoURL, err := ValidateRepoURL(part.RepoURL, s.opts.AllowLocalRepo)
	if err != nil {
		return failAndSave(err)
	}
	branch, err := ValidateBranchName(part.Branch)
	if err != nil {
		return failAndSave(err)
	}
	token, _, err := s.resolveToken(ctx, proj, part)
	if err != nil {
		return failAndSave(err)
	}
	siteMeta, err := s.readSiteGitConfigMeta(ctx)
	if err != nil {
		return failAndSave(err)
	}
	behavior := resolvePushBehavior(siteMeta, part)
	if !s.opts.AllowLocalRepo && token == "" {
		return failAndSave(errors.New("推送远程 Git 仓库前请先配置部件、项目或站点级访问令牌"))
	}

	workDir, err := s.ensureRepoReady(ctx, part.ID, repoURL, branch, token)
	if err != nil {
		return failAndSave(err)
	}

	sources, err := s.trans.ListActiveSourceEntries(ctx, part.ID)
	if err != nil {
		return failAndSave(err)
	}

	dirtyByLang := make(map[string][]model.Translation)
	dirtyTargets := make([]store.DirtyTranslationTarget, 0, len(dirtyRows))
	for _, r := range dirtyRows {
		dirtyByLang[r.LanguageCode] = append(dirtyByLang[r.LanguageCode], r)
		dirtyTargets = append(dirtyTargets, store.DirtyTranslationTarget{
			ID:         r.ID,
			TargetText: r.TargetText,
		})
	}

	candidateLangs := make([]string, 0, len(dirtyByLang))
	for code := range dirtyByLang {
		candidateLangs = append(candidateLangs, code)
	}
	sort.Strings(candidateLangs)

	fileMask, templatePath, namespace := s.effectivePaths(proj, part)
	templateFormat := translation.DefaultFlatJSONFormat()
	tplRel := ResolveMaskPath(templatePath, namespace, proj.ReferenceLanguage)
	absTpl, tplPathErr := ResolveSafeWorkPath(workDir, tplRel)
	if tplPathErr != nil {
		return failAndSave(tplPathErr)
	}
	tplBytes, readTplErr := os.ReadFile(absTpl)
	if readTplErr != nil {
		if !errors.Is(readTplErr, os.ErrNotExist) {
			return failAndSave(fmt.Errorf("读取模板文件 %s 失败: %w", tplRel, readTplErr))
		}
	} else {
		templateFormat = translation.DetectFlatJSONFormat(tplBytes)
	}

	pushedFiles := 0
	actualTouchedLangs := make([]string, 0, len(candidateLangs))
	actualChangedRows := make([]model.Translation, 0)
	for _, langCode := range candidateLangs {
		relSlash := resolveLanguageFilePath(fileMask, templatePath, namespace, proj.ReferenceLanguage, langCode)
		absFile, pathErr := ResolveSafeWorkPath(workDir, relSlash)
		if pathErr != nil {
			return failAndSave(pathErr)
		}

		existingBytes, readErr := os.ReadFile(absFile)
		if readErr == nil {
			existingItems, parseErr := translation.ParseFlatJSON(existingBytes)
			if parseErr != nil {
				return failAndSave(fmt.Errorf("解析语言文件 %s 失败: %w", relSlash, parseErr))
			}
			dirtyByKey := make(map[string]model.Translation, len(dirtyByLang[langCode]))
			for _, r := range dirtyByLang[langCode] {
				dirtyByKey[r.EntryKey] = r
			}
			mergedItems, changedRows, fileChanged := mergeDirtyIntoExistingJSON(existingItems, dirtyByKey, sources)
			if !fileChanged {
				continue
			}
			fileFormat := translation.DetectFlatJSONFormat(existingBytes)
			if len(existingItems) == 0 {
				fileFormat.Indent = templateFormat.Indent
			}
			encoded, eErr := translation.EncodeFlatJSONWithFormat(mergedItems, fileFormat)
			if eErr != nil {
				return failAndSave(eErr)
			}
			if wErr := os.WriteFile(absFile, encoded, 0o644); wErr != nil {
				return failAndSave(fmt.Errorf("写入语言文件 %s 失败: %w", relSlash, wErr))
			}
			pushedFiles++
			actualTouchedLangs = append(actualTouchedLangs, langCode)
			actualChangedRows = append(actualChangedRows, changedRows...)
			continue
		}
		if !errors.Is(readErr, os.ErrNotExist) {
			return failAndSave(fmt.Errorf("读取语言文件 %s 失败: %w", relSlash, readErr))
		}

		hasNonEmptyDirty := false
		for _, r := range dirtyByLang[langCode] {
			if r.TargetText != "" {
				hasNonEmptyDirty = true
				break
			}
		}
		if !hasNonEmptyDirty {
			continue
		}

		dbTrans, lErr := s.trans.ListTranslations(ctx, part.ID, langCode)
		if lErr != nil {
			return failAndSave(lErr)
		}
		byKey := make(map[string]string, len(dbTrans))
		for _, t := range dbTrans {
			if t.TargetText != "" {
				byKey[t.EntryKey] = t.TargetText
			}
		}
		if len(byKey) == 0 {
			continue
		}

		items := make([]translation.KeyValue, 0, len(byKey))
		seenKey := make(map[string]bool, len(sources))
		for _, src := range sources {
			seenKey[src.EntryKey] = true
			if val, ok := byKey[src.EntryKey]; ok {
				items = append(items, translation.KeyValue{Key: src.EntryKey, Value: val})
			}
		}
		extraKeys := make([]string, 0)
		for k := range byKey {
			if !seenKey[k] {
				extraKeys = append(extraKeys, k)
			}
		}
		sort.Strings(extraKeys)
		for _, k := range extraKeys {
			items = append(items, translation.KeyValue{Key: k, Value: byKey[k]})
		}

		encoded, eErr := translation.EncodeFlatJSONWithFormat(items, templateFormat)
		if eErr != nil {
			return failAndSave(eErr)
		}
		if mkErr := os.MkdirAll(filepath.Dir(absFile), 0o750); mkErr != nil {
			return failAndSave(fmt.Errorf("创建目标语言目录失败: %w", mkErr))
		}
		if wErr := os.WriteFile(absFile, encoded, 0o644); wErr != nil {
			return failAndSave(fmt.Errorf("写入语言文件 %s 失败: %w", relSlash, wErr))
		}
		pushedFiles++
		actualTouchedLangs = append(actualTouchedLangs, langCode)
		for _, r := range dirtyByLang[langCode] {
			if r.TargetText != "" {
				actualChangedRows = append(actualChangedRows, r)
			}
		}
	}

	changed := false
	if pushedFiles > 0 {
		var hasErr error
		changed, hasErr = s.git.HasChanges(ctx, workDir)
		if hasErr != nil {
			return failAndSave(hasErr)
		}
	}
	if pushedFiles == 0 || !changed {
		commit, cErr := s.git.HeadCommit(ctx, workDir)
		if cErr != nil {
			return failAndSave(cErr)
		}
		if clrErr := s.trans.ClearDirty(ctx, part.ID, dirtyTargets); clrErr != nil {
			return nil, clrErr
		}
		if upErr := s.parts.UpdateSyncState(ctx, part.ID, commit, "synced", "", part.PullRequestURL, part.PullRequestNumber); upErr != nil {
			return nil, upErr
		}
		updatedPart, fErr := s.parts.FindByID(ctx, part.ID)
		if fErr != nil {
			return nil, fErr
		}
		status, stErr := s.buildStatus(ctx, proj, updatedPart)
		if stErr != nil {
			return nil, stErr
		}
		return &SyncResult{
			Commit:            commit,
			Languages:         0,
			PushedFiles:       0,
			PullRequestURL:    part.PullRequestURL,
			PullRequestNumber: part.PullRequestNumber,
			Status:            status,
		}, nil
	}

	coAuthorSet := make(map[string]bool)
	var coAuthors []string
	for _, r := range actualChangedRows {
		cleanName := sanitizeTrailerField(r.UpdatedBy)
		cleanEmail := sanitizeTrailerField(r.UpdatedByEmail)
		if cleanName != "" && cleanEmail != "" {
			line := fmt.Sprintf("Co-authored-by: %s <%s>", cleanName, cleanEmail)
			if !coAuthorSet[line] {
				coAuthorSet[line] = true
				coAuthors = append(coAuthors, line)
			}
		}
	}
	sort.Strings(coAuthors)

	title := fmt.Sprintf("chore(l10n): update %s translations (%s)", part.Slug, strings.Join(actualTouchedLangs, ", "))
	var msgBuilder strings.Builder
	msgBuilder.WriteString(title)
	if actor != nil && actor.Username != "" {
		msgBuilder.WriteString(fmt.Sprintf("\n\nTriggered by %s via TransCraft.", sanitizeTrailerField(actor.Username)))
	}
	for _, line := range coAuthors {
		msgBuilder.WriteByte('\n')
		msgBuilder.WriteString(line)
	}
	if _, cErr := s.git.CommitAll(ctx, workDir, siteMeta.authorName, siteMeta.authorEmail, msgBuilder.String()); cErr != nil {
		return failAndSave(cErr)
	}

	prURL := part.PullRequestURL
	prNumber := part.PullRequestNumber
	if behavior.effectivePushMode == PushModeDirect {
		if pushErr := s.git.Push(ctx, workDir, repoURL, branch, branch, "", token); pushErr != nil {
			return failAndSave(pushErr)
		}
		prURL = ""
		prNumber = 0
	} else {
		validTargetBranch, bErr := ValidateBranchName(behavior.effectivePRBranch)
		if bErr != nil {
			return failAndSave(bErr)
		}
		if !behavior.effectivePRUseFork {
			if validTargetBranch == branch {
				return failAndSave(errors.New("同仓库 PR 模式下，目标 PR 分支不能与基础分支相同"))
			}
			expectedTip, tipErr := s.git.FetchRemoteTip(ctx, workDir, repoURL, validTargetBranch, token)
			if tipErr != nil {
				return failAndSave(tipErr)
			}
			if pushErr := s.git.Push(ctx, workDir, repoURL, branch, validTargetBranch, expectedTip, token); pushErr != nil {
				return failAndSave(pushErr)
			}
			if s.prHost != nil {
				if owner, repo, ok := ParseGitHubRepo(repoURL); ok {
					pr, prErr := s.prHost.EnsurePullRequest(ctx, token, PullRequestSpec{
						Owner: owner,
						Repo:  repo,
						Head:  validTargetBranch,
						Base:  branch,
						Title: fmt.Sprintf("Update %s (%s) translations via TransCraft", proj.Name, part.Name),
						Body:  fmt.Sprintf("Automated translation synchronization for `%s/%s` (%s).", proj.Slug, part.Slug, strings.Join(actualTouchedLangs, ", ")),
					})
					if prErr != nil {
						return failAndSave(prErr)
					}
					prURL = pr.URL
					prNumber = pr.Number
				}
			}
		} else {
			forkOwner := strings.TrimSpace(behavior.effectiveForkOwner)
			var (
				forkURL string
				fErr    error
			)
			if owner, repo, ok := ParseGitHubRepo(repoURL); ok && s.prHost != nil {
				forkInfo, fkErr := s.prHost.EnsureFork(ctx, token, owner, repo, forkOwner)
				if fkErr != nil {
					return failAndSave(fkErr)
				}
				forkOwner = strings.TrimSpace(forkInfo.Owner)
				if s.forkURLResolverCustomized {
					forkURL, fErr = s.opts.ForkURLResolver(repoURL, forkOwner)
				} else if strings.TrimSpace(forkInfo.CloneURL) != "" {
					forkURL = strings.TrimSpace(forkInfo.CloneURL)
				} else {
					forkURL, fErr = s.opts.ForkURLResolver(repoURL, forkOwner)
				}
			} else {
				if forkOwner == "" {
					return failAndSave(errors.New("请配置 Fork 所有者或启用 GitHub 自动 Fork"))
				}
				forkURL, fErr = s.opts.ForkURLResolver(repoURL, forkOwner)
			}
			if fErr != nil {
				return failAndSave(fErr)
			}
			// 若此前 Fork PR 分支已存在提交，先取远端尖端并以 force-with-lease 更新，避免二次推送失败
			expectedTip, tipErr := s.git.FetchRemoteTip(ctx, workDir, forkURL, validTargetBranch, token)
			if tipErr != nil {
				return failAndSave(tipErr)
			}
			if pushErr := s.git.Push(ctx, workDir, forkURL, branch, validTargetBranch, expectedTip, token); pushErr != nil {
				return failAndSave(pushErr)
			}
			if s.prHost != nil {
				if owner, repo, ok := ParseGitHubRepo(repoURL); ok {
					pr, prErr := s.prHost.EnsurePullRequest(ctx, token, PullRequestSpec{
						Owner: owner,
						Repo:  repo,
						Head:  fmt.Sprintf("%s:%s", forkOwner, validTargetBranch),
						Base:  branch,
						Title: fmt.Sprintf("Update %s (%s) translations via TransCraft", proj.Name, part.Name),
						Body:  fmt.Sprintf("Automated translation synchronization for `%s/%s` (%s).", proj.Slug, part.Slug, strings.Join(actualTouchedLangs, ", ")),
					})
					if prErr != nil {
						return failAndSave(prErr)
					}
					prURL = pr.URL
					prNumber = pr.Number
				}
			}
		}
	}

	commit, err := s.git.HeadCommit(ctx, workDir)
	if err != nil {
		return failAndSave(err)
	}
	if err := s.trans.ClearDirty(ctx, part.ID, dirtyTargets); err != nil {
		return nil, err
	}
	if err := s.projects.TouchContribution(ctx, proj.ID); err != nil {
		return nil, err
	}
	if err := s.parts.UpdateSyncState(ctx, part.ID, commit, "synced", "", prURL, prNumber); err != nil {
		return nil, err
	}
	updatedPart, err := s.parts.FindByID(ctx, part.ID)
	if err != nil {
		return nil, err
	}
	status, err := s.buildStatus(ctx, proj, updatedPart)
	if err != nil {
		return nil, err
	}
	return &SyncResult{
		Commit:            commit,
		Languages:         len(actualTouchedLangs),
		PushedFiles:       pushedFiles,
		PullRequestURL:    prURL,
		PullRequestNumber: prNumber,
		Status:            status,
	}, nil
}
