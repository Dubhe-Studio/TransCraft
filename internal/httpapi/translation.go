package httpapi

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/language"
	"transcraft/internal/translation"
)

func (d *Deps) FollowedProgress(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	lang := c.Query("lang")
	if lang == "" {
		lang = user.PrimaryLanguage
	}
	if !language.IsValid(lang) {
		respondError(c, consts.StatusBadRequest, "不支持的语言代码")
		return
	}
	followed, err := d.Projects.ListFollowed(ctx, user.ID)
	if err != nil {
		handleDomainError(c, "读取关注项目", err)
		return
	}
	out := make([]*translation.ProjectProgressView, 0, len(followed))
	for i := range followed {
		row, pErr := d.Trans.ProjectProgress(ctx, &followed[i], lang, true)
		if pErr != nil {
			handleDomainError(c, "统计项目翻译进度", pErr)
			return
		}
		out = append(out, row)
	}
	c.JSON(consts.StatusOK, out)
}

func (d *Deps) ProjectProgress(ctx context.Context, c *app.RequestContext) {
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
		handleDomainError(c, "检查项目是否存在", err)
		return
	}
	lang := c.Query("lang")
	if lang == "" {
		lang = user.PrimaryLanguage
	}
	if !language.IsValid(lang) {
		respondError(c, consts.StatusBadRequest, "不支持的语言代码")
		return
	}
	rows, err := d.Trans.PartProgressForProject(ctx, projectID, lang)
	if err != nil {
		handleDomainError(c, "统计部件进度", err)
		return
	}
	c.JSON(consts.StatusOK, rows)
}

func (d *Deps) ProjectLanguageProgress(ctx context.Context, c *app.RequestContext) {
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || projectID == 0 {
		respondError(c, consts.StatusBadRequest, "项目编号不合法")
		return
	}
	if _, err := d.Projects.FindByID(ctx, projectID); err != nil {
		handleDomainError(c, "检查项目是否存在", err)
		return
	}
	rows, err := d.Trans.ProjectLanguageProgress(ctx, projectID)
	if err != nil {
		handleDomainError(c, "汇总项目语言进度", err)
		return
	}
	c.JSON(consts.StatusOK, rows)
}

func (d *Deps) ListPartEntries(ctx context.Context, c *app.RequestContext) {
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
	if _, err := d.Parts.FindByID(ctx, partID); err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	lang := c.Query("lang")
	if lang == "" {
		lang = user.PrimaryLanguage
	}
	entries, err := d.Trans.ListEntries(ctx, partID, lang, user.PrimaryLanguage)
	if err != nil {
		handleDomainError(c, "加载词条列表", err)
		return
	}
	c.JSON(consts.StatusOK, entries)
}

func (d *Deps) SaveTranslation(ctx context.Context, c *app.RequestContext) {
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
	key := pathParam(c, "key")
	lang := c.Query("lang")
	var body struct {
		Text *string `json:"text"`
	}
	if err := c.BindJSON(&body); err != nil || body.Text == nil {
		respondError(c, consts.StatusBadRequest, "缺少译文内容")
		return
	}
	if err := d.Trans.SaveTranslation(ctx, user, partID, lang, key, *body.Text); err != nil {
		handleDomainError(c, "保存译文", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ApproveEntry(ctx context.Context, c *app.RequestContext) {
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
	key := pathParam(c, "key")
	lang := c.Query("lang")
	if err := d.Trans.ApproveEntry(ctx, user, partID, lang, key); err != nil {
		handleDomainError(c, "批准译文", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) ImportPartTranslations(ctx context.Context, c *app.RequestContext) {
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
	lang := c.Query("lang")
	var body struct {
		Entries   json.RawMessage `json:"entries"`
		Overwrite bool            `json:"overwrite"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请提供平铺键值 JSON 对象")
		return
	}
	ordered, parseErr := translation.ParseFlatJSON(body.Entries)
	if parseErr != nil {
		respondError(c, consts.StatusBadRequest, "请提供平铺键值 JSON 对象: "+parseErr.Error())
		return
	}
	entriesMap := make(map[string]string, len(ordered))
	orderedKeys := make([]string, 0, len(ordered))
	for _, item := range ordered {
		entriesMap[item.Key] = item.Value
		orderedKeys = append(orderedKeys, item.Key)
	}
	res, err := d.Trans.ImportFlatJSON(ctx, user, partID, lang, entriesMap, orderedKeys, body.Overwrite)
	if err != nil {
		handleDomainError(c, "导入平铺译文", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) ListEntrySuggestions(ctx context.Context, c *app.RequestContext) {
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || partID == 0 {
		respondError(c, consts.StatusBadRequest, "部件编号不合法")
		return
	}
	if _, err := d.Parts.FindByID(ctx, partID); err != nil {
		handleDomainError(c, "检查部件是否存在", err)
		return
	}
	list, err := d.Trans.ListSuggestions(ctx, partID, c.Query("lang"), pathParam(c, "key"))
	if err != nil {
		handleDomainError(c, "读取译文建议", err)
		return
	}
	c.JSON(consts.StatusOK, list)
}

func (d *Deps) SaveEntrySuggestion(ctx context.Context, c *app.RequestContext) {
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
	var body struct {
		Text string `json:"text"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "缺少建议内容")
		return
	}
	created, err := d.Trans.CreateSuggestion(ctx, user, partID, c.Query("lang"), pathParam(c, "key"), body.Text)
	if err != nil {
		handleDomainError(c, "提交译文建议", err)
		return
	}
	c.JSON(consts.StatusOK, created)
}

func (d *Deps) AcceptEntrySuggestion(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	suggID, sErr := strconv.ParseUint(c.Param("suggestionId"), 10, 64)
	if err != nil || partID == 0 || sErr != nil || suggID == 0 {
		respondError(c, consts.StatusBadRequest, "部件或建议编号不合法")
		return
	}
	if err := d.Trans.AcceptSuggestion(ctx, user, partID, c.Query("lang"), pathParam(c, "key"), suggID); err != nil {
		handleDomainError(c, "采纳译文建议", err)
		return
	}
	c.Status(consts.StatusNoContent)
}

func (d *Deps) RejectEntrySuggestion(ctx context.Context, c *app.RequestContext) {
	user, ok := currentUser(c)
	if !ok {
		respondError(c, consts.StatusUnauthorized, "请先登录")
		return
	}
	partID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	suggID, sErr := strconv.ParseUint(c.Param("suggestionId"), 10, 64)
	if err != nil || partID == 0 || sErr != nil || suggID == 0 {
		respondError(c, consts.StatusBadRequest, "部件或建议编号不合法")
		return
	}
	if err := d.Trans.RejectSuggestion(ctx, user, partID, c.Query("lang"), pathParam(c, "key"), suggID); err != nil {
		handleDomainError(c, "驳回译文建议", err)
		return
	}
	c.Status(consts.StatusNoContent)
}
