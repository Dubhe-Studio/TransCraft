// Package slug 提供与前端一致的项目与部件地址标识格式校验。
package slug

import "regexp"

// MaxLength 约定地址标识的最大字符数。
const MaxLength = 60

var pattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// IsValid 判断给定字符串是否符合全站/项目内的地址标识规范。
func IsValid(value string) bool {
	return len(value) > 0 && len(value) <= MaxLength && pattern.MatchString(value)
}
