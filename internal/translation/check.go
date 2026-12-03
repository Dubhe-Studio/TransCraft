// Package translation 实现平铺 JSON 编解码、译文格式检查、建议闭环以及翻译进度统计引擎。
package translation

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	placeholderRe = regexp.MustCompile(`%%|%(\d+\$)?[+#0\-]*(\d+|\*)?(\.(\d+|\*))?[hlL]?[sdifxXoucpeEgGaA]`)
	colorCodeRe   = regexp.MustCompile(`§[0-9a-fk-orA-FK-OR]`)
	newlineRe     = regexp.MustCompile(`\r?\n`)
)

func extractPlaceholders(text string) []string {
	matches := placeholderRe.FindAllString(text, -1)
	out := make([]string, 0, len(matches))
	for _, token := range matches {
		if token != "%%" {
			out = append(out, token)
		}
	}
	sort.Strings(out)
	return out
}

func hasLeadingOrTrailingSpace(text string) (lead, trail bool) {
	if text == "" {
		return false, false
	}
	runes := []rune(text)
	return unicode.IsSpace(runes[0]), unicode.IsSpace(runes[len(runes)-1])
}

// CheckFormat 检查译文相对原文的格式一致性（仅在译文非空时返回问题类别）。
func CheckFormat(source, target string) []string {
	if target == "" {
		return nil
	}
	warnings := make([]string, 0)

	srcPH := extractPlaceholders(source)
	tgtPH := extractPlaceholders(target)
	placeholderMismatch := len(srcPH) != len(tgtPH)
	if !placeholderMismatch {
		for i := range srcPH {
			if srcPH[i] != tgtPH[i] {
				placeholderMismatch = true
				break
			}
		}
	}
	if placeholderMismatch {
		warnings = append(warnings, "placeholder")
	}

	if len(newlineRe.FindAllStringIndex(source, -1)) != len(newlineRe.FindAllStringIndex(target, -1)) {
		warnings = append(warnings, "newline")
	}

	srcColors := len(colorCodeRe.FindAllStringIndex(source, -1))
	tgtColors := len(colorCodeRe.FindAllStringIndex(target, -1))
	if srcColors > 0 && srcColors != tgtColors {
		warnings = append(warnings, "color_code")
	}

	srcLead, srcTrail := hasLeadingOrTrailingSpace(source)
	tgtLead, tgtTrail := hasLeadingOrTrailingSpace(target)
	if srcLead != tgtLead || srcTrail != tgtTrail {
		warnings = append(warnings, "edge_whitespace")
	}

	return warnings
}

func countWords(text string) int {
	return len(strings.Fields(text))
}

func countChars(text string) int {
	return len([]rune(text))
}
