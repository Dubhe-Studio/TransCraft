package translation

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"transcraft/internal/access"
	"transcraft/internal/model"
	"transcraft/internal/store"
)

func TestFlatJSONOrderAndCheckFormat(t *testing.T) {
	input := `{"z.key": "Z value <1>", "a.key": "Hello %s"}`
	parsed, err := ParseFlatJSON([]byte(input))
	if err != nil {
		t.Fatalf("ParseFlatJSON 失败: %v", err)
	}
	if len(parsed) != 2 || parsed[0].Key != "z.key" || parsed[1].Key != "a.key" {
		t.Fatalf("ParseFlatJSON 应保留原始键顺序，got %+v", parsed)
	}
	encoded, err := EncodeFlatJSON(parsed)
	if err != nil {
		t.Fatalf("EncodeFlatJSON 失败: %v", err)
	}
	text := string(encoded)
	if strings.Contains(text, `\u003c`) {
		t.Fatalf("EncodeFlatJSON 不应将 < 转义为 Unicode: %s", text)
	}
	if strings.Index(text, `"z.key"`) > strings.Index(text, `"a.key"`) {
		t.Fatalf("EncodeFlatJSON 未保持键顺序:\n%s", text)
	}

	// 格式检查覆盖占位符与颜色代码，跳过 %%
	if warns := CheckFormat("100%% safe", "100% 安全"); len(warns) != 0 {
		t.Fatalf("转义百分号不应误报为占位符差异: %+v", warns)
	}
	warns := CheckFormat("§aHP: %d\nLine2", "生命值: %s")
	if len(warns) != 3 {
		t.Fatalf("期望命中 placeholder/newline/color_code 3 类警告，got %+v", warns)
	}
}

func TestTranslationEngineLifecycle(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("打开测试 SQLite 失败: %v", err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	users := store.NewUserStore(db)
	projects := store.NewProjectStore(db)
	parts := store.NewPartStore(db)
	trans := store.NewTranslationStore(db)
	checker := access.NewChecker(projects, parts)
	engine := NewEngine(projects, parts, trans, checker)

	owner := &model.User{Username: "owner1", Email: "o@example.com", PasswordHash: "h", DisplayName: "Owner"}
	translator := &model.User{Username: "trans1", Email: "t@example.com", PasswordHash: "h", DisplayName: "Trans"}
	_ = users.Create(ctx, owner)
	_ = users.Create(ctx, translator)

	proj := &model.Project{Slug: "mod", Name: "Mod", Namespace: "mod", ReferenceLanguage: "en_us", CreatedBy: owner.Username}
	_ = projects.Create(ctx, proj, owner.ID)
	part := &model.Part{ProjectID: proj.ID, Slug: "core", Name: "Core", Namespace: "mod"}
	_ = parts.Create(ctx, part, proj.ReferenceLanguage)

	// 导入参考语言应初始化源词条
	res, err := engine.ImportFlatJSON(ctx, owner, part.ID, "en_us", map[string]string{
		"item.ingot": "Copper Ingot %s",
		"item.gear":  "Brass Gear",
	}, []string{"item.ingot", "item.gear"}, false)
	if err != nil || res.Imported != 2 {
		t.Fatalf("导入参考语言失败: (%+v, %v)", res, err)
	}

	// 普通译者在尚未开启的目标语言上不得直接写入；管理员开启 zh_cn 后可正常翻译
	if err := engine.SaveTranslation(ctx, translator, part.ID, "zh_cn", "item.ingot", "铜锭"); err == nil {
		t.Fatal("普通译者向未开启语言保存译文应被拒绝")
	}
	if err := parts.AddLanguage(ctx, part.ID, "zh_cn"); err != nil {
		t.Fatalf("开启 zh_cn 语言失败: %v", err)
	}

	// 普通译者保存中文译文 + 检查统计
	if err := engine.SaveTranslation(ctx, translator, part.ID, "zh_cn", "item.ingot", "铜锭"); err != nil {
		t.Fatalf("保存译文失败: %v", err)
	}
	stats, total, err := engine.PartStatsForLang(ctx, part.ID, "zh_cn")
	if err != nil || total != 2 || stats.TranslatedPercent != 50 || stats.FailingChecks != 1 {
		t.Fatalf("统计计算异常: stats=%+v total=%d err=%v", stats, total, err)
	}

	// 提交建议并由所有者采纳 -> 自动标为 approved + 清空建议
	sugg, err := engine.CreateSuggestion(ctx, translator, part.ID, "zh_cn", "item.gear", "黄铜齿轮")
	if err != nil {
		t.Fatalf("提交建议失败: %v", err)
	}
	if err := engine.AcceptSuggestion(ctx, owner, part.ID, "zh_cn", "item.gear", sugg.ID); err != nil {
		t.Fatalf("采纳建议失败: %v", err)
	}
	entries, err := engine.ListEntries(ctx, part.ID, "zh_cn", "zh_cn")
	if err != nil || len(entries) != 2 || !entries[1].Approved || entries[1].SuggestionCount != 0 {
		t.Fatalf("采纳建议后条目状态异常: %+v err=%v", entries, err)
	}

	// 将已同步项置为 clean 后再以相同文本 overwrite 导入：应全部跳过且不重标 dirty/重置 approved
	if err := trans.UpsertSyncedTranslation(ctx, &model.Translation{
		PartID: part.ID, LanguageCode: "zh_cn", EntryKey: "item.gear", TargetText: "黄铜齿轮", Approved: true, UpdatedBy: "git",
	}); err != nil {
		t.Fatalf("置 clean 失败: %v", err)
	}
	sameRes, err := engine.ImportFlatJSON(ctx, owner, part.ID, "zh_cn", map[string]string{
		"item.gear": "黄铜齿轮",
	}, []string{"item.gear"}, true)
	if err != nil || sameRes.Imported != 0 || sameRes.Skipped != 1 {
		t.Fatalf("相同文本覆盖导入应被跳过而不产生新改动，got (%+v, %v)", sameRes, err)
	}
	dirtyList, err := trans.ListDirtyTranslations(ctx, part.ID)
	if err != nil {
		t.Fatalf("查询脏列表失败: %v", err)
	}
	for _, d := range dirtyList {
		if d.LanguageCode == "zh_cn" && d.EntryKey == "item.gear" {
			t.Fatalf("相同文本覆盖导入不应标记 zh_cn/item.gear 为 dirty: %+v", d)
		}
	}
	zhAfterSameImport, err := trans.ListTranslations(ctx, part.ID, "zh_cn")
	if err != nil {
		t.Fatalf("查询 zh_cn 译文失败: %v", err)
	}
	for _, r := range zhAfterSameImport {
		if r.EntryKey == "item.gear" && !r.Approved {
			t.Fatalf("相同文本覆盖导入不应重置已批准状态: %+v", r)
		}
	}
}

func TestFlatJSONFormatDetectionAndPreservation(t *testing.T) {
	cases := []struct {
		name            string
		raw             string
		wantIndent      string
		wantLineEnding  string
		wantTrailing    bool
		wantBOM         bool
	}{
		{
			name:           "4_spaces_crlf_no_trailing",
			raw:            "{\r\n    \"b\": \"Beta\",\r\n    \"a\": \"Alpha\"\r\n}",
			wantIndent:     "    ",
			wantLineEnding: "\r\n",
			wantTrailing:   false,
			wantBOM:        false,
		},
		{
			name:           "tab_indent_bom_lf_trailing",
			raw:            "\xef\xbb\xbf{\n\t\"k1\": \"V1\",\n\t\"k2\": \"V2\"\n}\n",
			wantIndent:     "\t",
			wantLineEnding: "\n",
			wantTrailing:   true,
			wantBOM:        true,
		},
		{
			name:           "empty_object_crlf_trailing",
			raw:            "{}\r\n",
			wantIndent:     "  ",
			wantLineEnding: "\r\n",
			wantTrailing:   true,
			wantBOM:        false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fmtSpec := DetectFlatJSONFormat([]byte(tc.raw))
			if fmtSpec.Indent != tc.wantIndent || fmtSpec.LineEnding != tc.wantLineEnding ||
				fmtSpec.TrailingNewline != tc.wantTrailing || fmtSpec.HasBOM != tc.wantBOM {
				t.Fatalf("格式识别异常: got %+v, want indent=%q le=%q trailing=%v bom=%v",
					fmtSpec, tc.wantIndent, tc.wantLineEnding, tc.wantTrailing, tc.wantBOM)
			}
			parsed, err := ParseFlatJSON([]byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseFlatJSON 失败: %v", err)
			}
			reEncoded, err := EncodeFlatJSONWithFormat(parsed, fmtSpec)
			if err != nil {
				t.Fatalf("EncodeFlatJSONWithFormat 失败: %v", err)
			}
			if string(reEncoded) != tc.raw {
				t.Fatalf("按识别格式重新编码后应与原字节完全一致:\ngot:  %q\nwant: %q", string(reEncoded), tc.raw)
			}
		})
	}

	emptyNoNL, err := EncodeFlatJSONWithFormat(nil, FlatJSONFormat{Indent: "  ", LineEnding: "\n", TrailingNewline: false, HasBOM: false})
	if err != nil || string(emptyNoNL) != "{}" {
		t.Fatalf("空对象无末尾换行编码异常: %q, err=%v", string(emptyNoNL), err)
	}
}
