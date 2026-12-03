// Package access 聚合站点、项目、用户组、部件与语言四级权限判定规则。
package access

import (
	"context"

	"transcraft/internal/model"
	"transcraft/internal/store"
)

// Checker 统一裁决用户在项目、部件及具体语言维度下的管理与批准权限。
type Checker interface {
	// IsSiteAdmin 判断用户是否拥有全站级管理身份（admin 或 owner）。
	IsSiteAdmin(user *model.User) bool
	// CanManageProject 判断用户是否可修改指定项目配置、成员及用户组。
	CanManageProject(ctx context.Context, user *model.User, projectID uint64) (bool, error)
	// CanManagePart 判断用户是否可修改指定部件配置、语言列表与成员。
	CanManagePart(ctx context.Context, user *model.User, part *model.Part) (bool, error)
	// CanApprove 判断用户是否可批准、覆盖或采纳指定部件在目标语言下的译文。
	CanApprove(ctx context.Context, user *model.User, part *model.Part, langCode string) (bool, error)
	// EffectiveProjectRole 返回用户在项目中的有效展示角色，无显式成员记录时站点管理员为 owner，其余为 translator。
	EffectiveProjectRole(ctx context.Context, user *model.User, projectID uint64) (string, error)
}

type roleChecker struct {
	projects store.ProjectStore
	parts    store.PartStore
}

// NewChecker 构造基于项目仓储与部件仓储的四级权限裁决器。
func NewChecker(projects store.ProjectStore, parts store.PartStore) Checker {
	return &roleChecker{projects: projects, parts: parts}
}

func (c *roleChecker) IsSiteAdmin(user *model.User) bool {
	if user == nil {
		return false
	}
	return user.Role == "admin" || user.Role == "owner"
}

func (c *roleChecker) EffectiveProjectRole(ctx context.Context, user *model.User, projectID uint64) (string, error) {
	if user == nil {
		return "translator", nil
	}
	role, err := c.projects.FindMemberRole(ctx, projectID, user.ID)
	if err != nil {
		return "", err
	}
	if role != "" {
		return role, nil
	}
	if c.IsSiteAdmin(user) {
		return "owner", nil
	}
	return "translator", nil
}

func (c *roleChecker) CanManageProject(ctx context.Context, user *model.User, projectID uint64) (bool, error) {
	if user == nil {
		return false, nil
	}
	if c.IsSiteAdmin(user) {
		return true, nil
	}
	role, err := c.projects.FindMemberRole(ctx, projectID, user.ID)
	if err != nil {
		return false, err
	}
	return role == "owner" || role == "maintainer", nil
}

func (c *roleChecker) CanManagePart(ctx context.Context, user *model.User, part *model.Part) (bool, error) {
	if user == nil || part == nil {
		return false, nil
	}
	projManage, err := c.CanManageProject(ctx, user, part.ProjectID)
	if err != nil || projManage {
		return projManage, err
	}
	partRole, err := c.parts.FindPartMemberRole(ctx, part.ID, user.ID)
	if err != nil {
		return false, err
	}
	return partRole == "maintainer", nil
}

func (c *roleChecker) CanApprove(ctx context.Context, user *model.User, part *model.Part, langCode string) (bool, error) {
	if user == nil || part == nil {
		return false, nil
	}
	partManage, err := c.CanManagePart(ctx, user, part)
	if err != nil || partManage {
		return partManage, err
	}
	groupApprove, err := c.projects.UserHasGroupPermission(ctx, part.ProjectID, user.ID, "approve")
	if err != nil || groupApprove {
		return groupApprove, err
	}
	if langCode != "" {
		langRole, err := c.parts.FindLanguageMemberRole(ctx, part.ID, langCode, user.ID)
		if err != nil {
			return false, err
		}
		if langRole == "proofreader" {
			return true, nil
		}
	}
	return false, nil
}
