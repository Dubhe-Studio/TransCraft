package httpapi

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"transcraft/internal/migration"
)

func (d *Deps) ProbeWeblateMigration(ctx context.Context, c *app.RequestContext) {
	var body struct {
		BaseURL  string `json:"baseUrl"`
		APIToken string `json:"apiToken"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	res, err := d.Migrations.Probe(ctx, body.BaseURL, body.APIToken)
	if err != nil {
		handleDomainError(c, "探测 Weblate 实例", err)
		return
	}
	c.JSON(consts.StatusOK, res)
}

func (d *Deps) LatestWeblateMigration(ctx context.Context, c *app.RequestContext) {
	task, err := d.Migrations.Latest(ctx)
	if err != nil {
		handleDomainError(c, "读取最近迁移任务", err)
		return
	}
	c.JSON(consts.StatusOK, task)
}

func (d *Deps) StartWeblateMigration(ctx context.Context, c *app.RequestContext) {
	user, _ := currentUser(c)
	var body migration.StartInput
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "迁移参数格式错误")
		return
	}
	task, err := d.Migrations.Start(ctx, user, body)
	if err != nil {
		handleDomainError(c, "启动 Weblate 迁移任务", err)
		return
	}
	c.JSON(consts.StatusOK, task)
}

func (d *Deps) GetWeblateMigration(ctx context.Context, c *app.RequestContext) {
	id := pathParam(c, "id")
	task, err := d.Migrations.GetByID(ctx, id)
	if err != nil {
		handleDomainError(c, "查询迁移任务详情", err)
		return
	}
	c.JSON(consts.StatusOK, task)
}

func (d *Deps) RetryWeblateMigration(ctx context.Context, c *app.RequestContext) {
	user, _ := currentUser(c)
	id := pathParam(c, "id")
	var body struct {
		APIToken string `json:"apiToken"`
	}
	if err := c.BindJSON(&body); err != nil {
		respondError(c, consts.StatusBadRequest, "请求参数格式错误")
		return
	}
	task, err := d.Migrations.Retry(ctx, user, id, body.APIToken)
	if err != nil {
		handleDomainError(c, "重试 Weblate 迁移任务", err)
		return
	}
	c.JSON(consts.StatusOK, task)
}
