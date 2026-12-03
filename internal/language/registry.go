// Package language 维护内置支持的 Minecraft 语言代码与本地化名称。
package language

// Info 描述平台支持的一种目标语言。
type Info struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

var builtin = []Info{
	{Code: "en_us", Name: "English (US)"},
	{Code: "en_gb", Name: "English (UK)"},
	{Code: "zh_cn", Name: "简体中文"},
	{Code: "zh_tw", Name: "繁體中文（台灣）"},
	{Code: "zh_hk", Name: "繁體中文（香港）"},
	{Code: "lzh", Name: "文言"},
	{Code: "ja_jp", Name: "日本語"},
	{Code: "ko_kr", Name: "한국어"},
	{Code: "ru_ru", Name: "Русский"},
	{Code: "de_de", Name: "Deutsch"},
	{Code: "fr_fr", Name: "Français"},
	{Code: "es_es", Name: "Español (España)"},
	{Code: "es_mx", Name: "Español (México)"},
	{Code: "pt_br", Name: "Português (Brasil)"},
	{Code: "pt_pt", Name: "Português (Portugal)"},
	{Code: "it_it", Name: "Italiano"},
	{Code: "nl_nl", Name: "Nederlands"},
	{Code: "pl_pl", Name: "Polski"},
	{Code: "tr_tr", Name: "Türkçe"},
	{Code: "uk_ua", Name: "Українська"},
	{Code: "vi_vn", Name: "Tiếng Việt"},
	{Code: "th_th", Name: "ไทย"},
	{Code: "id_id", Name: "Bahasa Indonesia"},
	{Code: "ms_my", Name: "Bahasa Melayu"},
	{Code: "ar_sa", Name: "العربية"},
	{Code: "he_il", Name: "עברית"},
	{Code: "sv_se", Name: "Svenska"},
	{Code: "fi_fi", Name: "Suomi"},
	{Code: "da_dk", Name: "Dansk"},
	{Code: "nb_no", Name: "Norsk bokmål"},
	{Code: "cs_cz", Name: "Čeština"},
	{Code: "hu_hu", Name: "Magyar"},
	{Code: "el_gr", Name: "Ελληνικά"},
	{Code: "bg_bg", Name: "Български"},
	{Code: "ro_ro", Name: "Română"},
}

var byCode = buildIndex()

func buildIndex() map[string]Info {
	index := make(map[string]Info, len(builtin))
	for _, item := range builtin {
		index[item.Code] = item
	}
	return index
}

// All 返回全部内置语言的切片副本，避免调用方修改内部表。
func All() []Info {
	out := make([]Info, len(builtin))
	copy(out, builtin)
	return out
}

// Find 按语言代码查找语言详情。
func Find(code string) (Info, bool) {
	item, ok := byCode[code]
	return item, ok
}

// IsValid 判断语言代码是否属于平台支持的语言集合。
func IsValid(code string) bool {
	_, ok := byCode[code]
	return ok
}
