package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"transcraft/internal/model"
)

type gormAdminStore struct {
	db *gorm.DB
}

// NewAdminStore 构造基于 GORM 的站点管理仓储实现。
func NewAdminStore(db *gorm.DB) AdminStore {
	return &gormAdminStore{db: db}
}

func (s *gormAdminStore) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var setting model.SiteSetting
	err := s.db.WithContext(ctx).
		Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: key}).
		First(&setting).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return setting.Value, true, nil
}

func (s *gormAdminStore) SetSetting(ctx context.Context, key, value string) error {
	item := model.SiteSetting{Key: key, Value: value}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		}).
		Create(&item).Error
}

func (s *gormAdminStore) ListInvites(ctx context.Context) ([]model.InviteCode, error) {
	items := make([]model.InviteCode, 0)
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormAdminStore) CreateInvite(ctx context.Context, invite *model.InviteCode) error {
	if err := s.db.WithContext(ctx).Create(invite).Error; err != nil {
		return translateError(err)
	}
	return nil
}

func (s *gormAdminStore) DeleteInvite(ctx context.Context, code string) error {
	return s.db.WithContext(ctx).Where("code = ?", code).Delete(&model.InviteCode{}).Error
}

func (s *gormAdminStore) ListSiteGroups(ctx context.Context) ([]SiteGroupRecord, error) {
	return listSiteGroupsWithDB(ctx, s.db)
}

func listSiteGroupsWithDB(ctx context.Context, db *gorm.DB) ([]SiteGroupRecord, error) {
	var groups []model.SiteGroup
	if err := db.WithContext(ctx).Order("id ASC").Find(&groups).Error; err != nil {
		return nil, err
	}
	records := make([]SiteGroupRecord, 0, len(groups))
	if len(groups) == 0 {
		return records, nil
	}

	groupIDs := make([]uint64, len(groups))
	for i, g := range groups {
		groupIDs[i] = g.ID
	}

	type memberRow struct {
		GroupID  uint64
		Username string
	}
	var rows []memberRow
	err := db.WithContext(ctx).
		Table("site_group_members").
		Select("site_group_members.group_id, users.username").
		Joins("JOIN users ON users.id = site_group_members.user_id").
		Where("site_group_members.group_id IN ?", groupIDs).
		Order("users.username ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	byGroup := make(map[uint64][]string, len(groups))
	for _, r := range rows {
		byGroup[r.GroupID] = append(byGroup[r.GroupID], r.Username)
	}
	for _, g := range groups {
		members := byGroup[g.ID]
		if members == nil {
			members = []string{}
		}
		records = append(records, SiteGroupRecord{
			ID:      g.ID,
			Name:    g.Name,
			Members: members,
		})
	}
	return records, nil
}

func resolveMemberUserIDs(tx *gorm.DB, usernames []string) ([]uint64, error) {
	cleaned := make([]string, 0, len(usernames))
	seen := make(map[string]bool, len(usernames))
	for _, raw := range usernames {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		cleaned = append(cleaned, name)
	}
	if len(cleaned) == 0 {
		return nil, nil
	}

	var users []model.User
	if err := tx.Where("username IN ?", cleaned).Find(&users).Error; err != nil {
		return nil, err
	}
	byName := make(map[string]uint64, len(users))
	for _, u := range users {
		byName[u.Username] = u.ID
	}
	ids := make([]uint64, 0, len(cleaned))
	for _, name := range cleaned {
		uid, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("%w: 用户 %q 不存在", ErrNotFound, name)
		}
		ids = append(ids, uid)
	}
	return ids, nil
}

func (s *gormAdminStore) CreateSiteGroup(ctx context.Context, name string, members []string) ([]SiteGroupRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		group := model.SiteGroup{Name: strings.TrimSpace(name)}
		if err := tx.Create(&group).Error; err != nil {
			return translateError(err)
		}
		userIDs, err := resolveMemberUserIDs(tx, members)
		if err != nil {
			return err
		}
		for _, uid := range userIDs {
			if err := tx.Create(&model.SiteGroupMember{GroupID: group.ID, UserID: uid}).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListSiteGroups(ctx)
}

func (s *gormAdminStore) UpdateSiteGroup(ctx context.Context, id uint64, name string, members []string) ([]SiteGroupRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var group model.SiteGroup
		if err := tx.First(&group, id).Error; err != nil {
			return translateError(err)
		}
		group.Name = strings.TrimSpace(name)
		if err := tx.Save(&group).Error; err != nil {
			return translateError(err)
		}
		userIDs, err := resolveMemberUserIDs(tx, members)
		if err != nil {
			return err
		}
		if err := tx.Where("group_id = ?", id).Delete(&model.SiteGroupMember{}).Error; err != nil {
			return err
		}
		for _, uid := range userIDs {
			if err := tx.Create(&model.SiteGroupMember{GroupID: id, UserID: uid}).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListSiteGroups(ctx)
}

func (s *gormAdminStore) DeleteSiteGroup(ctx context.Context, id uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var group model.SiteGroup
		if err := tx.First(&group, id).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Where("group_id = ?", id).Delete(&model.SiteGroupMember{}).Error; err != nil {
			return err
		}
		return tx.Delete(&group).Error
	})
}
