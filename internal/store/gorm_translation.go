package store

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"transcraft/internal/model"
)

type gormTranslationStore struct {
	db *gorm.DB
}

// NewTranslationStore 构造基于 GORM 的翻译与建议仓储实现。
func NewTranslationStore(db *gorm.DB) TranslationStore {
	return &gormTranslationStore{db: db}
}

func (s *gormTranslationStore) SyncSourceEntries(ctx context.Context, partID uint64, entries []SourceEntryInput) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.SourceEntry{}).
			Where("part_id = ?", partID).
			Update("active", false).Error; err != nil {
			return err
		}
		for idx, item := range entries {
			key := strings.TrimSpace(item.Key)
			if key == "" {
				continue
			}
			row := model.SourceEntry{
				PartID:     partID,
				EntryKey:   key,
				SourceText: item.Text,
				SortOrder:  idx,
				Active:     true,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "part_id"}, {Name: "entry_key"}},
				DoUpdates: clause.AssignmentColumns([]string{"source_text", "sort_order", "active", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
}

func (s *gormTranslationStore) ListActiveSourceEntries(ctx context.Context, partID uint64) ([]model.SourceEntry, error) {
	items := make([]model.SourceEntry, 0)
	err := s.db.WithContext(ctx).
		Where("part_id = ? AND active = ?", partID, true).
		Order("sort_order ASC, id ASC").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormTranslationStore) HasActiveSourceEntry(ctx context.Context, partID uint64, entryKey string) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).
		Model(&model.SourceEntry{}).
		Where("part_id = ? AND entry_key = ? AND active = ?", partID, entryKey, true).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *gormTranslationStore) ListTranslations(ctx context.Context, partID uint64, langCode string) ([]model.Translation, error) {
	items := make([]model.Translation, 0)
	err := s.db.WithContext(ctx).
		Where("part_id = ? AND language_code = ?", partID, langCode).
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormTranslationStore) ListAllPartTranslations(ctx context.Context, partID uint64) ([]model.Translation, error) {
	items := make([]model.Translation, 0)
	err := s.db.WithContext(ctx).
		Where("part_id = ?", partID).
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormTranslationStore) ListDirtyTranslations(ctx context.Context, partID uint64) ([]model.Translation, error) {
	items := make([]model.Translation, 0)
	err := s.db.WithContext(ctx).
		Where("part_id = ? AND dirty = ?", partID, true).
		Order("language_code ASC, entry_key ASC").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormTranslationStore) CountDirtyTranslations(ctx context.Context, partID uint64) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).
		Model(&model.Translation{}).
		Where("part_id = ? AND dirty = ?", partID, true).
		Count(&count).Error
	return count, err
}

func (s *gormTranslationStore) ClearDirty(ctx context.Context, partID uint64, targets []DirtyTranslationTarget) error {
	if len(targets) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, t := range targets {
			if err := tx.Model(&model.Translation{}).
				Where("part_id = ? AND id = ? AND target_text = ?", partID, t.ID, t.TargetText).
				Update("dirty", false).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *gormTranslationStore) UpsertSyncedTranslations(ctx context.Context, partID uint64, langCode string, items []model.Translation) error {
	if len(items) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existingRows []model.Translation
		if err := tx.Where("part_id = ? AND language_code = ?", partID, langCode).Find(&existingRows).Error; err != nil {
			return err
		}
		existingByKey := make(map[string]model.Translation, len(existingRows))
		for _, row := range existingRows {
			existingByKey[row.EntryKey] = row
		}
		for i := range items {
			item := items[i]
			if cur, exists := existingByKey[item.EntryKey]; exists {
				if cur.Dirty {
					// 若 Git 远端已存在相同译文，清除冗余待推送标记（校验 dirty/target_text 防止并发误清）；有实质差异则继续保留本地修改
					if cur.TargetText == item.TargetText {
						if err := tx.Model(&model.Translation{}).
							Where("id = ? AND dirty = ? AND target_text = ?", cur.ID, true, item.TargetText).
							Updates(map[string]any{
								"approved": cur.Approved || item.Approved,
								"dirty":    false,
							}).Error; err != nil {
							return err
						}
					}
					continue
				}
				if err := tx.Model(&model.Translation{}).
					Where("id = ? AND dirty = ?", cur.ID, false).
					Updates(map[string]any{
						"target_text":      item.TargetText,
						"approved":         item.Approved,
						"dirty":            false,
						"updated_by":       item.UpdatedBy,
						"updated_by_email": item.UpdatedByEmail,
					}).Error; err != nil {
					return err
				}
				continue
			}
			item.PartID = partID
			item.LanguageCode = langCode
			item.Dirty = false
			if err := tx.Create(&item).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
}

func (s *gormTranslationStore) UpsertTranslation(ctx context.Context, item *model.Translation) error {
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "part_id"}, {Name: "language_code"}, {Name: "entry_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"target_text", "approved", "dirty", "updated_by", "updated_by_email", "updated_at"}),
		}).
		Create(item).Error
}

func (s *gormTranslationStore) UpsertSyncedTranslation(ctx context.Context, item *model.Translation) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing model.Translation
		err := tx.Where("part_id = ? AND language_code = ? AND entry_key = ?", item.PartID, item.LanguageCode, item.EntryKey).
			First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			// 本地存在尚未推送到 Git 的修改时保留本地译文；若文本与远端一致则按 CAS 条件清除冗余 dirty 标记
			if existing.Dirty {
				if existing.TargetText == item.TargetText {
					return tx.Model(&model.Translation{}).
						Where("id = ? AND dirty = ? AND target_text = ?", existing.ID, true, item.TargetText).
						Updates(map[string]any{
							"approved": existing.Approved || item.Approved,
							"dirty":    false,
						}).Error
				}
				return nil
			}
			return tx.Model(&model.Translation{}).
				Where("id = ? AND dirty = ?", existing.ID, false).
				Updates(map[string]any{
					"target_text":      item.TargetText,
					"approved":         item.Approved,
					"dirty":            false,
					"updated_by":       item.UpdatedBy,
					"updated_by_email": item.UpdatedByEmail,
				}).Error
		}
		item.Dirty = false
		return tx.Create(item).Error
	})
}

func (s *gormTranslationStore) ApproveTranslation(ctx context.Context, partID uint64, langCode, entryKey string) error {
	res := s.db.WithContext(ctx).
		Model(&model.Translation{}).
		Where("part_id = ? AND language_code = ? AND entry_key = ? AND TRIM(target_text) <> ''", partID, langCode, entryKey).
		Update("approved", true)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *gormTranslationStore) ImportTranslations(
	ctx context.Context,
	partID uint64,
	langCode string,
	entries map[string]string,
	overwrite bool,
	actorName, actorEmail string,
) (int, int, error) {
	imported := 0
	skipped := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var sources []model.SourceEntry
		if err := tx.Where("part_id = ? AND active = ?", partID, true).Order("sort_order ASC, id ASC").Find(&sources).Error; err != nil {
			return err
		}
		var existingRows []model.Translation
		if err := tx.Where("part_id = ? AND language_code = ?", partID, langCode).Find(&existingRows).Error; err != nil {
			return err
		}
		existingByKey := make(map[string]model.Translation, len(existingRows))
		for _, r := range existingRows {
			existingByKey[r.EntryKey] = r
		}

		for _, src := range sources {
			incoming, ok := entries[src.EntryKey]
			if !ok || incoming == "" {
				continue
			}
			cur, hasCur := existingByKey[src.EntryKey]
			if hasCur && cur.TargetText == incoming {
				skipped++
				continue
			}
			if hasCur && cur.TargetText != "" && !overwrite {
				skipped++
				continue
			}
			row := model.Translation{
				PartID:         partID,
				LanguageCode:   langCode,
				EntryKey:       src.EntryKey,
				TargetText:     incoming,
				Approved:       false,
				Dirty:          true,
				UpdatedBy:      actorName,
				UpdatedByEmail: actorEmail,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "part_id"}, {Name: "language_code"}, {Name: "entry_key"}},
				DoUpdates: clause.AssignmentColumns([]string{"target_text", "approved", "dirty", "updated_by", "updated_by_email", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return translateError(err)
			}
			imported++
		}
		return nil
	})
	return imported, skipped, err
}

func (s *gormTranslationStore) ListSuggestions(ctx context.Context, partID uint64, langCode, entryKey string) ([]model.TranslationSuggestion, error) {
	items := make([]model.TranslationSuggestion, 0)
	err := s.db.WithContext(ctx).
		Where("part_id = ? AND language_code = ? AND entry_key = ?", partID, langCode, entryKey).
		Order("id ASC").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormTranslationStore) CountSuggestionsByPartLang(ctx context.Context, partID uint64, langCode string) (map[string]int, error) {
	type row struct {
		EntryKey string
		Total    int
	}
	var rows []row
	err := s.db.WithContext(ctx).
		Model(&model.TranslationSuggestion{}).
		Select("entry_key, COUNT(*) AS total").
		Where("part_id = ? AND language_code = ?", partID, langCode).
		Group("entry_key").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.EntryKey] = r.Total
	}
	return out, nil
}

func (s *gormTranslationStore) CountAllSuggestionsByPart(ctx context.Context, partID uint64) (map[string]int, error) {
	type row struct {
		LanguageCode string
		Total        int
	}
	var rows []row
	err := s.db.WithContext(ctx).
		Model(&model.TranslationSuggestion{}).
		Select("language_code, COUNT(*) AS total").
		Where("part_id = ?", partID).
		Group("language_code").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.LanguageCode] = r.Total
	}
	return out, nil
}

func (s *gormTranslationStore) CreateSuggestion(ctx context.Context, item *model.TranslationSuggestion) error {
	return s.db.WithContext(ctx).Create(item).Error
}

func (s *gormTranslationStore) FindSuggestion(ctx context.Context, partID uint64, langCode, entryKey string, suggestionID uint64) (*model.TranslationSuggestion, error) {
	var item model.TranslationSuggestion
	err := s.db.WithContext(ctx).
		Where("id = ? AND part_id = ? AND language_code = ? AND entry_key = ?", suggestionID, partID, langCode, entryKey).
		First(&item).Error
	if err != nil {
		return nil, translateError(err)
	}
	return &item, nil
}

func (s *gormTranslationStore) AcceptSuggestion(ctx context.Context, partID uint64, langCode, entryKey string, suggestionID uint64, actorName, actorEmail string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var sugg model.TranslationSuggestion
		err := tx.Where("id = ? AND part_id = ? AND language_code = ? AND entry_key = ?", suggestionID, partID, langCode, entryKey).
			First(&sugg).Error
		if err != nil {
			return translateError(err)
		}
		row := model.Translation{
			PartID:         partID,
			LanguageCode:   langCode,
			EntryKey:       entryKey,
			TargetText:     sugg.Text,
			Approved:       true,
			Dirty:          true,
			UpdatedBy:      actorName,
			UpdatedByEmail: actorEmail,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "part_id"}, {Name: "language_code"}, {Name: "entry_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"target_text", "approved", "dirty", "updated_by", "updated_by_email", "updated_at"}),
		}).Create(&row).Error; err != nil {
			return translateError(err)
		}
		return tx.Delete(&sugg).Error
	})
}

func (s *gormTranslationStore) DeleteSuggestion(ctx context.Context, partID uint64, langCode, entryKey string, suggestionID uint64) error {
	res := s.db.WithContext(ctx).
		Where("id = ? AND part_id = ? AND language_code = ? AND entry_key = ?", suggestionID, partID, langCode, entryKey).
		Delete(&model.TranslationSuggestion{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
