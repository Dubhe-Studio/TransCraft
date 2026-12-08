package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"transcraft/internal/model"
)

type gormPartStore struct {
	db *gorm.DB
}

// NewPartStore 构造基于 GORM 的部件仓储实现。
func NewPartStore(db *gorm.DB) PartStore {
	return &gormPartStore{db: db}
}

func (s *gormPartStore) Create(ctx context.Context, part *model.Part, referenceLanguage string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(part).Error; err != nil {
			return translateError(err)
		}
		if referenceLanguage != "" {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.PartLanguage{
				PartID:       part.ID,
				LanguageCode: referenceLanguage,
			}).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
}

func (s *gormPartStore) FindByID(ctx context.Context, id uint64) (*model.Part, error) {
	var part model.Part
	if err := s.db.WithContext(ctx).First(&part, id).Error; err != nil {
		return nil, translateError(err)
	}
	return &part, nil
}

func (s *gormPartStore) FindBySlugs(ctx context.Context, projectSlug, partSlug string) (*model.Part, error) {
	var part model.Part
	err := s.db.WithContext(ctx).
		Joins("JOIN projects ON projects.id = parts.project_id").
		Where("projects.slug = ? AND parts.slug = ?", projectSlug, partSlug).
		First(&part).Error
	if err != nil {
		return nil, translateError(err)
	}
	return &part, nil
}

func (s *gormPartStore) ListByProject(ctx context.Context, projectID uint64) ([]model.Part, error) {
	items := make([]model.Part, 0)
	if err := s.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormPartStore) Update(ctx context.Context, part *model.Part) error {
	res := s.db.WithContext(ctx).Model(&model.Part{}).Where("id = ?", part.ID).Updates(map[string]any{
		"slug":          part.Slug,
		"name":          part.Name,
		"namespace":     part.Namespace,
		"repo_url":      part.RepoURL,
		"branch":        part.Branch,
		"push_mode":     part.PushMode,
		"pr_fork_mode":  part.PRForkMode,
		"fork_owner":    part.ForkOwner,
		"fork_branch":   part.ForkBranch,
		"file_mask":     part.FileMask,
		"template_path": part.TemplatePath,
	})
	if res.Error != nil {
		return translateError(res.Error)
	}
	return nil
}

func (s *gormPartStore) Delete(ctx context.Context, id uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var part model.Part
		if err := tx.First(&part, id).Error; err != nil {
			return translateError(err)
		}
		return deletePartsCascade(tx, []uint64{id})
	})
}

func (s *gormPartStore) ListLanguages(ctx context.Context, partID uint64) ([]string, error) {
	codes := make([]string, 0)
	if err := s.db.WithContext(ctx).
		Model(&model.PartLanguage{}).
		Where("part_id = ?", partID).
		Order("language_code ASC").
		Pluck("language_code", &codes).Error; err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *gormPartStore) AddLanguage(ctx context.Context, partID uint64, langCode string) error {
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&model.PartLanguage{PartID: partID, LanguageCode: langCode}).Error
}

func (s *gormPartStore) RemoveLanguage(ctx context.Context, partID uint64, langCode string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("part_id = ? AND language_code = ?", partID, langCode).Delete(&model.PartLanguage{}).Error; err != nil {
			return err
		}
		if err := tx.Where("part_id = ? AND language_code = ?", partID, langCode).Delete(&model.LanguageMember{}).Error; err != nil {
			return err
		}
		if err := tx.Where("part_id = ? AND language_code = ?", partID, langCode).Delete(&model.Translation{}).Error; err != nil {
			return err
		}
		if err := tx.Where("part_id = ? AND language_code = ?", partID, langCode).Delete(&model.TranslationSuggestion{}).Error; err != nil {
			return err
		}
		return nil
	})
}

func (s *gormPartStore) FindPartMemberRole(ctx context.Context, partID, userID uint64) (string, error) {
	var member model.PartMember
	err := s.db.WithContext(ctx).
		Where("part_id = ? AND user_id = ?", partID, userID).
		First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return member.Role, nil
}

func (s *gormPartStore) ListPartMembers(ctx context.Context, partID uint64) ([]MemberRecord, error) {
	rows := make([]memberAvatarRow, 0)
	err := s.db.WithContext(ctx).
		Table("part_members").
		Select("users.username, users.display_name, users.avatar_url, part_members.role, COALESCE(gh.external_id, '') AS github_external_id, COALESCE(gh.external_avatar_url, '') AS github_avatar_url").
		Joins("JOIN users ON users.id = part_members.user_id").
		Joins("LEFT JOIN user_identities AS gh ON gh.user_id = users.id AND gh.provider = ?", "github").
		Where("part_members.part_id = ?", partID).
		Order("users.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return toMemberRecords(rows), nil
}

func (s *gormPartStore) AddPartMember(ctx context.Context, partID uint64, username, role string) ([]MemberRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var part model.Part
		if err := tx.First(&part, partID).Error; err != nil {
			return translateError(err)
		}
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Create(&model.PartMember{PartID: partID, UserID: user.ID, Role: role}).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListPartMembers(ctx, partID)
}

func (s *gormPartStore) UpdatePartMemberRole(ctx context.Context, partID uint64, username, role string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		res := tx.Model(&model.PartMember{}).
			Where("part_id = ? AND user_id = ?", partID, user.ID).
			Update("role", role)
		if res.Error != nil {
			return translateError(res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *gormPartStore) RemovePartMember(ctx context.Context, partID uint64, username string) error {
	var user model.User
	if err := s.db.WithContext(ctx).Where("username = ?", username).First(&user).Error; err != nil {
		return translateError(err)
	}
	return s.db.WithContext(ctx).Where("part_id = ? AND user_id = ?", partID, user.ID).Delete(&model.PartMember{}).Error
}

func (s *gormPartStore) FindLanguageMemberRole(ctx context.Context, partID uint64, langCode string, userID uint64) (string, error) {
	var member model.LanguageMember
	err := s.db.WithContext(ctx).
		Where("part_id = ? AND language_code = ? AND user_id = ?", partID, langCode, userID).
		First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return member.Role, nil
}

func (s *gormPartStore) ListLanguageMembers(ctx context.Context, partID uint64, langCode string) ([]MemberRecord, error) {
	rows := make([]memberAvatarRow, 0)
	err := s.db.WithContext(ctx).
		Table("language_members").
		Select("users.username, users.display_name, users.avatar_url, language_members.role, COALESCE(gh.external_id, '') AS github_external_id, COALESCE(gh.external_avatar_url, '') AS github_avatar_url").
		Joins("JOIN users ON users.id = language_members.user_id").
		Joins("LEFT JOIN user_identities AS gh ON gh.user_id = users.id AND gh.provider = ?", "github").
		Where("language_members.part_id = ? AND language_members.language_code = ?", partID, langCode).
		Order("users.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return toMemberRecords(rows), nil
}

func (s *gormPartStore) AddLanguageMember(ctx context.Context, partID uint64, langCode, username, role string) ([]MemberRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var part model.Part
		if err := tx.First(&part, partID).Error; err != nil {
			return translateError(err)
		}
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Create(&model.LanguageMember{
			PartID:       partID,
			LanguageCode: langCode,
			UserID:       user.ID,
			Role:         role,
		}).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListLanguageMembers(ctx, partID, langCode)
}

func (s *gormPartStore) UpdateLanguageMemberRole(ctx context.Context, partID uint64, langCode, username, role string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		res := tx.Model(&model.LanguageMember{}).
			Where("part_id = ? AND language_code = ? AND user_id = ?", partID, langCode, user.ID).
			Update("role", role)
		if res.Error != nil {
			return translateError(res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *gormPartStore) RemoveLanguageMember(ctx context.Context, partID uint64, langCode, username string) error {
	var user model.User
	if err := s.db.WithContext(ctx).Where("username = ?", username).First(&user).Error; err != nil {
		return translateError(err)
	}
	return s.db.WithContext(ctx).
		Where("part_id = ? AND language_code = ? AND user_id = ?", partID, langCode, user.ID).
		Delete(&model.LanguageMember{}).Error
}

func (s *gormPartStore) UpdateSyncState(ctx context.Context, partID uint64, commit, status, errMsg, prURL string, prNumber int) error {
	now := time.Now().UTC()
	updates := map[string]any{
		"last_synced_at":  &now,
		"last_sync_status": status,
		"last_sync_error":  errMsg,
	}
	if commit != "" {
		updates["last_synced_commit"] = commit
	}
	if prURL != "" {
		updates["pull_request_url"] = prURL
		updates["pull_request_number"] = prNumber
	}
	res := s.db.WithContext(ctx).Model(&model.Part{}).Where("id = ?", partID).Updates(updates)
	if res.Error != nil {
		return translateError(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *gormPartStore) UpdateGitHubToken(ctx context.Context, partID uint64, encryptedToken string) error {
	res := s.db.WithContext(ctx).Model(&model.Part{}).Where("id = ?", partID).Update("github_token_encrypted", encryptedToken)
	if res.Error != nil {
		return translateError(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
