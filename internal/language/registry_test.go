package language

import "testing"

func TestLanguageRegistry(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("内置语言列表不应为空")
	}

	// 验证返回值是独立副本，不会污染全局注册表
	originalFirst := all[0].Code
	all[0].Code = "mutated"
	if All()[0].Code != originalFirst {
		t.Fatal("All() 应返回副本，不应受外部切片修改影响")
	}

	seen := make(map[string]bool, len(all))
	for _, item := range All() {
		if item.Code == "" || item.Name == "" {
			t.Fatalf("语言项存在空字段: %+v", item)
		}
		if seen[item.Code] {
			t.Fatalf("存在重复语言代码: %q", item.Code)
		}
		seen[item.Code] = true
		if !IsValid(item.Code) {
			t.Fatalf("IsValid(%q) 应为 true", item.Code)
		}
		got, ok := Find(item.Code)
		if !ok || got.Name != item.Name {
			t.Fatalf("Find(%q) 返回异常: got (%+v, %v)", item.Code, got, ok)
		}
	}

	if IsValid("non_existent_lang") {
		t.Fatal("未知语言代码应返回 false")
	}
	if _, ok := Find("ZH_CN"); ok {
		t.Fatal("语言代码匹配应保持精确小写区分")
	}
}
