package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"transcraft/internal/model"
)

type gormProjectStore struct {
	db *gorm.DB
}

// NewProjectStore 构造基于 GORM 的项目仓储实现。
func NewProjectStore(db *gorm.DB) ProjectStore {
	return &gormProjectStore{db: db}
}

func (s *gormProjectStore) Create(ctx context.Context, project *model.Project, creatorID uint64) error {
	project.CreatedByUserID = creatorID
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(project).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Create(&model.ProjectMember{
			ProjectID: project.ID,
			UserID:    creatorID,
			Role:      "owner",
		}).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.ProjectFollow{
			UserID:    creatorID,
			ProjectID: project.ID,
		}).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
}

func (s *gormProjectStore) FindByID(ctx context.Context, id uint64) (*model.Project, error) {
	var project model.Project
	if err := s.db.WithContext(ctx).First(&project, id).Error; err != nil {
		return nil, translateError(err)
	}
	return &project, nil
}

func (s *gormProjectStore) FindBySlug(ctx context.Context, slug string) (*model.Project, error) {
	var project model.Project
	if err := s.db.WithContext(ctx).Where("slug = ?", slug).First(&project).Error; err != nil {
		return nil, translateError(err)
	}
	return &project, nil
}

func (s *gormProjectStore) FindByKey(ctx context.Context, key string) (*model.Project, error) {
	trimmed := strings.TrimSpace(key)
	if id, err := strconv.ParseUint(trimmed, 10, 64); err == nil && id > 0 {
		proj, findErr := s.FindByID(ctx, id)
		if findErr == nil {
			return proj, nil
		}
		if !errors.Is(findErr, ErrNotFound) {
			return nil, findErr
		}
	}
	return s.FindBySlug(ctx, trimmed)
}

func (s *gormProjectStore) Update(ctx context.Context, project *model.Project) error {
	res := s.db.WithContext(ctx).Model(&model.Project{}).Where("id = ?", project.ID).Updates(map[string]any{
		"slug":               project.Slug,
		"name":               project.Name,
		"namespace":          project.Namespace,
		"description":        project.Description,
		"file_mask":          project.FileMask,
		"template_path":      project.TemplatePath,
		"reference_language": project.ReferenceLanguage,
	})
	if res.Error != nil {
		return translateError(res.Error)
	}
	return nil
}

func deletePartsCascade(tx *gorm.DB, partIDs []uint64) error {
	if len(partIDs) == 0 {
		return nil
	}
	if err := tx.Where("part_id IN ?", partIDs).Delete(&model.PartLanguage{}).Error; err != nil {
		return err
	}
	if err := tx.Where("part_id IN ?", partIDs).Delete(&model.PartMember{}).Error; err != nil {
		return err
	}
	if err := tx.Where("part_id IN ?", partIDs).Delete(&model.LanguageMember{}).Error; err != nil {
		return err
	}
	if err := tx.Where("part_id IN ?", partIDs).Delete(&model.SourceEntry{}).Error; err != nil {
		return err
	}
	if err := tx.Where("part_id IN ?", partIDs).Delete(&model.Translation{}).Error; err != nil {
		return err
	}
	if err := tx.Where("part_id IN ?", partIDs).Delete(&model.TranslationSuggestion{}).Error; err != nil {
		return err
	}
	return tx.Where("id IN ?", partIDs).Delete(&model.Part{}).Error
}

func (s *gormProjectStore) Delete(ctx context.Context, id uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var proj model.Project
		if err := tx.First(&proj, id).Error; err != nil {
			return translateError(err)
		}

		var partIDs []uint64
		if err := tx.Model(&model.Part{}).Where("project_id = ?", id).Pluck("id", &partIDs).Error; err != nil {
			return err
		}
		if err := deletePartsCascade(tx, partIDs); err != nil {
			return err
		}

		var groupIDs []uint64
		if err := tx.Model(&model.ProjectGroup{}).Where("project_id = ?", id).Pluck("id", &groupIDs).Error; err != nil {
			return err
		}
		if len(groupIDs) > 0 {
			if err := tx.Where("group_id IN ?", groupIDs).Delete(&model.ProjectGroupMember{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("project_id = ?", id).Delete(&model.ProjectGroup{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&model.ProjectMember{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&model.ProjectFollow{}).Error; err != nil {
			return err
		}
		return tx.Delete(&proj).Error
	})
}

func (s *gormProjectStore) ListAll(ctx context.Context, sortBy string) ([]model.Project, error) {
	items := make([]model.Project, 0)
	q := s.db.WithContext(ctx)
	switch sortBy {
	case "creator":
		q = q.Order("created_by ASC, name ASC, id ASC")
	case "activity":
		q = q.Order("CASE WHEN last_contribution_at IS NULL THEN 1 ELSE 0 END ASC, last_contribution_at DESC, id DESC")
	default:
		q = q.Order("name ASC, id ASC")
	}
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormProjectStore) ListFollowed(ctx context.Context, userID uint64) ([]model.Project, error) {
	items := make([]model.Project, 0)
	err := s.db.WithContext(ctx).
		Joins("JOIN project_follows ON project_follows.project_id = projects.id").
		Where("project_follows.user_id = ?", userID).
		Order("projects.name ASC, projects.id ASC").
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *gormProjectStore) FollowedIDSet(ctx context.Context, userID uint64) (map[uint64]bool, error) {
	var ids []uint64
	if err := s.db.WithContext(ctx).
		Model(&model.ProjectFollow{}).
		Where("user_id = ?", userID).
		Pluck("project_id", &ids).Error; err != nil {
		return nil, err
	}
	set := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

func (s *gormProjectStore) Follow(ctx context.Context, userID, projectID uint64) error {
	if _, err := s.FindByID(ctx, projectID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&model.ProjectFollow{UserID: userID, ProjectID: projectID}).Error
}

func (s *gormProjectStore) Unfollow(ctx context.Context, userID, projectID uint64) error {
	return s.db.WithContext(ctx).
		Where("user_id = ? AND project_id = ?", userID, projectID).
		Delete(&model.ProjectFollow{}).Error
}

func (s *gormProjectStore) IsFollowed(ctx context.Context, userID, projectID uint64) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).
		Model(&model.ProjectFollow{}).
		Where("user_id = ? AND project_id = ?", userID, projectID).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *gormProjectStore) TouchContribution(ctx context.Context, projectID uint64) error {
	now := time.Now().UTC()
	return s.db.WithContext(ctx).Model(&model.Project{}).Where("id = ?", projectID).Update("last_contribution_at", &now).Error
}

func (s *gormProjectStore) UpdateGitHubToken(ctx context.Context, projectID uint64, encryptedToken string) error {
	res := s.db.WithContext(ctx).Model(&model.Project{}).Where("id = ?", projectID).Update("github_token_encrypted", encryptedToken)
	if res.Error != nil {
		return translateError(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *gormProjectStore) FindMemberRole(ctx context.Context, projectID, userID uint64) (string, error) {
	var member model.ProjectMember
	err := s.db.WithContext(ctx).
		Where("project_id = ? AND user_id = ?", projectID, userID).
		First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return member.Role, nil
}

type memberAvatarRow struct {
	Username         string `gorm:"column:username"`
	DisplayName      string `gorm:"column:display_name"`
	AvatarURL        string `gorm:"column:avatar_url"`
	Role             string `gorm:"column:role"`
	GitHubExternalID string `gorm:"column:github_external_id"`
	GitHubAvatarURL  string `gorm:"column:github_avatar_url"`
}

func toMemberRecords(rows []memberAvatarRow) []MemberRecord {
	items := make([]MemberRecord, 0, len(rows))
	for _, row := range rows {
		items = append(items, MemberRecord{
			Username:    row.Username,
			DisplayName: row.DisplayName,
			AvatarURL:   model.ResolveAvatarURL(row.AvatarURL, row.GitHubExternalID, row.GitHubAvatarURL),
			Role:        row.Role,
		})
	}
	return items
}

func listProjectMembersWithDB(ctx context.Context, db *gorm.DB, projectID uint64) ([]MemberRecord, error) {
	rows := make([]memberAvatarRow, 0)
	err := db.WithContext(ctx).
		Table("project_members").
		Select("users.username, users.display_name, users.avatar_url, project_members.role, COALESCE(gh.external_id, '') AS github_external_id, COALESCE(gh.external_avatar_url, '') AS github_avatar_url").
		Joins("JOIN users ON users.id = project_members.user_id").
		Joins("LEFT JOIN user_identities AS gh ON gh.user_id = users.id AND gh.provider = ?", "github").
		Where("project_members.project_id = ?", projectID).
		Order("users.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return toMemberRecords(rows), nil
}

func (s *gormProjectStore) ListMembers(ctx context.Context, projectID uint64) ([]MemberRecord, error) {
	return listProjectMembersWithDB(ctx, s.db, projectID)
}

func (s *gormProjectStore) AddMember(ctx context.Context, projectID uint64, username, role string) ([]MemberRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var proj model.Project
		if err := tx.First(&proj, projectID).Error; err != nil {
			return translateError(err)
		}
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Create(&model.ProjectMember{
			ProjectID: projectID,
			UserID:    user.ID,
			Role:      role,
		}).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListMembers(ctx, projectID)
}

func (s *gormProjectStore) UpdateMemberRole(ctx context.Context, projectID uint64, username, role string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		var current model.ProjectMember
		if err := tx.Where("project_id = ? AND user_id = ?", projectID, user.ID).First(&current).Error; err != nil {
			return translateError(err)
		}
		if current.Role == "owner" && role != "owner" {
			var ownerCount int64
			if err := tx.Model(&model.ProjectMember{}).Where("project_id = ? AND role = ?", projectID, "owner").Count(&ownerCount).Error; err != nil {
				return err
			}
			if ownerCount <= 1 {
				return ErrLastOwner
			}
		}
		res := tx.Model(&model.ProjectMember{}).
			Where("project_id = ? AND user_id = ?", projectID, user.ID).
			Update("role", role)
		if res.Error != nil {
			return translateError(res.Error)
		}
		return nil
	})
}

func (s *gormProjectStore) RemoveMember(ctx context.Context, projectID uint64, username string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		var current model.ProjectMember
		err := tx.Where("project_id = ? AND user_id = ?", projectID, user.ID).First(&current).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if current.Role == "owner" {
			var ownerCount int64
			if err := tx.Model(&model.ProjectMember{}).Where("project_id = ? AND role = ?", projectID, "owner").Count(&ownerCount).Error; err != nil {
				return err
			}
			if ownerCount <= 1 {
				return ErrLastOwner
			}
		}
		return tx.Where("project_id = ? AND user_id = ?", projectID, user.ID).Delete(&model.ProjectMember{}).Error
	})
}

func listProjectGroupsWithDB(ctx context.Context, db *gorm.DB, projectID uint64) ([]ProjectGroupRecord, error) {
	var groups []model.ProjectGroup
	if err := db.WithContext(ctx).Where("project_id = ?", projectID).Order("id ASC").Find(&groups).Error; err != nil {
		return nil, err
	}
	records := make([]ProjectGroupRecord, 0, len(groups))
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
		Table("project_group_members").
		Select("project_group_members.group_id, users.username").
		Joins("JOIN users ON users.id = project_group_members.user_id").
		Where("project_group_members.group_id IN ?", groupIDs).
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
		perms := []string(g.Permissions)
		if perms == nil {
			perms = []string{}
		}
		members := byGroup[g.ID]
		if members == nil {
			members = []string{}
		}
		records = append(records, ProjectGroupRecord{
			ID:          g.ID,
			ProjectID:   g.ProjectID,
			Name:        g.Name,
			Permissions: perms,
			Members:     members,
		})
	}
	return records, nil
}

func normalizeStringList(items []string) model.StringSlice {
	out := make(model.StringSlice, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		val := strings.TrimSpace(raw)
		if val == "" || seen[val] {
			continue
		}
		seen[val] = true
		out = append(out, val)
	}
	return out
}

func (s *gormProjectStore) ListGroups(ctx context.Context, projectID uint64) ([]ProjectGroupRecord, error) {
	return listProjectGroupsWithDB(ctx, s.db, projectID)
}

func (s *gormProjectStore) CreateGroup(ctx context.Context, projectID uint64, name string, permissions, members []string) ([]ProjectGroupRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var proj model.Project
		if err := tx.First(&proj, projectID).Error; err != nil {
			return translateError(err)
		}
		group := model.ProjectGroup{
			ProjectID:   projectID,
			Name:        strings.TrimSpace(name),
			Permissions: normalizeStringList(permissions),
		}
		if err := tx.Create(&group).Error; err != nil {
			return translateError(err)
		}
		userIDs, err := resolveMemberUserIDs(tx, members)
		if err != nil {
			return err
		}
		for _, uid := range userIDs {
			if err := tx.Create(&model.ProjectGroupMember{GroupID: group.ID, UserID: uid}).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListGroups(ctx, projectID)
}

func (s *gormProjectStore) UpdateGroup(ctx context.Context, projectID, groupID uint64, name string, permissions, members []string) ([]ProjectGroupRecord, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var group model.ProjectGroup
		if err := tx.Where("id = ? AND project_id = ?", groupID, projectID).First(&group).Error; err != nil {
			return translateError(err)
		}
		group.Name = strings.TrimSpace(name)
		group.Permissions = normalizeStringList(permissions)
		if err := tx.Save(&group).Error; err != nil {
			return translateError(err)
		}
		userIDs, err := resolveMemberUserIDs(tx, members)
		if err != nil {
			return err
		}
		if err := tx.Where("group_id = ?", groupID).Delete(&model.ProjectGroupMember{}).Error; err != nil {
			return err
		}
		for _, uid := range userIDs {
			if err := tx.Create(&model.ProjectGroupMember{GroupID: groupID, UserID: uid}).Error; err != nil {
				return translateError(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListGroups(ctx, projectID)
}

func (s *gormProjectStore) DeleteGroup(ctx context.Context, projectID, groupID uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var group model.ProjectGroup
		if err := tx.Where("id = ? AND project_id = ?", groupID, projectID).First(&group).Error; err != nil {
			return translateError(err)
		}
		if err := tx.Where("group_id = ?", groupID).Delete(&model.ProjectGroupMember{}).Error; err != nil {
			return err
		}
		return tx.Delete(&group).Error
	})
}

func (s *gormProjectStore) UserHasGroupPermission(ctx context.Context, projectID, userID uint64, permission string) (bool, error) {
	var groups []model.ProjectGroup
	err := s.db.WithContext(ctx).
		Joins("JOIN project_group_members ON project_group_members.group_id = project_groups.id").
		Where("project_groups.project_id = ? AND project_group_members.user_id = ?", projectID, userID).
		Find(&groups).Error
	if err != nil {
		return false, err
	}
	for _, g := range groups {
		for _, p := range g.Permissions {
			if p == permission {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *gormProjectStore) ManagedProjectIDs(ctx context.Context, userID uint64) (map[uint64]bool, error) {
	var ids []uint64
	if err := s.db.WithContext(ctx).
		Model(&model.ProjectMember{}).
		Where("user_id = ? AND role IN ?", userID, []string{"owner", "maintainer"}).
		Pluck("project_id", &ids).Error; err != nil {
		return nil, err
	}
	out := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
