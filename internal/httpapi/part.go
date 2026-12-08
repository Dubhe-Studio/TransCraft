package httpapi

import (
	"context"
	"strconv"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/language"
	"transcraft/internal/model"
	"transcraft/internal/slug"
	"transcraft/internal/vcs"
)

type partView struct {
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
}

type partDetailView struct {
	partView
	ProjectName       string `json:"projectName"`
	ReferenceLanguage string `json:"referenceLanguage"`
	CanManage         bool   `json:"canManage"`
	CanApprove        bool   `json:"canApprove"`
}

func toPartView(p *model.Part) partView {
	return partView{
		ID:           p.ID,
		ProjectID:    p.ProjectID,
		Slug:         p.Slug,
		Name:         p.Name,
		Namespace:    p.Namespace,
		RepoURL:      p.RepoURL,
		Branch:       p.Branch,
		PushMode:     p.PushMode,
		PRForkMode:   p.PRForkMode,
		ForkOwner:    p.ForkOwner,
		ForkBranch:   p.ForkBranch,
		FileMask:     p.FileMask,
		TemplatePath: p.TemplatePath,
	}
}

type partInputBody struct {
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
}

func validatePartInput(body *partInputBody, allowLocalRepo bool) (string, bool) {
	body.Slug = strings.TrimSpace(body.Slug)
	body.Name = strings.TrimSpace(body.Name)
	body.Namespace = strings.TrimSpace(body.Namespace)
	body.RepoURL = strings.TrimSpace(body.RepoURL)
	body.Branch = strings.TrimSpace(body.Branch)
	body.ForkBranch = strings.TrimSpace(body.ForkBranch)
	body.FileMask = strings.TrimSpace(body.FileMask)
	body.TemplatePath = strings.TrimSpace(body.TemplatePath)
	if body.Branch == "" {
		body.Branch = "main"
	}
	if body.Name == "" || len(body.Name) > 128 || body.Namespace == "" || len(body.Namespace) > 128 {
		return "部件名称与命名空间不能为空且不超过 128 个字符", false
	}
	if !slug.IsValid(body.Slug) {
		return "地址标识只能包含小写字母、数字、点与连字符，且不超过 60 个字符", false
	}
	if body.RepoURL == "" || len(body.RepoURL) > 512 {
		return "仓库地址不能为空且不超过 512 个字符", false
	}
	if _, err := vcs.ValidateRepoURL(body.RepoURL, allowLocalRepo); err != nil {
		return err.Error(), false
	}
	if _, err := vcs.ValidateBranchName(body.Branch); err != nil {
		return err.Error(), false
	}
	pushMode, err := vcs.NormalizePushMode(body.PushMode)
	if err != nil {
		return err.Error(), false
	}
	body.PushMode = pushMode
	prForkMode, err := vcs.NormalizePRForkMode(body.PRForkMode)
	if err != nil {
		return err.Error(), false
	}
	body.PRForkMode = prForkMode
	forkOwner, err := vcs.NormalizeForkOwner(body.ForkOwner)
	if err != nil {
		return err.Error(), false
	}
	body.ForkOwner = forkOwner
	if body.ForkBranch != "" {
		if _, err := vcs.ValidateBranchName(body.ForkBranch); err != nil {
			return err.Error(), false
		}
		if body.PushMode == vcs.PushModePR && body.PRForkMode == vcs.PRForkModeSameRepo && body.ForkBranch == body.Branch {
			return "同仓库 PR 模式下，目标 PR 分支不能与基础分支相同", false
		}
	}
	if len(body.Branch) > 128 || len(body.ForkBranch) > 128 || len(body.FileMask) > 512 || len(body.TemplatePath) > 512 {
		return "VCS 或路径字段超出允许长度", false
	}
	return "", true
}

func (d *Deps) allowLocalRepo() bool {
	return d.VCS != nil && d.VCS.AllowLocalRepo()
}

func (d *Deps) CreatePart(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	var body partInputBody
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if body.ProjectID == 0 {
		respondError(c, consts.StatusBadRequest, "所属项目编号不能为空")
		return
	}
	if msg, valid := validatePartInput(&body, d.allowLocalRepo()); !valid {
		respondError(c, consts.StatusBadRequest, msg)
		return
	}
	proj, err := d.Projects.FindByID(ctx, body.ProjectID)
	if err != nil {
		handleDomainError(c, "校验所属项目", err)
		return
	}
	canManage, err := d.Access.CanManageProject(ctx, user, proj.ID)
	if err != nil {
		handleDomainError(c, "校验添加部件权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有在当前项目下创建部件的权限")
		return
	}

	part := &model.Part{
		ProjectID:    proj.ID,
		Slug:         body.Slug,
		Name:         body.Name,
		Namespace:    body.Namespace,
		RepoURL:      body.RepoURL,
		Branch:       body.Branch,
		PushMode:     body.PushMode,
		PRForkMode:   body.PRForkMode,
		ForkOwner:    body.ForkOwner,
		ForkBranch:   body.ForkBranch,
		FileMask:     body.FileMask,
		TemplatePath: body.TemplatePath,
	}
	if err := d.Parts.Create(ctx, part, proj.ReferenceLanguage); err != nil {
		handleDomainError(c, "创建部件", err)
		return
	}
	c.JSON(consts.StatusOK, toPartView(part))
}

func (d *Deps) buildPartDetailResponse(ctx context.Context, c *app.RequestContext, user *model.User, part *model.Part, lang string) {
	proj, err := d.Projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		handleDomainError(c, "读取部件所属项目", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	canApprove, err := d.Access.CanApprove(ctx, user, part, lang)
	if err != nil {
		handleDomainError(c, "校验部件批准权限", err)
		return
	}
	c.JSON(consts.StatusOK, partDetailView{
		partView:          toPartView(part),
		ProjectName:       proj.Name,
		ReferenceLanguage: proj.ReferenceLanguage,
		CanManage:         canManage,
		CanApprove:        canApprove,
	})
}

func (d *Deps) PartDetail(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取部件详情", err)
		return
	}
	d.buildPartDetailResponse(ctx, c, user, part, c.Query("lang"))
}

func (d *Deps) PartDetailBySlug(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	part, err := d.Parts.FindBySlugs(ctx, pathParam(c, "id"), pathParam(c, "partSlug"))
	if err != nil {
		handleDomainError(c, "按地址标识查询部件", err)
		return
	}
	d.buildPartDetailResponse(ctx, c, user, part, c.Query("lang"))
}

func (d *Deps) UpdatePart(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取待修改部件", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有修改部件配置权限")
		return
	}
	var body partInputBody
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	if msg, valid := validatePartInput(&body, d.allowLocalRepo()); !valid {
		respondError(c, consts.StatusBadRequest, msg)
		return
	}

	part.Slug = body.Slug
	part.Name = body.Name
	part.Namespace = body.Namespace
	part.RepoURL = body.RepoURL
	part.Branch = body.Branch
	part.PushMode = body.PushMode
	part.PRForkMode = body.PRForkMode
	part.ForkOwner = body.ForkOwner
	part.ForkBranch = body.ForkBranch
	part.FileMask = body.FileMask
	part.TemplatePath = body.TemplatePath
	if err := d.Parts.Update(ctx, part); err != nil {
		handleDomainError(c, "保存部件配置", err)
		return
	}
	c.JSON(consts.StatusOK, toPartView(part))
}

func (d *Deps) DeletePart(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查待删除部件", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有删除部件权限")
		return
	}
	if err := d.Parts.Delete(ctx, partID); err != nil {
		handleDomainError(c, "删除部件", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func validPartRole(role string) bool {
	return role == "maintainer" || role == "translator"
}

func validLanguageRole(role string) bool {
	return role == "proofreader" || role == "translator"
}

func (d *Deps) AddPartLanguage(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取部件信息", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理部件语言列表权限")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := c.BindJSON(&body); err != nil || !language.IsValid(body.Code) {
		respondError(c, consts.StatusBadRequest, "语言代码不存在")
		return
	}
	if err := d.Parts.AddLanguage(ctx, partID, body.Code); err != nil {
		handleDomainError(c, "添加部件语言", err)
		return
	}
	d.PartLanguageProgress(ctx, c)
}

func (d *Deps) RemovePartLanguage(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "读取部件信息", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件管理权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理部件语言列表权限")
		return
	}
	proj, err := d.Projects.FindByID(ctx, part.ProjectID)
	if err != nil {
		handleDomainError(c, "读取项目参考语言", err)
		return
	}
	code := pathParam(c, "code")
	if code == proj.ReferenceLanguage {
		respondError(c, consts.StatusBadRequest, "不能移除项目的参考语言")
		return
	}
	if err := d.Parts.RemoveLanguage(ctx, partID, code); err != nil {
		handleDomainError(c, "移除部件语言", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ListPartMembers(ctx context.Context, c *app.RequestContext) {
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	if _, err := d.Parts.FindByID(ctx, partID); err != nil {
		handleDomainError(c, "读取部件成员", err)
		return
	}
	members, err := d.Parts.ListPartMembers(ctx, partID)
	if err != nil {
		handleDomainError(c, "查询部件成员列表", err)
		return
	}
	c.JSON(consts.StatusOK, members)
}

func (d *Deps) AddPartMember(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件成员权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理部件成员权限")
		return
	}
	var body struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil || !validPartRole(body.Role) || strings.TrimSpace(body.Username) == "" {
		respondError(c, consts.StatusBadRequest, "部件成员角色只能是 maintainer 或 translator")
		return
	}
	list, err := d.Parts.AddPartMember(ctx, partID, strings.TrimSpace(body.Username), body.Role)
	if err != nil {
		handleDomainError(c, "添加部件成员", err)
		return
	}
	c.JSON(consts.StatusOK, list)
}

func (d *Deps) UpdatePartMemberRole(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件成员权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理部件成员权限")
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil || !validPartRole(body.Role) {
		respondError(c, consts.StatusBadRequest, "部件成员角色只能是 maintainer 或 translator")
		return
	}
	if err := d.Parts.UpdatePartMemberRole(ctx, partID, pathParam(c, "username"), body.Role); err != nil {
		handleDomainError(c, "更新部件成员角色", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) RemovePartMember(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验部件成员权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理部件成员权限")
		return
	}
	if err := d.Parts.RemovePartMember(ctx, partID, pathParam(c, "username")); err != nil {
		handleDomainError(c, "移除部件成员", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ListLanguageMembers(ctx context.Context, c *app.RequestContext) {
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	if _, err := d.Parts.FindByID(ctx, partID); err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	list, err := d.Parts.ListLanguageMembers(ctx, partID, pathParam(c, "code"))
	if err != nil {
		handleDomainError(c, "查询语言成员列表", err)
		return
	}
	c.JSON(consts.StatusOK, list)
}

func (d *Deps) AddLanguageMember(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验语言成员权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理语言成员权限")
		return
	}
	code := pathParam(c, "code")
	if !language.IsValid(code) {
		respondError(c, consts.StatusBadRequest, "不支持的语言代码")
		return
	}
	var body struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil || !validLanguageRole(body.Role) || strings.TrimSpace(body.Username) == "" {
		respondError(c, consts.StatusBadRequest, "语言成员角色只能是 proofreader 或 translator")
		return
	}
	list, err := d.Parts.AddLanguageMember(ctx, partID, code, strings.TrimSpace(body.Username), body.Role)
	if err != nil {
		handleDomainError(c, "添加语言成员", err)
		return
	}
	c.JSON(consts.StatusOK, list)
}

func (d *Deps) UpdateLanguageMemberRole(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验语言成员权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理语言成员权限")
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := c.BindJSON(&body); err != nil || !validLanguageRole(body.Role) {
		respondError(c, consts.StatusBadRequest, "语言成员角色只能是 proofreader 或 translator")
		return
	}
	if err := d.Parts.UpdateLanguageMemberRole(ctx, partID, pathParam(c, "code"), pathParam(c, "username"), body.Role); err != nil {
		handleDomainError(c, "更新语言成员角色", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) RemoveLanguageMember(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	part, err := d.Parts.FindByID(ctx, partID)
	if err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	canManage, err := d.Access.CanManagePart(ctx, user, part)
	if err != nil {
		handleDomainError(c, "校验语言成员权限", err)
		return
	}
	if !canManage {
		respondError(c, consts.StatusForbidden, "没有管理语言成员权限")
		return
	}
	if err := d.Parts.RemoveLanguageMember(ctx, partID, pathParam(c, "code"), pathParam(c, "username")); err != nil {
		handleDomainError(c, "移除语言成员", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

// PartLanguageProgress 查询部件下全部已开启语言的进度统计列表。
func (d *Deps) PartLanguageProgress(ctx context.Context, c *app.RequestContext) {
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	d.respondPartLanguages(ctx, c, partID)
}

func (d *Deps) PartLanguageProgressBySlug(ctx context.Context, c *app.RequestContext) {
	part, err := d.Parts.FindBySlugs(ctx, pathParam(c, "id"), pathParam(c, "partSlug"))
	if err != nil {
		handleDomainError(c, "按地址标识读取部件语言列表", err)
		return
	}
	d.respondPartLanguages(ctx, c, part.ID)
}

func (d *Deps) respondPartLanguages(ctx context.Context, c *app.RequestContext, partID uint64) {
	if _, err := d.Parts.FindByID(ctx, partID); err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	if d.Trans != nil {
		rows, err := d.Trans.PartLanguageProgress(ctx, partID)
		if err != nil {
			handleDomainError(c, "查询部件语言进度", err)
			return
		}
		c.JSON(consts.StatusOK, rows)
		return
	}
	codes, err := d.Parts.ListLanguages(ctx, partID)
	if err != nil {
		handleDomainError(c, "查询部件语言列表", err)
		return
	}
	type languageProgressView struct {
		Code                string `json:"code"`
		Name                string `json:"name"`
		TranslatedPercent   int    `json:"translatedPercent"`
		UntranslatedStrings int    `json:"untranslatedStrings"`
		TotalStrings        int    `json:"totalStrings"`
	}
	out := make([]languageProgressView, 0, len(codes))
	for _, code := range codes {
		name := code
		if info, ok := language.Find(code); ok {
			name = info.Name
		}
		out = append(out, languageProgressView{
			Code: code,
			Name: name,
		})
	}
	c.JSON(consts.StatusOK, out)
}
