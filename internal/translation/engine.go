package translation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"transcraft/internal/access"
	"transcraft/internal/auth"
	"transcraft/internal/language"
	"transcraft/internal/model"
	"transcraft/internal/store"
)

// EntryView 对应翻译工作台单条词条展示结构，与前端 TranslationEntry 对齐。
type EntryView struct {
	Key             string `json:"key"`
	Source          string `json:"source"`
	Primary         string `json:"primary"`
	Target          string `json:"target"`
	Approved        bool   `json:"approved"`
	SuggestionCount int    `json:"suggestionCount"`
}

// SuggestionView 对应单个词条下展示的翻译建议结构。
type SuggestionView struct {
	ID          uint64 `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Text        string `json:"text"`
	CreatedAt   string `json:"createdAt"`
}

// ImportResult 描述平铺 JSON 导入完成后的条目数量统计。
type ImportResult struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
}

// ProgressStats 聚合项目、部件或单语言的翻译完成率、缺字数与检查统计。
type ProgressStats struct {
	TranslatedPercent   int `json:"translatedPercent"`
	IncompleteStrings   int `json:"incompleteStrings"`
	IncompleteWords     int `json:"incompleteWords"`
	IncompleteChars     int `json:"incompleteChars"`
	UntranslatedStrings int `json:"untranslatedStrings"`
	FailingChecks       int `json:"failingChecks"`
	Suggestions         int `json:"suggestions"`
	Comments            int `json:"comments"`
}

// LanguageProgressView 对应部件或项目下某语言的进度概览。
type LanguageProgressView struct {
	Code                string `json:"code"`
	Name                string `json:"name"`
	TranslatedPercent   int    `json:"translatedPercent"`
	UntranslatedStrings int    `json:"untranslatedStrings"`
	TotalStrings        int    `json:"totalStrings"`
}

// PartProgressView 对应项目详情页按部件展示的翻译进度行。
type PartProgressView struct {
	ID           uint64 `json:"id"`
	ProjectID    uint64 `json:"projectId"`
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	Namespace    string `json:"namespace"`
	RepoURL      string `json:"repoUrl"`
	Branch       string `json:"branch"`
	PushMode     string `json:"pushMode"`
	PRForkMode   string `json:"prForkMode"`
	ForkOwner    string `json:"forkOwner"`
	ForkBranch   string `json:"forkBranch"`
	FileMask     string `json:"fileMask"`
	TemplatePath string `json:"templatePath"`
	ProgressStats
}

// ProjectProgressView 对应仪表盘按关注项目展示的翻译进度行。
type ProjectProgressView struct {
	ID                 uint64 `json:"id"`
	Slug               string `json:"slug"`
	Name               string `json:"name"`
	Namespace          string `json:"namespace"`
	Description        string `json:"description"`
	CreatedBy          string `json:"createdBy"`
	LastContributionAt string `json:"lastContributionAt"`
	Followed           bool   `json:"followed"`
	ProgressStats
}

// Engine 封装翻译条目读写、审校建议、平铺 JSON 导入与多维度进度计算。
type Engine struct {
	projects store.ProjectStore
	parts    store.PartStore
	trans    store.TranslationStore
	access   access.Checker
}

// NewEngine 构造翻译工作台处理核心。
func NewEngine(projects store.ProjectStore, parts store.PartStore, trans store.TranslationStore, checker access.Checker) *Engine {
	return &Engine{
		projects: projects,
		parts:    parts,
		trans:    trans,
		access:   checker,
	}
}

func (e *Engine) ListEntries(ctx context.Context, partID uint64, langCode, primaryLang string) ([]EntryView, error) {
	if !language.IsValid(langCode) {
		return nil, &auth.InputError{Status: 400, Message: "不支持的工作语言代码"}
	}
	sources, err := e.trans.ListActiveSourceEntries(ctx, partID)
	if err != nil {
		return nil, err
	}
	targets, err := e.trans.ListTranslations(ctx, partID, langCode)
	if err != nil {
		return nil, err
	}
	targetMap := make(map[string]model.Translation, len(targets))
	for _, t := range targets {
		targetMap[t.EntryKey] = t
	}

	primaryMap := make(map[string]string)
	if primaryLang != "" && primaryLang != langCode {
		primaries, pErr := e.trans.ListTranslations(ctx, partID, primaryLang)
		if pErr != nil {
			return nil, pErr
		}
		for _, p := range primaries {
			primaryMap[p.EntryKey] = p.TargetText
		}
	}

	suggCounts, err := e.trans.CountSuggestionsByPartLang(ctx, partID, langCode)
	if err != nil {
		return nil, err
	}

	out := make([]EntryView, 0, len(sources))
	for _, src := range sources {
		t := targetMap[src.EntryKey]
		primaryText := primaryMap[src.EntryKey]
		if primaryLang == langCode {
			primaryText = t.TargetText
		}
		out = append(out, EntryView{
			Key:             src.EntryKey,
			Source:          src.SourceText,
			Primary:         primaryText,
			Target:          t.TargetText,
			Approved:        t.Approved,
			SuggestionCount: suggCounts[src.EntryKey],
		})
	}
	return out, nil
}

func (e *Engine) validateEntryKey(entryKey string) error {
	if strings.TrimSpace(entryKey) == "" || len(entryKey) > 191 {
		return &auth.InputError{Status: 400, Message: "词条键不能为空且长度不能超过 191 个字符"}
	}
	return nil
}

func (e *Engine) ensureLangAvailable(ctx context.Context, actor *model.User, part *model.Part, langCode string) error {
	if !language.IsValid(langCode) {
		return &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	existing, err := e.parts.ListLanguages(ctx, part.ID)
	if err != nil {
		return err
	}
	for _, code := range existing {
		if code == langCode {
			return nil
		}
	}
	canManage, err := e.access.CanManagePart(ctx, actor, part)
	if err != nil {
		return err
	}
	if !canManage {
		return &auth.InputError{Status: 403, Message: "目标语言尚未开启，请联系维护者先添加该语言"}
	}
	return e.parts.AddLanguage(ctx, part.ID, langCode)
}

func (e *Engine) SaveTranslation(ctx context.Context, actor *model.User, partID uint64, langCode, entryKey, text string) error {
	if err := e.validateEntryKey(entryKey); err != nil {
		return err
	}
	part, err := e.parts.FindByID(ctx, partID)
	if err != nil {
		return err
	}
	if err := e.ensureLangAvailable(ctx, actor, part, langCode); err != nil {
		return err
	}
	exists, err := e.trans.HasActiveSourceEntry(ctx, partID, entryKey)
	if err != nil {
		return err
	}
	if !exists {
		return &auth.InputError{Status: 404, Message: "条目不存在"}
	}
	// 保存译文时重置 Approved，交由校对或后续审批再次确认
	err = e.trans.UpsertTranslation(ctx, &model.Translation{
		PartID:         partID,
		LanguageCode:   langCode,
		EntryKey:       entryKey,
		TargetText:     text,
		Approved:       false,
		Dirty:          true,
		UpdatedBy:      actor.Username,
		UpdatedByEmail: actor.Email,
	})
	if err != nil {
		return err
	}
	return e.projects.TouchContribution(ctx, part.ProjectID)
}

func (e *Engine) ApproveEntry(ctx context.Context, actor *model.User, partID uint64, langCode, entryKey string) error {
	if !language.IsValid(langCode) {
		return &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	if err := e.validateEntryKey(entryKey); err != nil {
		return err
	}
	part, err := e.parts.FindByID(ctx, partID)
	if err != nil {
		return err
	}
	canApprove, err := e.access.CanApprove(ctx, actor, part, langCode)
	if err != nil {
		return err
	}
	if !canApprove {
		return &auth.InputError{Status: 403, Message: "没有批准译文权限"}
	}
	exists, err := e.trans.HasActiveSourceEntry(ctx, partID, entryKey)
	if err != nil {
		return err
	}
	if !exists {
		return &auth.InputError{Status: 404, Message: "条目不存在"}
	}
	err = e.trans.ApproveTranslation(ctx, partID, langCode, entryKey)
	if errors.Is(err, store.ErrNotFound) {
		return &auth.InputError{Status: 400, Message: "译文为空，不能批准"}
	}
	return err
}

func (e *Engine) ListSuggestions(ctx context.Context, partID uint64, langCode, entryKey string) ([]SuggestionView, error) {
	if !language.IsValid(langCode) {
		return nil, &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	if err := e.validateEntryKey(entryKey); err != nil {
		return nil, err
	}
	exists, err := e.trans.HasActiveSourceEntry(ctx, partID, entryKey)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, &auth.InputError{Status: 404, Message: "条目不存在"}
	}
	rows, err := e.trans.ListSuggestions(ctx, partID, langCode, entryKey)
	if err != nil {
		return nil, err
	}
	out := make([]SuggestionView, 0, len(rows))
	for _, r := range rows {
		out = append(out, SuggestionView{
			ID:          r.ID,
			Username:    r.Username,
			DisplayName: r.DisplayName,
			Text:        r.Text,
			CreatedAt:   r.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out, nil
}

func (e *Engine) CreateSuggestion(ctx context.Context, actor *model.User, partID uint64, langCode, entryKey, text string) (*SuggestionView, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, &auth.InputError{Status: 400, Message: "缺少建议内容"}
	}
	if !language.IsValid(langCode) {
		return nil, &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	if err := e.validateEntryKey(entryKey); err != nil {
		return nil, err
	}
	part, err := e.parts.FindByID(ctx, partID)
	if err != nil {
		return nil, err
	}
	if err := e.ensureLangAvailable(ctx, actor, part, langCode); err != nil {
		return nil, err
	}
	exists, err := e.trans.HasActiveSourceEntry(ctx, partID, entryKey)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, &auth.InputError{Status: 404, Message: "条目不存在"}
	}
	item := &model.TranslationSuggestion{
		PartID:       partID,
		LanguageCode: langCode,
		EntryKey:     entryKey,
		UserID:       actor.ID,
		Username:     actor.Username,
		DisplayName:  actor.DisplayName,
		Text:         text,
	}
	if err := e.trans.CreateSuggestion(ctx, item); err != nil {
		return nil, err
	}
	return &SuggestionView{
		ID:          item.ID,
		Username:    item.Username,
		DisplayName: item.DisplayName,
		Text:        item.Text,
		CreatedAt:   item.CreatedAt.UTC().Format(time.RFC3339),
	}, nil
}

func (e *Engine) AcceptSuggestion(ctx context.Context, actor *model.User, partID uint64, langCode, entryKey string, suggID uint64) error {
	if !language.IsValid(langCode) {
		return &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	if err := e.validateEntryKey(entryKey); err != nil {
		return err
	}
	part, err := e.parts.FindByID(ctx, partID)
	if err != nil {
		return err
	}
	canApprove, err := e.access.CanApprove(ctx, actor, part, langCode)
	if err != nil {
		return err
	}
	if !canApprove {
		return &auth.InputError{Status: 403, Message: "没有采纳建议权限"}
	}
	if err := e.ensureLangAvailable(ctx, actor, part, langCode); err != nil {
		return err
	}
	if err := e.trans.AcceptSuggestion(ctx, partID, langCode, entryKey, suggID, actor.Username, actor.Email); err != nil {
		return err
	}
	return e.projects.TouchContribution(ctx, part.ProjectID)
}

func (e *Engine) RejectSuggestion(ctx context.Context, actor *model.User, partID uint64, langCode, entryKey string, suggID uint64) error {
	if !language.IsValid(langCode) {
		return &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	part, err := e.parts.FindByID(ctx, partID)
	if err != nil {
		return err
	}
	sugg, err := e.trans.FindSuggestion(ctx, partID, langCode, entryKey, suggID)
	if err != nil {
		return err
	}
	canApprove, err := e.access.CanApprove(ctx, actor, part, langCode)
	if err != nil {
		return err
	}
	if !canApprove && sugg.UserID != actor.ID {
		return &auth.InputError{Status: 403, Message: "没有驳回该建议的权限"}
	}
	return e.trans.DeleteSuggestion(ctx, partID, langCode, entryKey, suggID)
}

// ImportFlatJSON 批量导入平铺译文映射；当需要初始化或重刷参考语言源词条模板时校验部件管理权限。
func (e *Engine) ImportFlatJSON(
	ctx context.Context,
	actor *model.User,
	partID uint64,
	langCode string,
	entries map[string]string,
	orderedKeys []string,
	overwrite bool,
) (*ImportResult, error) {
	if !language.IsValid(langCode) {
		return nil, &auth.InputError{Status: 400, Message: "不支持的目标语言代码"}
	}
	part, err := e.parts.FindByID(ctx, partID)
	if err != nil {
		return nil, err
	}
	proj, err := e.projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		return nil, err
	}
	if overwrite {
		canApprove, permErr := e.access.CanApprove(ctx, actor, part, langCode)
		if permErr != nil {
			return nil, permErr
		}
		if !canApprove {
			return nil, &auth.InputError{Status: 403, Message: "覆盖已有译文需要批准或管理权限"}
		}
	}
	if err := e.ensureLangAvailable(ctx, actor, part, langCode); err != nil {
		return nil, err
	}

	sources, err := e.trans.ListActiveSourceEntries(ctx, partID)
	if err != nil {
		return nil, err
	}
	if langCode == proj.ReferenceLanguage && (len(sources) == 0 || overwrite) {
		canManage, mErr := e.access.CanManagePart(ctx, actor, part)
		if mErr != nil {
			return nil, mErr
		}
		if !canManage {
			return nil, &auth.InputError{Status: 403, Message: "初始化或覆盖源词条模板需要部件管理权限"}
		}
		srcInputs := make([]store.SourceEntryInput, 0, len(entries))
		for _, k := range orderedKeys {
			trimmedKey := strings.TrimSpace(k)
			if trimmedKey == "" || len(trimmedKey) > 191 {
				return nil, &auth.InputError{Status: 400, Message: "导入词条键不能为空且长度不超过 191 个字符"}
			}
			if val, ok := entries[k]; ok && val != "" {
				srcInputs = append(srcInputs, store.SourceEntryInput{Key: trimmedKey, Text: val})
			}
		}
		if len(srcInputs) > 0 {
			if err := e.trans.SyncSourceEntries(ctx, partID, srcInputs); err != nil {
				return nil, fmt.Errorf("初始化源词条失败: %w", err)
			}
		}
	}

	cleanedEntries := make(map[string]string, len(entries))
	for k, v := range entries {
		trimmedKey := strings.TrimSpace(k)
		if trimmedKey == "" || len(trimmedKey) > 191 {
			return nil, &auth.InputError{Status: 400, Message: "导入词条键不能为空且长度不超过 191 个字符"}
		}
		cleanedEntries[trimmedKey] = v
	}

	imported, skipped, err := e.trans.ImportTranslations(ctx, partID, langCode, cleanedEntries, overwrite, actor.Username, actor.Email)
	if err != nil {
		return nil, err
	}
	if imported > 0 {
		if err := e.projects.TouchContribution(ctx, proj.ID); err != nil {
			return nil, err
		}
	}
	return &ImportResult{Imported: imported, Skipped: skipped}, nil
}

func computeStats(sources []model.SourceEntry, transByKey map[string]model.Translation, suggestionTotal int) ProgressStats {
	total := len(sources)
	if total == 0 {
		return ProgressStats{Suggestions: suggestionTotal}
	}
	translated := 0
	incompleteStrings := 0
	incompleteWords := 0
	incompleteChars := 0
	failingChecks := 0
	for _, src := range sources {
		t, ok := transByKey[src.EntryKey]
		if !ok || t.TargetText == "" {
			incompleteStrings++
			incompleteWords += countWords(src.SourceText)
			incompleteChars += countChars(src.SourceText)
			continue
		}
		translated++
		if len(CheckFormat(src.SourceText, t.TargetText)) > 0 {
			failingChecks++
		}
	}
	percent := (translated * 100) / total
	return ProgressStats{
		TranslatedPercent:   percent,
		IncompleteStrings:   incompleteStrings,
		IncompleteWords:     incompleteWords,
		IncompleteChars:     incompleteChars,
		UntranslatedStrings: incompleteStrings,
		FailingChecks:       failingChecks,
		Suggestions:         suggestionTotal,
		Comments:            0,
	}
}

func (e *Engine) PartStatsForLang(ctx context.Context, partID uint64, langCode string) (ProgressStats, int, error) {
	sources, err := e.trans.ListActiveSourceEntries(ctx, partID)
	if err != nil {
		return ProgressStats{}, 0, err
	}
	targets, err := e.trans.ListTranslations(ctx, partID, langCode)
	if err != nil {
		return ProgressStats{}, 0, err
	}
	byKey := make(map[string]model.Translation, len(targets))
	for _, t := range targets {
		byKey[t.EntryKey] = t
	}
	suggByKey, err := e.trans.CountSuggestionsByPartLang(ctx, partID, langCode)
	if err != nil {
		return ProgressStats{}, 0, err
	}
	suggTotal := 0
	for _, n := range suggByKey {
		suggTotal += n
	}
	return computeStats(sources, byKey, suggTotal), len(sources), nil
}

func (e *Engine) PartLanguageProgress(ctx context.Context, partID uint64) ([]LanguageProgressView, error) {
	codes, err := e.parts.ListLanguages(ctx, partID)
	if err != nil {
		return nil, err
	}
	sources, err := e.trans.ListActiveSourceEntries(ctx, partID)
	if err != nil {
		return nil, err
	}
	allTrans, err := e.trans.ListAllPartTranslations(ctx, partID)
	if err != nil {
		return nil, err
	}
	byLang := make(map[string]map[string]model.Translation)
	for _, t := range allTrans {
		if byLang[t.LanguageCode] == nil {
			byLang[t.LanguageCode] = make(map[string]model.Translation)
		}
		byLang[t.LanguageCode][t.EntryKey] = t
	}

	out := make([]LanguageProgressView, 0, len(codes))
	for _, code := range codes {
		stats := computeStats(sources, byLang[code], 0)
		name := code
		if info, ok := language.Find(code); ok {
			name = info.Name
		}
		out = append(out, LanguageProgressView{
			Code:                code,
			Name:                name,
			TranslatedPercent:   stats.TranslatedPercent,
			UntranslatedStrings: stats.UntranslatedStrings,
			TotalStrings:        len(sources),
		})
	}
	return out, nil
}

func (e *Engine) ProjectLanguageProgress(ctx context.Context, projectID uint64) ([]LanguageProgressView, error) {
	parts, err := e.parts.ListByProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	langOrder := make([]string, 0)
	langSeen := make(map[string]bool)
	totalStrings := make(map[string]int)
	translatedStrings := make(map[string]int)

	for _, part := range parts {
		rows, lErr := e.PartLanguageProgress(ctx, part.ID)
		if lErr != nil {
			return nil, lErr
		}
		for _, row := range rows {
			if !langSeen[row.Code] {
				langSeen[row.Code] = true
				langOrder = append(langOrder, row.Code)
			}
			totalStrings[row.Code] += row.TotalStrings
			translatedStrings[row.Code] += row.TotalStrings - row.UntranslatedStrings
		}
	}

	out := make([]LanguageProgressView, 0, len(langOrder))
	for _, code := range langOrder {
		total := totalStrings[code]
		translated := translatedStrings[code]
		percent := 0
		if total > 0 {
			percent = (translated * 100) / total
		}
		name := code
		if info, ok := language.Find(code); ok {
			name = info.Name
		}
		out = append(out, LanguageProgressView{
			Code:                code,
			Name:                name,
			TranslatedPercent:   percent,
			UntranslatedStrings: total - translated,
			TotalStrings:        total,
		})
	}
	return out, nil
}

func (e *Engine) PartProgressForProject(ctx context.Context, projectID uint64, langCode string) ([]PartProgressView, error) {
	parts, err := e.parts.ListByProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]PartProgressView, 0, len(parts))
	for _, p := range parts {
		stats, _, sErr := e.PartStatsForLang(ctx, p.ID, langCode)
		if sErr != nil {
			return nil, sErr
		}
		out = append(out, PartProgressView{
			ID:            p.ID,
			ProjectID:     p.ProjectID,
			Slug:          p.Slug,
			Name:          p.Name,
			Namespace:     p.Namespace,
			RepoURL:       p.RepoURL,
			Branch:        p.Branch,
			PushMode:      p.PushMode,
			PRForkMode:    p.PRForkMode,
			ForkOwner:     p.ForkOwner,
			ForkBranch:    p.ForkBranch,
			FileMask:      p.FileMask,
			TemplatePath:  p.TemplatePath,
			ProgressStats: stats,
		})
	}
	return out, nil
}

func (e *Engine) ProjectProgress(ctx context.Context, project *model.Project, langCode string, followed bool) (*ProjectProgressView, error) {
	parts, err := e.parts.ListByProject(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	var agg ProgressStats
	totalEntries := 0
	translatedEntries := 0
	for _, p := range parts {
		stats, partTotal, sErr := e.PartStatsForLang(ctx, p.ID, langCode)
		if sErr != nil {
			return nil, sErr
		}
		totalEntries += partTotal
		translatedEntries += partTotal - stats.IncompleteStrings
		agg.IncompleteStrings += stats.IncompleteStrings
		agg.IncompleteWords += stats.IncompleteWords
		agg.IncompleteChars += stats.IncompleteChars
		agg.UntranslatedStrings += stats.UntranslatedStrings
		agg.FailingChecks += stats.FailingChecks
		agg.Suggestions += stats.Suggestions
		agg.Comments += stats.Comments
	}
	if totalEntries > 0 {
		agg.TranslatedPercent = (translatedEntries * 100) / totalEntries
	}
	lastContrib := ""
	if project.LastContributionAt != nil && !project.LastContributionAt.IsZero() {
		lastContrib = project.LastContributionAt.UTC().Format(time.RFC3339)
	}
	return &ProjectProgressView{
		ID:                 project.ID,
		Slug:               project.Slug,
		Name:               project.Name,
		Namespace:          project.Namespace,
		Description:        project.Description,
		CreatedBy:          project.CreatedBy,
		LastContributionAt: lastContrib,
		Followed:           followed,
		ProgressStats:      agg,
	}, nil
}
