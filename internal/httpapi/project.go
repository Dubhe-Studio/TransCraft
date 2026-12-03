package httpapi

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/language"
	"transcraft/internal/model"
	"transcraft/internal/slug"
)

type projectSummaryView struct {
	ID                 uint64 `json:"id"`
	Slug               string `json:"slug"`
	Name               string `json:"name"`
	Namespace          string `json:"namespace"`
	Description        string `json:"description"`
	CreatedBy          string `json:"createdBy"`
	LastContributionAt string `json:"lastContributionAt"`
	Followed           bool   `json:"followed"`
}

type projectDetailView struct {
	projectSummaryView
	FileMask          string `json:"fileMask"`
	TemplatePath      string `json:"templatePath"`
	ReferenceLanguage string `json:"referenceLanguage"`
	Role              string `json:"role"`
	CanManage         bool   `json:"canManage"`
}

func formatOptionalTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func toProjectSummaryView(p *model.Project, followed bool) projectSummaryView {
	return projectSummaryView{
		ID:                 p.ID,
		Slug:               p.Slug,
		Name:               p.Name,
		Namespace:          p.Namespace,
		Description:        p.Description,
		CreatedBy:          p.CreatedBy,
		LastContributionAt: formatOptionalTime(p.LastContributionAt),
		Followed:           followed,
	}
}

func (d *Deps) ListFollowedProjects(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	list, err := d.Projects.ListFollowed(ctx, user.ID)
	if err != nil {
		handleDomainError(c, "查询关注项目列表", err)
		return
	}
	out := make([]projectSummaryView, 0, len(list))
	for i := range list {
		out = append(out, toProjectSummaryView(&list[i], true))
	}
	c.JSON(consts.StatusOK, out)
}

func (d *Deps) ListManageableProjects(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	all, err := d.Projects.ListAll(ctx, "name")
	if err != nil {
		handleDomainError(c, "查询项目列表", err)
		return
	}
	followedSet, err := d.Projects.FollowedIDSet(ctx, user.ID)
	if err != nil {
		handleDomainError(c, "查询关注集合", err)
		return
	}
	isAdmin := d.Access.IsSiteAdmin(user)
	var managedSet map[uint64]bool
	if !isAdmin {
		managedSet, err = d.Projects.ManagedProjectIDs(ctx, user.ID)
		if err != nil {
			handleDomainError(c, "查询可管理项目", err)
			return
		}
	}
	out := make([]projectSummaryView, 0)
	for i := range all {
		if isAdmin || managedSet[all[i].ID] {
			out = append(out, toProjectSummaryView(&all[i], followedSet[all[i].ID]))
		}
	}
	c.JSON(consts.StatusOK, out)
}

func (d *Deps) ListSiteProjects(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	sortBy := c.Query("sort")
	list, err := d.Projects.ListAll(ctx, sortBy)
	if err != nil {
		handleDomainError(c, "查询全部项目", err)
		return
	}
	followedSet, err := d.Projects.FollowedIDSet(ctx, user.ID)
	if err != nil {
		handleDomainError(c, "查询关注集合", err)
		return
	}
	out := make([]projectSummaryView, 0, len(list))
	for i := range list {
		out = append(out, toProjectSummaryView(&list[i], followedSet[list[i].ID]))
	}
	c.JSON(consts.StatusOK, out)
}

type projectInputBody struct {
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	Namespace         string `json:"namespace"`
	Description       string `json:"description"`
	FileMask          string `json:"fileMask"`
	TemplatePath      string `json:"templatePath"`
	ReferenceLanguage string `json:"referenceLanguage"`
}

func validateProjectInput(body *projectInputBody) (string, bool) {
	body.Slug = strings.TrimSpace(body.Slug)
	body.Name = strings.TrimSpace(body.Name)
	body.Namespace = strings.TrimSpace(body.Namespace)
	body.FileMask = strings.TrimSpace(body.FileMask)
	body.TemplatePath = strings.TrimSpace(body.TemplatePath)
	body.ReferenceLanguage = strings.TrimSpace(body.ReferenceLanguage)
	if body.ReferenceLanguage == "" {
		body.ReferenceLanguage = "en_us"
	}
	if body.Name == "" || len(body.Name) > 128 || body.Namespace == "" || len(body.Namespace) > 128 {
		return "项目名称与命名空间不能为空且不超过 128 个字符", false
	}
	if !slug.IsValid(body.Slug) {
		return "地址标识只能包含小写字母、数字、点与连字符，且不超过 60 个字符", false
	}
	if !language.IsValid(body.ReferenceLanguage) {
		return "不支持的参考语言代码", false
	}
	if len(body.FileMask) > 512 || len(body.TemplatePath) > 512 {
		return "文件掩码或模板路径不能超过 512 个字符", false
	}
	return "", true
}

func (d *Deps) CreateProject(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body projectInputBody
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if msg, valid := validateProjectInput(&body); !valid {
		respondError(c, consts.StatusBadRequest, msg)
		return
	}

	proj := &model.Project{
		Slug:              body.Slug,
		Name:              body.Name,
		Namespace:         body.Namespace,
		Description:       body.Description,
		FileMask:          body.FileMask,
		TemplatePath:      body.TemplatePath,
		ReferenceLanguage: body.ReferenceLanguage,
		CreatedBy:         user.Username,
	}
	if err := d.Projects.Create(ctx, proj, user.ID); err != nil {
		handleDomainError(c, "创建项目", err)
		return
	}
	c.JSON(consts.StatusOK, projectDetailView{
		projectSummaryView: toProjectSummaryView(proj, true),
		FileMask:           proj.FileMask,
		TemplatePath:       proj.TemplatePath,
		ReferenceLanguage:  proj.ReferenceLanguage,
		Role:               "owner",
		CanManage:          true,
	})
}

func (d *Deps) ProjectDetail(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	proj, err := d.Projects.FindByKey(ctx, pathParam(c, "id"))
	if err != nil {
		handleDomainError(c, "查询项目详情", err)
		return
	}
	followed, err := d.Projects.IsFollowed(ctx, user.ID, proj.ID)
	if err != nil {
		handleDomainError(c, "查询项目关注状态", err)
		return
	}
	role, err := d.Access.EffectiveProjectRole(ctx, user, proj.ID)
	if err != nil {
		handleDomainError(c, "计算项目成员角色", err)
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, proj.ID)
	if err != nil {
		handleDomainError(c, "校验项目管理权限", err)
		return
	}
	c.JSON(consts.StatusOK, projectDetailView{
		projectSummaryView: toProjectSummaryView(proj, followed),
		FileMask:           proj.FileMask,
		TemplatePath:       proj.TemplatePath,
		ReferenceLanguage:  proj.ReferenceLanguage,
		Role:               role,
		CanManage:          canManage,
	})
}

func (d *Deps) UpdateProject(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	proj, err := d.Projects.FindByID(ctx, projectID)
	if err != nil {
		handleDomainError(c, "读取待更新项目", err)
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, proj.ID)
	if err != nil {
		handleDomainError(c, "校验项目管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有修改项目配置权限")
		return
	}

	var body projectInputBody
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if msg, valid := validateProjectInput(&body); !valid {
		respondError(c, consts.StatusBadRequest, msg)
		return
	}

	proj.Slug = body.Slug
	proj.Name = body.Name
	proj.Namespace = body.Namespace
	proj.Description = body.Description
	proj.FileMask = body.FileMask
	proj.TemplatePath = body.TemplatePath
	proj.ReferenceLanguage = body.ReferenceLanguage
	if err := d.Projects.Update(ctx, proj); err != nil {
		handleDomainError(c, "保存项目配置", err)
		return
	}
	followed, fErr := d.Projects.IsFollowed(ctx, user.ID, proj.ID)
	if fErr != nil {
		log.Printf("[httpapi] 查询项目 %d 关注状态失败: %v", proj.ID, fErr)
	}
	role, rErr := d.Access.EffectiveProjectRole(ctx, user, proj.ID)
	if rErr != nil {
		log.Printf("[httpapi] 查询项目 %d 成员角色失败: %v", proj.ID, rErr)
	}
	c.JSON(consts.StatusOK, projectDetailView{
		projectSummaryView: toProjectSummaryView(proj, followed),
		FileMask:           proj.FileMask,
		TemplatePath:       proj.TemplatePath,
		ReferenceLanguage:  proj.ReferenceLanguage,
		Role:               role,
		CanManage:          true,
	})
}

func (d *Deps) DeleteProject(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if _, err := d.Projects.FindByID(ctx, projectID); err != nil {
		handleDomainError(c, "检查待删除项目", err)
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验删除项目权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有删除项目权限")
		return
	}
	if err := d.Projects.Delete(ctx, projectID); err != nil {
		handleDomainError(c, "删除项目", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) FollowProject(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if err := d.Projects.Follow(ctx, user.ID, projectID); err != nil {
		handleDomainError(c, "关注项目", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) UnfollowProject(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if err := d.Projects.Unfollow(ctx, user.ID, projectID); err != nil {
		handleDomainError(c, "取消关注项目", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ListProjectMembers(ctx context.Context, c *app.RequestContext) {
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if _, err := d.Projects.FindByID(ctx, projectID); err != nil {
		handleDomainError(c, "查询项目成员", err)
		return
	}
	items, err := d.Projects.ListMembers(ctx, projectID)
	if err != nil {
		handleDomainError(c, "读取项目成员列表", err)
		return
	}
	c.JSON(consts.StatusOK, items)
}

func validProjectRole(role string) bool {
	return role == "owner" || role == "maintainer" || role == "translator"
}

func (d *Deps) isProjectOwnerOrSiteAdmin(ctx context.Context, user *model.User, projectID uint64) (bool, error) {
	if d.Access.IsSiteAdmin(user) {
		return true, nil
	}
	role, err := d.Projects.FindMemberRole(ctx, projectID, user.ID)
	if err != nil {
		return false, err
	}
	return role == "owner", nil
}

func (d *Deps) AddProjectMember(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验成员管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理成员权限")
		return
	}
	var body struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil || !validProjectRole(body.Role) || strings.TrimSpace(body.Username) == "" {
		respondError(c, consts.StatusBadRequest, "用户名或项目角色取值不合法")
		return
	}
	if body.Role == "owner" {
		canOwner, oErr := d.isProjectOwnerOrSiteAdmin(ctx, user, projectID)
		if oErr != nil {
			handleDomainError(c, "校验项目所有者权限", oErr)
			return
		}
		if !canOwner {
			respondError(c, consts.StatusForbidden, "仅站点管理员或项目所有者可授予所有者角色")
			return
		}
	}
	items, err := d.Projects.AddMember(ctx, projectID, strings.TrimSpace(body.Username), body.Role)
	if err != nil {
		handleDomainError(c, "添加项目成员", err)
		return
	}
	c.JSON(consts.StatusOK, items)
}

func (d *Deps) UpdateProjectMemberRole(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验成员管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理成员权限")
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil || !validProjectRole(body.Role) {
		respondError(c, consts.StatusBadRequest, "项目角色取值不合法")
		return
	}
	targetName := pathParam(c, "username")
	targetUser, uErr := d.Users.FindByUsername(ctx, targetName)
	if uErr != nil {
		handleDomainError(c, "读取目标成员信息", uErr)
		return
	}
	curTargetRole, rErr := d.Projects.FindMemberRole(ctx, projectID, targetUser.ID)
	if rErr != nil {
		handleDomainError(c, "读取成员原角色", rErr)
		return
	}
	if body.Role == "owner" || curTargetRole == "owner" {
		canOwner, oErr := d.isProjectOwnerOrSiteAdmin(ctx, user, projectID)
		if oErr != nil {
			handleDomainError(c, "校验项目所有者权限", oErr)
			return
		}
		if !canOwner {
			respondError(c, consts.StatusForbidden, "仅站点管理员或项目所有者可调整所有者角色")
			return
		}
	}
	if err := d.Projects.UpdateMemberRole(ctx, projectID, targetName, body.Role); err != nil {
		handleDomainError(c, "更新项目成员角色", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) RemoveProjectMember(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验成员管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理成员权限")
		return
	}
	targetName := pathParam(c, "username")
	targetUser, uErr := d.Users.FindByUsername(ctx, targetName)
	if uErr != nil {
		handleDomainError(c, "读取目标成员信息", uErr)
		return
	}
	curTargetRole, rErr := d.Projects.FindMemberRole(ctx, projectID, targetUser.ID)
	if rErr != nil {
		handleDomainError(c, "读取成员原角色", rErr)
		return
	}
	if curTargetRole == "owner" {
		canOwner, oErr := d.isProjectOwnerOrSiteAdmin(ctx, user, projectID)
		if oErr != nil {
			handleDomainError(c, "校验项目所有者权限", oErr)
			return
		}
		if !canOwner {
			respondError(c, consts.StatusForbidden, "仅站点管理员或项目所有者可移除所有者")
			return
		}
	}
	if err := d.Projects.RemoveMember(ctx, projectID, targetName); err != nil {
		handleDomainError(c, "移除项目成员", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ListProjectGroups(ctx context.Context, c *app.RequestContext) {
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if _, err := d.Projects.FindByID(ctx, projectID); err != nil {
		handleDomainError(c, "检查项目是否存在", err)
		return
	}
	groups, err := d.Projects.ListGroups(ctx, projectID)
	if err != nil {
		handleDomainError(c, "查询项目用户组", err)
		return
	}
	c.JSON(consts.StatusOK, groups)
}

func (d *Deps) CreateProjectGroup(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验用户组管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理用户组权限")
		return
	}
	var body struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
		Members     []string `json:"members"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "用户组字段格式错误")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 128 || body.Permissions == nil || body.Members == nil {
		respondError(c, consts.StatusBadRequest, "用户组字段不完整（名称需 1-128 个字符）")
		return
	}
	groups, err := d.Projects.CreateGroup(ctx, projectID, name, body.Permissions, body.Members)
	if err != nil {
		handleDomainError(c, "创建项目用户组", err)
		return
	}
	c.JSON(consts.StatusOK, groups)
}

func (d *Deps) UpdateProjectGroup(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	groupID, gErr := strconv.ParseUint(c.Param("groupId"), 10, 64)
	if err != nil || projectID == 0 || gErr != nil || groupID == 0 {
		respondError(c, consts.StatusBadRequest, "项目或用户组编号不合法")
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验用户组管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理用户组权限")
		return
	}
	var body struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
		Members     []string `json:"members"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "用户组字段格式错误")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 128 || body.Permissions == nil || body.Members == nil {
		respondError(c, consts.StatusBadRequest, "用户组字段不完整（名称需 1-128 个字符）")
		return
	}
	groups, err := d.Projects.UpdateGroup(ctx, projectID, groupID, name, body.Permissions, body.Members)
	if err != nil {
		handleDomainError(c, "更新项目用户组", err)
		return
	}
	c.JSON(consts.StatusOK, groups)
}

func (d *Deps) DeleteProjectGroup(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	groupID, gErr := strconv.ParseUint(c.Param("groupId"), 10, 64)
	if err != nil || projectID == 0 || gErr != nil || groupID == 0 {
		respondError(c, consts.StatusBadRequest, "项目或用户组编号不合法")
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, projectID)
	if err != nil {
		handleDomainError(c, "校验用户组管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理用户组权限")
		return
	}
	if err := d.Projects.DeleteGroup(ctx, projectID, groupID); err != nil {
		handleDomainError(c, "删除项目用户组", err)
		return
	}
	c.Status(consts.StatusNoContent)
}
