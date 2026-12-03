package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"transcraft/internal/model"
)

type gormMigrationTaskStore struct {
	db *gorm.DB
}

// NewMigrationTaskStore 构造基于 GORM 的 Weblate 迁移任务仓储实现。
func NewMigrationTaskStore(db *gorm.DB) MigrationTaskStore {
	return &gormMigrationTaskStore{db: db}
}

func (s *gormMigrationTaskStore) Create(ctx context.Context, task *model.MigrationTask) error {
	return s.db.WithContext(ctx).Create(task).Error
}

func (s *gormMigrationTaskStore) Save(ctx context.Context, task *model.MigrationTask) error {
	return s.db.WithContext(ctx).Save(task).Error
}

func (s *gormMigrationTaskStore) FindByID(ctx context.Context, id string) (*model.MigrationTask, error) {
	var task model.MigrationTask
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&task).Error; err != nil {
		return nil, translateError(err)
	}
	return &task, nil
}

func (s *gormMigrationTaskStore) Latest(ctx context.Context) (*model.MigrationTask, error) {
	var task model.MigrationTask
	err := s.db.WithContext(ctx).Order("created_at DESC, started_at DESC").First(&task).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &task, nil
}

func (s *gormMigrationTaskStore) MarkStaleRunningFailed(ctx context.Context) error {
	now := time.Now().UTC()
	return s.db.WithContext(ctx).
		Model(&model.MigrationTask{}).
		Where("status = ?", "running").
		Updates(map[string]any{
			"status":      "failed",
			"finished_at": &now,
		}).Error
}
