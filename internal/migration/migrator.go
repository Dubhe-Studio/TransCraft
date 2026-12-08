package migration

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"transcraft/internal/auth"
	"transcraft/internal/language"
	"transcraft/internal/model"
	"transcraft/internal/slug"
	"transcraft/internal/store"
)

// ComponentPreview 为探针返回给前端展示的单部件预览结构。
type ComponentPreview struct {
	Slug            string `json:"slug"`
	Name            string `json:"name"`
	RepoURL         string `json:"repoUrl"`
	Branch          string `json:"branch"`
	FileMask        string `json:"fileMask"`
	TemplatePath    string `json:"templatePath"`
	LanguageCount   int    `json:"languageCount"`
	StringCount     int    `json:"stringCount"`
	TranslationsURL string `json:"-"`
}

// ProjectPreview 为探针返回给前端展示的项目及其下属部件列表。
type ProjectPreview struct {
	Slug              string             `json:"slug"`
	Name              string             `json:"name"`
	WebURL            string             `json:"webUrl"`
	ReferenceLanguage string             `json:"referenceLanguage"`
	ExistsLocally     bool               `json:"existsLocally"`
	Components        []ComponentPreview `json:"components"`
}

// ProbeResult 聚合 Weblate 实例连接测试与项目树预览结果。
type ProbeResult struct {
	Version   string           `json:"version"`
	SiteTitle string           `json:"siteTitle"`
	UserCount int              `json:"userCount"`
	Projects  []ProjectPreview `json:"projects"`
}

// StartInput 描述管理员发起 Weblate 迁移时选择的部件范围、内容选项和冲突策略。
type StartInput struct {
	BaseURL                   string   `json:"baseUrl"`
	APIToken                  string   `json:"apiToken"`
	Components                []string `json:"components"`
	IncludeApproved           bool     `json:"includeApproved"`
	IncludeSuggestions        bool     `json:"includeSuggestions"`
	IncludeUsers              bool     `json:"includeUsers"`
	PreferWeblateTranslations bool     `json:"preferWeblateTranslations"`
	ConflictPolicy            string   `json:"conflictPolicy"`
}

// ItemResult 记录单个部件在本次迁移中的执行状态与导入条数。
type ItemResult struct {
	Target              string `json:"target"`
	ProjectSlug         string `json:"projectSlug"`
	ComponentSlug       string `json:"componentSlug"`
	Name                string `json:"name"`
	Status              string `json:"status"`
	ImportedStrings     int    `json:"importedStrings"`
	ImportedSuggestions int    `json:"importedSuggestions"`
	Message             string `json:"message"`
}

// TaskView 对应前端展示与轮询的迁移任务进度结构。
type TaskView struct {
	ID                  string       `json:"id"`
	SourceURL           string       `json:"sourceUrl"`
	Status              string       `json:"status"`
	TotalItems          int          `json:"totalItems"`
	CompletedItems      int          `json:"completedItems"`
	ImportedProjects    int          `json:"importedProjects"`
	ImportedParts       int          `json:"importedParts"`
	ImportedStrings     int          `json:"importedStrings"`
	ImportedSuggestions int          `json:"importedSuggestions"`
	ImportedUsers       int          `json:"importedUsers"`
	StartedAt           string       `json:"startedAt"`
	FinishedAt          string       `json:"finishedAt"`
	Items               []ItemResult `json:"items"`
}

type taskOptions struct {
	IncludeApproved           bool   `json:"includeApproved"`
	IncludeSuggestions        bool   `json:"includeSuggestions"`
	IncludeUsers              bool   `json:"includeUsers"`
	PreferWeblateTranslations bool   `json:"preferWeblateTranslations"`
	ConflictPolicy            string `json:"conflictPolicy"`
}

// Migrator 负责协调 Weblate 实例探测、异步迁移任务执行、持久化进度与失败项重试。
type Migrator struct {
	client   WeblateClient
	users    store.UserStore
	projects store.ProjectStore
	parts    store.PartStore
	trans    store.TranslationStore
	tasks    store.MigrationTaskStore

	mu          sync.Mutex
	activeTasks map[string]bool
	wg          sync.WaitGroup
}

// NewMigrator 构造 Weblate 数据迁移协调器。
func NewMigrator(
	client WeblateClient,
	users store.UserStore,
	projects store.ProjectStore,
	parts store.PartStore,
	trans store.TranslationStore,
	tasks store.MigrationTaskStore,
) *Migrator {
	return &Migrator{
		client:      client,
		users:       users,
		projects:    projects,
		parts:       parts,
		trans:       trans,
		tasks:       tasks,
		activeTasks: make(map[string]bool),
	}
}

// Wait 等待所有后台正在运行的迁移任务完成（主要供集成测试确认任务收尾使用）。
func (m *Migrator) Wait() {
	m.wg.Wait()
}

func normalizeLanguageCode(raw string) string {
	cleaned := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "-", "_"))
	switch cleaned {
	case "zh_hans", "zh_hans_cn", "zh_cn":
		return "zh_cn"
	case "zh_hant", "zh_hant_tw", "zh_tw":
		return "zh_tw"
	case "zh_hk", "zh_hant_hk":
		return "zh_hk"
	case "en", "en_us":
		return "en_us"
	case "en_gb":
		return "en_gb"
	case "ja", "ja_jp":
		return "ja_jp"
	case "ko", "ko_kr":
		return "ko_kr"
	case "ru", "ru_ru":
		return "ru_ru"
	case "de", "de_de":
		return "de_de"
	case "fr", "fr_fr":
		return "fr_fr"
	case "es", "es_es":
		return "es_es"
	case "pt_br":
		return "pt_br"
	case "pt", "pt_pt":
		return "pt_pt"
	case "it", "it_it":
		return "it_it"
	case "nl", "nl_nl":
		return "nl_nl"
	case "pl", "pl_pl":
		return "pl_pl"
	case "tr", "tr_tr":
		return "tr_tr"
	case "uk", "uk_ua":
		return "uk_ua"
	case "vi", "vi_vn":
		return "vi_vn"
	case "th", "th_th":
		return "th_th"
	case "id", "id_id":
		return "id_id"
	case "ms", "ms_my":
		return "ms_my"
	case "ar", "ar_sa":
		return "ar_sa"
	case "he", "he_il":
		return "he_il"
	case "sv", "sv_se":
		return "sv_se"
	case "fi", "fi_fi":
		return "fi_fi"
	case "da", "da_dk":
		return "da_dk"
	case "nb", "nb_no":
		return "nb_no"
	case "cs", "cs_cz":
		return "cs_cz"
	case "hu", "hu_hu":
		return "hu_hu"
	case "el", "el_gr":
		return "el_gr"
	case "bg", "bg_bg":
		return "bg_bg"
	case "ro", "ro_ro":
		return "ro_ro"
	}
	return cleaned
}

func resolveLocalLanguageCode(tr WeblateTranslation) string {
	// 优先匹配仓库文件名语言码（如 en_us、zh_cn、es_mx），若无或不在内置表中则回退 Weblate 语言编码
	if code := normalizeLanguageCode(tr.RepoLanguageCode); language.IsValid(code) {
		return code
	}
	if code := normalizeLanguageCode(tr.LanguageCode); language.IsValid(code) {
		return code
	}
	return ""
}

func normalizeSlug(raw, fallbackPrefix string) string {
	s := strings.ToLower(strings.NewReplacer("_", "-", "/", "-").Replace(strings.TrimSpace(raw)))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), ".-")
	if len(out) > slug.MaxLength {
		out = out[:slug.MaxLength]
	}
	if slug.IsValid(out) {
		return out
	}
	return fallbackPrefix
}

func isWeblateGlossaryComponent(c WeblateComponent) bool {
	if c.IsGlossary {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(c.FileFormat), "tbx") {
		return true
	}
	lowerMask := strings.ToLower(strings.TrimSpace(c.FileMask))
	if strings.HasSuffix(lowerMask, ".tbx") {
		return true
	}
	lowerSlug := strings.ToLower(strings.Trim(strings.TrimSpace(c.Slug), "/"))
	isGlossarySlug := lowerSlug == "glossary" || strings.HasSuffix(lowerSlug, "/glossary")
	lowerRepo := strings.ToLower(strings.TrimSpace(c.Repo))
	return isGlossarySlug && strings.HasPrefix(lowerRepo, "local:")
}

// Probe 连接目标 Weblate 实例拉取项目及部件预览，并标注哪些项目已在本地存在。
func (m *Migrator) Probe(ctx context.Context, baseURL, apiToken string) (*ProbeResult, error) {
	if strings.TrimSpace(apiToken) == "" {
		return nil, &auth.InputError{Status: 400, Message: "请输入 Weblate 管理员 API 令牌"}
	}
	meta, err := m.client.FetchSiteMeta(ctx, baseURL, apiToken)
	if err != nil {
		return nil, &auth.InputError{Status: 400, Message: err.Error()}
	}
	rawProjects, err := m.client.ListProjects(ctx, baseURL, apiToken)
	if err != nil {
		return nil, &auth.InputError{Status: 400, Message: err.Error()}
	}
	rawComponents, err := m.client.ListComponents(ctx, baseURL, apiToken)
	if err != nil {
		return nil, &auth.InputError{Status: 400, Message: err.Error()}
	}

	compsByProj := make(map[string][]WeblateComponent)
	for _, c := range rawComponents {
		compsByProj[c.ProjectSlug] = append(compsByProj[c.ProjectSlug], c)
	}

	previews := make([]ProjectPreview, 0, len(rawProjects))
	for _, p := range rawProjects {
		localSlug := normalizeSlug(p.Slug, "project")
		_, findErr := m.projects.FindBySlug(ctx, localSlug)
		existsLocally := findErr == nil

		rawComps := compsByProj[p.Slug]
		compPreviews := make([]ComponentPreview, 0, len(rawComps))
		refLang := "en_us"
		if code := normalizeLanguageCode(extractSlugField(p.SourceLanguageRaw)); language.IsValid(code) {
			refLang = code
		}
		for _, c := range rawComps {
			// Weblate 术语表属于 TBX 词库而非模组翻译部件，其单元缺少键名会导致空导入并产生与项目同名的多余部件
			if isWeblateGlossaryComponent(c) {
				continue
			}
			if refLang == "en_us" {
				if cRef := normalizeLanguageCode(c.SourceLanguageCode); language.IsValid(cRef) {
					refLang = cRef
				}
			}
			langs, lErr := m.client.ListTranslations(ctx, baseURL, apiToken, p.Slug, c.Slug, c.TranslationsURL)
			if lErr != nil {
				log.Printf("[migration] 获取部件 %s/%s 语言统计失败: %v", p.Slug, c.Slug, lErr)
			}
			strCount := 0
			for _, l := range langs {
				if l.Total > strCount {
					strCount = l.Total
				}
			}
			branch := strings.TrimSpace(c.Branch)
			if branch == "" {
				branch = "main"
			}
			compPreviews = append(compPreviews, ComponentPreview{
				Slug:            c.Slug,
				Name:            c.Name,
				RepoURL:         c.Repo,
				Branch:          branch,
				FileMask:        c.FileMask,
				TemplatePath:    c.Template,
				LanguageCount:   len(langs),
				StringCount:     strCount,
				TranslationsURL: c.TranslationsURL,
			})
		}
		previews = append(previews, ProjectPreview{
			Slug:              p.Slug,
			Name:              p.Name,
			WebURL:            p.Web,
			ReferenceLanguage: refLang,
			ExistsLocally:     existsLocally,
			Components:        compPreviews,
		})
	}
	return &ProbeResult{
		Version:   meta.Version,
		SiteTitle: meta.SiteTitle,
		UserCount: meta.UserCount,
		Projects:  previews,
	}, nil
}

func toTaskView(record *model.MigrationTask) (*TaskView, error) {
	items := make([]ItemResult, 0)
	if record.ItemsJSON != "" {
		if err := json.Unmarshal([]byte(record.ItemsJSON), &items); err != nil {
			return nil, fmt.Errorf("解析迁移明细失败: %w", err)
		}
	}
	finished := ""
	if record.FinishedAt != nil && !record.FinishedAt.IsZero() {
		finished = record.FinishedAt.UTC().Format(time.RFC3339)
	}
	return &TaskView{
		ID:                  record.ID,
		SourceURL:           record.SourceURL,
		Status:              record.Status,
		TotalItems:          record.TotalItems,
		CompletedItems:      record.CompletedItems,
		ImportedProjects:    record.ImportedProjects,
		ImportedParts:       record.ImportedParts,
		ImportedStrings:     record.ImportedStrings,
		ImportedSuggestions: record.ImportedSuggestions,
		ImportedUsers:       record.ImportedUsers,
		StartedAt:           record.StartedAt.UTC().Format(time.RFC3339),
		FinishedAt:          finished,
		Items:               items,
	}, nil
}

// Start 创建新的异步 Weblate 迁移任务并立即返回初始任务快照；API 令牌仅保留在内存执行期间。
func (m *Migrator) Start(ctx context.Context, actor *model.User, input StartInput) (*TaskView, error) {
	cleanURL, err := ValidateBaseURL(input.BaseURL)
	if err != nil {
		return nil, &auth.InputError{Status: 400, Message: err.Error()}
	}
	token := strings.TrimSpace(input.APIToken)
	if token == "" {
		return nil, &auth.InputError{Status: 400, Message: "请输入 Weblate 管理员 API 令牌"}
	}
	if len(input.Components) == 0 {
		return nil, &auth.InputError{Status: 400, Message: "请至少选择一个要迁移的部件"}
	}

	probe, err := m.Probe(ctx, cleanURL, token)
	if err != nil {
		return nil, err
	}
	compLookup := make(map[string]ComponentPreview)
	projLookup := make(map[string]ProjectPreview)
	for _, p := range probe.Projects {
		projLookup[p.Slug] = p
		for _, c := range p.Components {
			compLookup[p.Slug+"/"+c.Slug] = c
		}
	}

	items := make([]ItemResult, 0, len(input.Components))
	seen := make(map[string]bool, len(input.Components))
	for _, target := range input.Components {
		if seen[target] {
			continue
		}
		seen[target] = true
		comp, ok := compLookup[target]
		if !ok {
			continue
		}
		parts := strings.SplitN(target, "/", 2)
		items = append(items, ItemResult{
			Target:        target,
			ProjectSlug:   parts[0],
			ComponentSlug: parts[1],
			Name:          projLookup[parts[0]].Name + " / " + comp.Name,
			Status:        "pending",
			Message:       "等待迁移",
		})
	}
	if len(items) == 0 {
		return nil, &auth.InputError{Status: 400, Message: "选中的部件在 Weblate 实例中不存在"}
	}

	policy := "skip"
	if input.ConflictPolicy == "overwrite" {
		policy = "overwrite"
	}
	optsBytes, err := json.Marshal(taskOptions{
		IncludeApproved:           input.IncludeApproved,
		IncludeSuggestions:        input.IncludeSuggestions,
		IncludeUsers:              input.IncludeUsers,
		PreferWeblateTranslations: input.PreferWeblateTranslations,
		ConflictPolicy:            policy,
	})
	if err != nil {
		return nil, err
	}
	itemsBytes, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	taskID := "wl-" + hex.EncodeToString(buf)
	record := &model.MigrationTask{
		ID:          taskID,
		SourceURL:   cleanURL,
		Status:      "running",
		TotalItems:  len(items),
		ItemsJSON:   string(itemsBytes),
		OptionsJSON: string(optsBytes),
		StartedAt:   time.Now().UTC(),
	}
	if err := m.tasks.Create(ctx, record); err != nil {
		return nil, err
	}

	m.launchAsync(taskID, cleanURL, token, actor, projLookup, compLookup)
	return toTaskView(record)
}

// Latest 返回最近一次执行的迁移任务，不存在时返回 nil, nil。
func (m *Migrator) Latest(ctx context.Context) (*TaskView, error) {
	record, err := m.tasks.Latest(ctx)
	if err != nil || record == nil {
		return nil, err
	}
	return toTaskView(record)
}

// GetByID 按编号读取指定迁移任务的实时进展。
func (m *Migrator) GetByID(ctx context.Context, id string) (*TaskView, error) {
	record, err := m.tasks.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return toTaskView(record)
}

// Retry 仅对已完成任务中的 failed 项重新排队并异步执行迁移。
func (m *Migrator) Retry(ctx context.Context, actor *model.User, id, apiToken string) (*TaskView, error) {
	token := strings.TrimSpace(apiToken)
	if token == "" {
		return nil, &auth.InputError{Status: 400, Message: "重试迁移需要重新提供 API 令牌"}
	}
	record, err := m.tasks.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.activeTasks[id] || record.Status == "running" {
		m.mu.Unlock()
		return nil, &auth.InputError{Status: 409, Message: "迁移任务仍在运行中"}
	}
	// 立即占位防止探测期间并发发起同一任务的重复重试
	m.activeTasks[id] = true
	m.mu.Unlock()

	handedOff := false
	defer func() {
		if !handedOff {
			m.mu.Lock()
			delete(m.activeTasks, id)
			m.mu.Unlock()
		}
	}()

	var items []ItemResult
	if err := json.Unmarshal([]byte(record.ItemsJSON), &items); err != nil {
		return nil, err
	}
	hasFailed := false
	for i := range items {
		if items[i].Status == "failed" {
			items[i].Status = "pending"
			items[i].Message = "等待重试"
			hasFailed = true
		}
	}
	if !hasFailed {
		return toTaskView(record)
	}

	probe, err := m.Probe(ctx, record.SourceURL, token)
	if err != nil {
		return nil, err
	}
	compLookup := make(map[string]ComponentPreview)
	projLookup := make(map[string]ProjectPreview)
	for _, p := range probe.Projects {
		projLookup[p.Slug] = p
		for _, c := range p.Components {
			compLookup[p.Slug+"/"+c.Slug] = c
		}
	}

	itemsBytes, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	record.Status = "running"
	record.FinishedAt = nil
	record.ItemsJSON = string(itemsBytes)
	if err := m.tasks.Save(ctx, record); err != nil {
		return nil, err
	}

	handedOff = true
	m.launchAsync(record.ID, record.SourceURL, token, actor, projLookup, compLookup)
	return toTaskView(record)
}

func (m *Migrator) launchAsync(
	taskID, baseURL, token string,
	actor *model.User,
	projLookup map[string]ProjectPreview,
	compLookup map[string]ComponentPreview,
) {
	m.mu.Lock()
	m.activeTasks[taskID] = true
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			m.mu.Lock()
			delete(m.activeTasks, taskID)
			m.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		m.runTask(ctx, taskID, baseURL, token, actor, projLookup, compLookup)
	}()
}

func (m *Migrator) runTask(
	ctx context.Context,
	taskID, baseURL, token string,
	actor *model.User,
	projLookup map[string]ProjectPreview,
	compLookup map[string]ComponentPreview,
) {
	record, err := m.tasks.FindByID(ctx, taskID)
	if err != nil {
		log.Printf("[migration] 读取任务 %s 失败: %v", taskID, err)
		return
	}
	var items []ItemResult
	if err := json.Unmarshal([]byte(record.ItemsJSON), &items); err != nil {
		log.Printf("[migration] 解析任务 %s 明细失败: %v", taskID, err)
		return
	}
	var opts taskOptions
	if err := json.Unmarshal([]byte(record.OptionsJSON), &opts); err != nil {
		log.Printf("[migration] 解析任务 %s 选项失败: %v", taskID, err)
		return
	}

	persist := func() {
		raw, mErr := json.Marshal(items)
		if mErr != nil {
			log.Printf("[migration] 序列化任务 %s 明细失败: %v", taskID, mErr)
			return
		}
		record.ItemsJSON = string(raw)
		if sErr := m.tasks.Save(ctx, record); sErr != nil {
			log.Printf("[migration] 保存任务 %s 状态失败: %v", taskID, sErr)
		}
	}

	if opts.IncludeUsers {
		importedUsers, uErr := m.importUsers(ctx, baseURL, token)
		if uErr != nil {
			log.Printf("[migration] 任务 %s 导入用户资料异常: %v", taskID, uErr)
		} else {
			record.ImportedUsers += importedUsers
		}
	}

	var suggByUnitID map[int64][]WeblateSuggestion
	suggFetchFailed := false
	if opts.IncludeSuggestions {
		suggs, sErr := m.client.ListSuggestions(ctx, baseURL, token)
		if sErr != nil {
			log.Printf("[migration] 任务 %s 拉取 Weblate 建议列表失败，将仅读取单元内联建议: %v", taskID, sErr)
			suggByUnitID = map[int64][]WeblateSuggestion{}
			suggFetchFailed = true
		} else {
			suggByUnitID = suggs
		}
	}

	touchedProjects := make(map[string]bool)
	for idx := range items {
		if items[idx].Status != "pending" {
			continue
		}
		items[idx].Status = "running"
		items[idx].Message = "正在拉取与写入"
		persist()

		projMeta, hasProj := projLookup[items[idx].ProjectSlug]
		compMeta, hasComp := compLookup[items[idx].Target]
		if !hasProj || !hasComp {
			items[idx].Status = "failed"
			items[idx].Message = "源部件信息不存在"
			persist()
			continue
		}

		strCount, suggCount, skipped, createdProj, createdPart, impErr := m.migrateComponent(
			ctx, baseURL, token, actor, projMeta, compMeta, opts, suggByUnitID,
		)
		if impErr != nil {
			items[idx].Status = "failed"
			items[idx].Message = impErr.Error()
		} else if skipped {
			items[idx].Status = "skipped"
			items[idx].Message = "本地已存在同名部件，按策略跳过"
		} else {
			items[idx].Status = "done"
			items[idx].ImportedStrings += strCount
			items[idx].ImportedSuggestions += suggCount
			msg := fmt.Sprintf("导入 %d 条译文，%d 条建议", strCount, suggCount)
			if suggFetchFailed {
				msg += "（全局建议拉取失败，仅导入内联建议）"
			}
			items[idx].Message = msg
			if createdProj && !touchedProjects[projMeta.Slug] {
				touchedProjects[projMeta.Slug] = true
				record.ImportedProjects++
			}
			if createdPart {
				record.ImportedParts++
			}
			record.ImportedStrings += strCount
			record.ImportedSuggestions += suggCount
		}
		persist()
	}

	completed := 0
	doneCount := 0
	failedCount := 0
	for _, it := range items {
		if it.Status == "done" || it.Status == "skipped" {
			completed++
		}
		if it.Status == "done" {
			doneCount++
		}
		if it.Status == "failed" {
			failedCount++
		}
	}
	record.CompletedItems = completed
	now := time.Now().UTC()
	record.FinishedAt = &now
	switch {
	case failedCount == 0:
		record.Status = "completed"
	case doneCount > 0 || completed > 0:
		record.Status = "completed_with_errors"
	default:
		record.Status = "failed"
	}
	persist()
}

func isWeblateSystemEmail(email string) bool {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "noreply@weblate.org" {
		return true
	}
	return strings.HasSuffix(lower, "@weblate.org") &&
		(strings.HasPrefix(lower, "noreply-") || strings.HasPrefix(lower, "noreply+"))
}

func isSystemOrBotWeblateUser(u WeblateUser) bool {
	if u.IsBot {
		return true
	}
	if u.IsActive != nil && !*u.IsActive {
		return true
	}
	username := strings.TrimSpace(u.Username)
	if strings.EqualFold(username, "anonymous") {
		return true
	}
	// Weblate 人类用户名不支持冒号；带冒号的命名空间账号（如 weblate:commit、webhook:github、mt:openai）均为内置或插件机器人
	if strings.Contains(username, ":") {
		return true
	}
	return isWeblateSystemEmail(u.Email)
}

func (m *Migrator) importUsers(ctx context.Context, baseURL, apiToken string) (int, error) {
	remoteUsers, err := m.client.ListUsers(ctx, baseURL, apiToken)
	if err != nil {
		return 0, err
	}
	imported := 0
	for _, ru := range remoteUsers {
		if isSystemOrBotWeblateUser(ru) {
			continue
		}
		username := strings.TrimSpace(ru.Username)
		if username == "" || len(username) > 64 {
			continue
		}
		if _, fErr := m.users.FindByUsername(ctx, username); fErr == nil {
			continue
		} else if !errors.Is(fErr, store.ErrNotFound) {
			return imported, fErr
		}
		email := strings.ToLower(strings.TrimSpace(ru.Email))
		if email == "" || len(email) > 255 {
			email = fmt.Sprintf("%s@migrated.transcraft.local", username)
		}
		if _, eErr := m.users.FindByEmail(ctx, email); eErr == nil {
			continue
		} else if !errors.Is(eErr, store.ErrNotFound) {
			return imported, eErr
		}
		display := strings.TrimSpace(ru.FullName)
		if display == "" {
			display = username
		}
		display = truncateUTF8(display, 128)
		// 迁入用户不携带旧口令哈希，强制通过后续重设或第三方登录激活
		if err := m.users.Create(ctx, &model.User{
			Username:           username,
			Email:              email,
			PasswordHash:       "",
			DisplayName:        display,
			Role:               "user",
			PrimaryLanguage:    "zh_cn",
			SecondaryLanguages: model.StringSlice{},
		}); err != nil {
			if errors.Is(err, store.ErrConflict) {
				continue
			}
			return imported, err
		}
		imported++
	}
	return imported, nil
}

func truncateUTF8(raw string, maxBytes int) string {
	if len(raw) <= maxBytes {
		return raw
	}
	for maxBytes > 0 && (raw[maxBytes]&0xC0) == 0x80 {
		maxBytes--
	}
	return raw[:maxBytes]
}

func (m *Migrator) migrateComponent(
	ctx context.Context,
	baseURL, apiToken string,
	actor *model.User,
	projMeta ProjectPreview,
	compMeta ComponentPreview,
	opts taskOptions,
	suggByUnitID map[int64][]WeblateSuggestion,
) (importedStrings, importedSuggestions int, skipped, createdProject, createdPart bool, err error) {
	projSlug := normalizeSlug(projMeta.Slug, "project")
	partSlug := normalizeSlug(compMeta.Slug, "part")
	refLang := projMeta.ReferenceLanguage
	if !language.IsValid(refLang) {
		refLang = "en_us"
	}

	// 先检查本地部件冲突；仅在跳过且非半成品时提前返回
	existingProj, findErr := m.projects.FindBySlug(ctx, projSlug)
	if findErr != nil && !errors.Is(findErr, store.ErrNotFound) {
		return 0, 0, false, false, false, findErr
	}
	var existingPart *model.Part
	if existingProj != nil {
		existingPart, err = m.parts.FindBySlugs(ctx, existingProj.Slug, partSlug)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return 0, 0, false, false, false, err
		}
		if existingPart != nil && opts.ConflictPolicy == "skip" {
			return 0, 0, true, false, false, nil
		}
	}

	// 在创建本地项目/部件之前完成全部远程数据拉取，避免网络失败时在本地留下空部件导致重试被 skip 跳过
	translations, err := m.client.ListTranslations(ctx, baseURL, apiToken, projMeta.Slug, compMeta.Slug, compMeta.TranslationsURL)
	if err != nil {
		return 0, 0, false, false, false, err
	}
	unitsByLang := make(map[string][]WeblateUnit, len(translations))
	validLangOrder := make([]string, 0, len(translations))
	seenLang := make(map[string]bool)
	for _, tr := range translations {
		langCode := resolveLocalLanguageCode(tr)
		if langCode == "" {
			continue
		}
		units, uErr := m.client.ListUnits(ctx, baseURL, apiToken, projMeta.Slug, compMeta.Slug, tr.LanguageCode, tr.UnitsListURL)
		if uErr != nil {
			return 0, 0, false, false, false, uErr
		}
		if !seenLang[langCode] {
			seenLang[langCode] = true
			validLangOrder = append(validLangOrder, langCode)
		}
		unitsByLang[langCode] = append(unitsByLang[langCode], units...)
	}

	proj := existingProj
	if proj == nil {
		creatorName := "system"
		var creatorID uint64 = 1
		if actor != nil {
			creatorName = actor.Username
			creatorID = actor.ID
		}
		proj = &model.Project{
			Slug:              projSlug,
			Name:              projMeta.Name,
			Namespace:         partSlug,
			Description:       "Imported from Weblate",
			FileMask:          compMeta.FileMask,
			TemplatePath:      compMeta.TemplatePath,
			ReferenceLanguage: refLang,
			CreatedBy:         creatorName,
		}
		if cErr := m.projects.Create(ctx, proj, creatorID); cErr != nil {
			return 0, 0, false, false, false, cErr
		}
		createdProject = true
	}

	part := existingPart
	if part == nil {
		branch := strings.TrimSpace(compMeta.Branch)
		if branch == "" {
			branch = "main"
		}
		part = &model.Part{
			ProjectID:    proj.ID,
			Slug:         partSlug,
			Name:         compMeta.Name,
			Namespace:    partSlug,
			RepoURL:      compMeta.RepoURL,
			Branch:       branch,
			FileMask:     compMeta.FileMask,
			TemplatePath: compMeta.TemplatePath,
		}
		if cpErr := m.parts.Create(ctx, part, proj.ReferenceLanguage); cpErr != nil {
			return 0, 0, false, createdProject, false, cpErr
		}
		createdPart = true
	} else {
		part.Name = compMeta.Name
		part.RepoURL = compMeta.RepoURL
		if compMeta.Branch != "" {
			part.Branch = compMeta.Branch
		}
		part.FileMask = compMeta.FileMask
		part.TemplatePath = compMeta.TemplatePath
		if uErr := m.parts.Update(ctx, part); uErr != nil {
			return 0, 0, false, createdProject, false, uErr
		}
	}

	effectiveRefLang := proj.ReferenceLanguage
	if effectiveRefLang == "" {
		effectiveRefLang = refLang
	}

	// 从参考语言（缺省回退首个有效语言）初始化源词条并复用已拉取单元数据
	sourceLang := ""
	if len(unitsByLang[effectiveRefLang]) > 0 {
		sourceLang = effectiveRefLang
	} else if len(unitsByLang[refLang]) > 0 {
		sourceLang = refLang
	} else if len(validLangOrder) > 0 {
		sourceLang = validLangOrder[0]
	}
	if sourceLang != "" {
		srcInputs := make([]store.SourceEntryInput, 0, len(unitsByLang[sourceLang]))
		for _, u := range unitsByLang[sourceLang] {
			if len(u.Key) > 191 {
				continue
			}
			srcText := u.Source
			if srcText == "" {
				srcText = u.Target
			}
			srcInputs = append(srcInputs, store.SourceEntryInput{Key: u.Key, Text: srcText})
		}
		if len(srcInputs) > 0 {
			if sErr := m.trans.SyncSourceEntries(ctx, part.ID, srcInputs); sErr != nil {
				return 0, 0, false, createdProject, createdPart, sErr
			}
		}
	}

	for _, langCode := range validLangOrder {
		if err := m.parts.AddLanguage(ctx, part.ID, langCode); err != nil {
			return 0, 0, false, createdProject, createdPart, err
		}
		isDirty := opts.PreferWeblateTranslations && langCode != effectiveRefLang
		for _, u := range unitsByLang[langCode] {
			if len(u.Key) > 191 {
				continue
			}
			if u.Target != "" {
				approved := opts.IncludeApproved && u.Approved
				row := &model.Translation{
					PartID:       part.ID,
					LanguageCode: langCode,
					EntryKey:     u.Key,
					TargetText:   u.Target,
					Approved:     approved,
					Dirty:        isDirty,
					UpdatedBy:    "weblate-migration",
				}
				if opts.ConflictPolicy == "overwrite" || isDirty {
					if err := m.trans.UpsertTranslation(ctx, row); err != nil {
						return 0, 0, false, createdProject, createdPart, err
					}
				} else {
					if err := m.trans.UpsertSyncedTranslation(ctx, row); err != nil {
						return 0, 0, false, createdProject, createdPart, err
					}
				}
				importedStrings++
			}
			var allSuggs []WeblateSuggestion
			if len(u.Suggestions) > 0 || (u.ID > 0 && len(suggByUnitID[u.ID]) > 0) {
				allSuggs = make([]WeblateSuggestion, 0, len(u.Suggestions)+len(suggByUnitID[u.ID]))
				allSuggs = append(allSuggs, u.Suggestions...)
				if u.ID > 0 {
					allSuggs = append(allSuggs, suggByUnitID[u.ID]...)
				}
			}
			if opts.IncludeSuggestions && len(allSuggs) > 0 {
				existingSuggs, lErr := m.trans.ListSuggestions(ctx, part.ID, langCode, u.Key)
				if lErr != nil {
					return 0, 0, false, createdProject, createdPart, lErr
				}
				existingSet := make(map[string]bool, len(existingSuggs))
				for _, es := range existingSuggs {
					existingSet[es.Username+"\x00"+es.Text] = true
				}
				for _, sg := range allSuggs {
					authorName := sg.Author
					if authorName == "" {
						authorName = "weblate"
					}
					authorName = truncateUTF8(authorName, 64)
					if existingSet[authorName+"\x00"+sg.Value] {
						continue
					}
					existingSet[authorName+"\x00"+sg.Value] = true
					if err := m.trans.CreateSuggestion(ctx, &model.TranslationSuggestion{
						PartID:       part.ID,
						LanguageCode: langCode,
						EntryKey:     u.Key,
						UserID:       0,
						Username:     authorName,
						DisplayName:  truncateUTF8(authorName, 128),
						Text:         sg.Value,
					}); err != nil {
						return 0, 0, false, createdProject, createdPart, err
					}
					importedSuggestions++
				}
			}
		}
	}

	if importedStrings > 0 {
		if err := m.projects.TouchContribution(ctx, proj.ID); err != nil {
			log.Printf("[migration] 更新项目 %d 贡献时间失败: %v", proj.ID, err)
		}
	}
	return importedStrings, importedSuggestions, false, createdProject, createdPart, nil
}
