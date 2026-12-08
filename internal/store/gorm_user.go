package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"transcraft/internal/model"
)

type gormUserStore struct {
	db *gorm.DB
}

// NewUserStore 构造基于 GORM 的用户仓储实现。
func NewUserStore(db *gorm.DB) UserStore {
	return &gormUserStore{db: db}
}

func isDuplicateError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}

func translateError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if isDuplicateError(err) {
		return ErrConflict
	}
	return err
}

func (s *gormUserStore) Count(ctx context.Context) (int64, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (s *gormUserStore) Create(ctx context.Context, user *model.User) error {
	return s.CreateWithInvite(ctx, user, "", false)
}

func createUserWithInviteTx(tx *gorm.DB, user *model.User, inviteCode string, requireInvite bool) error {
	var total int64
	if err := tx.Model(&model.User{}).Count(&total).Error; err != nil {
		return err
	}
	if total == 0 {
		user.Role = "owner"
	} else if user.Role == "" {
		user.Role = "user"
	}

	// 首个注册用户不受邀请码开关限制，保证全新部署可完成初始化
	if requireInvite && total > 0 {
		code := strings.TrimSpace(inviteCode)
		if code == "" {
			return ErrInvalidInvite
		}
		now := time.Now().UTC()
		res := tx.Model(&model.InviteCode{}).
			Where("code = ? AND used_by = ''", code).
			Updates(map[string]any{
				"used_by": user.Username,
				"used_at": &now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrInvalidInvite
		}
	}

	if err := tx.Create(user).Error; err != nil {
		return translateError(err)
	}
	return nil
}

func (s *gormUserStore) CreateWithIdentity(ctx context.Context, user *model.User, identity *model.UserIdentity) error {
	return s.CreateWithIdentityAndInvite(ctx, user, identity, "", false)
}

func (s *gormUserStore) CreateWithIdentityAndInvite(ctx context.Context, user *model.User, identity *model.UserIdentity, inviteCode string, requireInvite bool) error {
	if user.SecondaryLanguages == nil {
		user.SecondaryLanguages = model.StringSlice{}
	}
	if user.PrimaryLanguage == "" {
		user.PrimaryLanguage = "zh_cn"
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := createUserWithInviteTx(tx, user, inviteCode, requireInvite); err != nil {
			return err
		}
		identity.UserID = user.ID
		if err := tx.Create(identity).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
}

func (s *gormUserStore) CreateWithInvite(ctx context.Context, user *model.User, inviteCode string, requireInvite bool) error {
	if user.SecondaryLanguages == nil {
		user.SecondaryLanguages = model.StringSlice{}
	}
	if user.PrimaryLanguage == "" {
		user.PrimaryLanguage = "zh_cn"
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return createUserWithInviteTx(tx, user, inviteCode, requireInvite)
	})
}

func (s *gormUserStore) FindByID(ctx context.Context, id uint64) (*model.User, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, id).Error; err != nil {
		return nil, translateError(err)
	}
	return &user, nil
}

func (s *gormUserStore) FindByUsername(ctx context.Context, username string) (*model.User, error) {
	var user model.User
	if err := s.db.WithContext(ctx).Where("username = ?", username).First(&user).Error; err != nil {
		return nil, translateError(err)
	}
	return &user, nil
}

func (s *gormUserStore) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	var user model.User
	if err := s.db.WithContext(ctx).Where("email = ?", email).First(&user).Error; err != nil {
		return nil, translateError(err)
	}
	return &user, nil
}

func (s *gormUserStore) FindByAccount(ctx context.Context, account string) (*model.User, error) {
	var user model.User
	err := s.db.WithContext(ctx).
		Where("username = ? OR email = ?", account, strings.ToLower(account)).
		First(&user).Error
	if err != nil {
		return nil, translateError(err)
	}
	return &user, nil
}

func (s *gormUserStore) FindByIdentity(ctx context.Context, provider, externalID string) (*model.User, error) {
	var identity model.UserIdentity
	err := s.db.WithContext(ctx).
		Where("provider = ? AND external_id = ?", provider, externalID).
		First(&identity).Error
	if err != nil {
		return nil, translateError(err)
	}
	return s.FindByID(ctx, identity.UserID)
}

func (s *gormUserStore) FindIdentityByUser(ctx context.Context, userID uint64, provider string) (*model.UserIdentity, error) {
	var identity model.UserIdentity
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider).
		First(&identity).Error
	if err != nil {
		return nil, translateError(err)
	}
	return &identity, nil
}

func (s *gormUserStore) ListIdentitiesByProvider(ctx context.Context, provider string) ([]model.UserIdentity, error) {
	identities := make([]model.UserIdentity, 0)
	if err := s.db.WithContext(ctx).Where("provider = ?", provider).Find(&identities).Error; err != nil {
		return nil, err
	}
	return identities, nil
}

func (s *gormUserStore) ListIdentitiesByUserIDs(ctx context.Context, userIDs []uint64, provider string) ([]model.UserIdentity, error) {
	if len(userIDs) == 0 {
		return []model.UserIdentity{}, nil
	}
	identities := make([]model.UserIdentity, 0, len(userIDs))
	if err := s.db.WithContext(ctx).Where("provider = ? AND user_id IN ?", provider, userIDs).Find(&identities).Error; err != nil {
		return nil, err
	}
	return identities, nil
}

func (s *gormUserStore) LinkIdentity(ctx context.Context, identity *model.UserIdentity) error {
	if err := s.db.WithContext(ctx).Create(identity).Error; err != nil {
		return translateError(err)
	}
	return nil
}

func (s *gormUserStore) UpdateIdentity(ctx context.Context, userID uint64, provider, externalLogin, externalAvatarURL string) error {
	res := s.db.WithContext(ctx).
		Model(&model.UserIdentity{}).
		Where("user_id = ? AND provider = ?", userID, provider).
		Updates(map[string]any{
			"external_login":      externalLogin,
			"external_avatar_url": externalAvatarURL,
		})
	if res.Error != nil {
		return translateError(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *gormUserStore) UnlinkIdentity(ctx context.Context, userID uint64, provider string) error {
	res := s.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider).
		Delete(&model.UserIdentity{})
	if res.Error != nil {
		return translateError(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *gormUserStore) UpdateProfile(ctx context.Context, userID uint64, patch ProfilePatch) (*model.User, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, userID).Error; err != nil {
		return nil, translateError(err)
	}
	secondary := patch.SecondaryLanguages
	if secondary == nil {
		secondary = []string{}
	}
	user.DisplayName = patch.DisplayName
	user.AvatarURL = patch.AvatarURL
	user.PrimaryLanguage = patch.PrimaryLanguage
	user.SecondaryLanguages = model.StringSlice(secondary)
	if err := s.db.WithContext(ctx).Save(&user).Error; err != nil {
		return nil, translateError(err)
	}
	return &user, nil
}

func (s *gormUserStore) UpdateEmailAndPassword(ctx context.Context, userID uint64, email, passwordHash string) (*model.User, error) {
	var updated model.User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&updated, userID).Error; err != nil {
			return translateError(err)
		}
		if passwordHash != "" && updated.PasswordHash != "" {
			return ErrPasswordAlreadySet
		}
		updates := map[string]any{
			"email": strings.ToLower(strings.TrimSpace(email)),
		}
		if passwordHash != "" {
			updates["password_hash"] = passwordHash
		}
		if err := tx.Model(&updated).Updates(updates).Error; err != nil {
			return translateError(err)
		}
		if err := tx.First(&updated, userID).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (s *gormUserStore) UpdatePasswordHash(ctx context.Context, userID uint64, passwordHash string) error {
	res := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Update("password_hash", passwordHash)
	if res.Error != nil {
		return translateError(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func isActiveOwner(user *model.User) bool {
	return user.Role == "owner" && !user.Disabled && user.ArchivedAt == nil
}

func countActiveOwnersLocked(tx *gorm.DB) (int64, error) {
	// MySQL 与 PostgreSQL 下对活跃 owner 行加行锁，防止并发降级、禁用或归档导致失去最后一名活跃所有者
	q := tx.Model(&model.User{}).Where("role = ? AND disabled = ? AND archived_at IS NULL", "owner", false)
	if tx.Dialector.Name() != "sqlite" {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var owners []model.User
	if err := q.Select("id").Find(&owners).Error; err != nil {
		return 0, err
	}
	return int64(len(owners)), nil
}

func (s *gormUserStore) UpdateRole(ctx context.Context, username, role string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		if isActiveOwner(&user) && role != "owner" {
			activeCount, err := countActiveOwnersLocked(tx)
			if err != nil {
				return err
			}
			if activeCount <= 1 {
				return ErrLastOwner
			}
		}
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Update("role", role).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
}

func (s *gormUserStore) SetDisabled(ctx context.Context, username string, disabled bool) (*model.User, error) {
	var updated model.User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		if isActiveOwner(&user) && disabled {
			activeCount, err := countActiveOwnersLocked(tx)
			if err != nil {
				return err
			}
			if activeCount <= 1 {
				return ErrLastOwner
			}
		}
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Update("disabled", disabled).Error; err != nil {
			return translateError(err)
		}
		if err := tx.First(&updated, user.ID).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (s *gormUserStore) SetArchived(ctx context.Context, username string, archived bool) (*model.User, error) {
	var updated model.User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Where("username = ?", username).First(&user).Error; err != nil {
			return translateError(err)
		}
		if isActiveOwner(&user) && archived {
			activeCount, err := countActiveOwnersLocked(tx)
			if err != nil {
				return err
			}
			if activeCount <= 1 {
				return ErrLastOwner
			}
		}
		var archivedAt *time.Time
		if archived {
			now := time.Now().UTC()
			archivedAt = &now
		}
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Update("archived_at", archivedAt).Error; err != nil {
			return translateError(err)
		}
		if err := tx.First(&updated, user.ID).Error; err != nil {
			return translateError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func escapeLikePattern(raw string) string {
	replacer := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return replacer.Replace(raw)
}

func (s *gormUserStore) ListAll(ctx context.Context) ([]model.User, error) {
	users := make([]model.User, 0)
	if err := s.db.WithContext(ctx).Order("id ASC").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

func (s *gormUserStore) Search(ctx context.Context, keyword string) ([]model.User, error) {
	users := make([]model.User, 0)
	q := s.db.WithContext(ctx).Where("archived_at IS NULL AND disabled = ?", false)
	trimmed := strings.TrimSpace(keyword)
	if trimmed != "" {
		like := fmt.Sprintf("%%%s%%", escapeLikePattern(strings.ToLower(trimmed)))
		q = q.Where("(LOWER(username) LIKE ? ESCAPE '!' OR LOWER(display_name) LIKE ? ESCAPE '!')", like, like)
	}
	if err := q.Order("id ASC").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}
