package vcs

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"transcraft/internal/language"
)

// ValidateRepoURL 校验 Git 仓库地址安全性；非本地测试模式强制要求 https:// 协议并禁止 URL 内嵌凭证。
func ValidateRepoURL(raw string, allowLocal bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("仓库地址不能为空")
	}
	if strings.HasPrefix(trimmed, "-") || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", errors.New("仓库地址包含非法空白或参数前缀")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("仓库地址包含控制字符")
		}
	}
	if allowLocal && (filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "file://")) {
		return trimmed, nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("解析仓库地址失败: %w", err)
	}
	if parsed.User != nil {
		return "", errors.New("仓库地址中不允许内嵌用户名或访问令牌，请通过密钥配置单独保存")
	}
	if parsed.Scheme != "https" && !(allowLocal && parsed.Scheme == "http") {
		return "", errors.New("仓库地址仅支持 https:// 协议")
	}
	if parsed.Host == "" {
		return "", errors.New("仓库地址缺少主机名")
	}
	return trimmed, nil
}

// ValidateBranchName 检查分支名是否合法，防止 git 参数注入或路径穿越。
func ValidateBranchName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("分支名称不能为空")
	}
	if strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, ".") || strings.HasSuffix(trimmed, "/") ||
		strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, " \t\r\n~^:?*[\\") {
		return "", fmt.Errorf("分支名称 %q 不合法", trimmed)
	}
	return trimmed, nil
}

// ApplyNamespace 将路径掩码中的 <namespace> 占位符替换为真实命名空间。
func ApplyNamespace(pattern, namespace string) string {
	return strings.ReplaceAll(strings.TrimSpace(pattern), "<namespace>", strings.TrimSpace(namespace))
}

// ResolveMaskPath 替换掩码中的 <namespace> 与 * 通配符，生成相对仓库根目录的斜杠路径。
func ResolveMaskPath(pattern, namespace, langCode string) string {
	resolved := ApplyNamespace(pattern, namespace)
	resolved = strings.ReplaceAll(resolved, "*", langCode)
	return strings.TrimLeft(filepath.ToSlash(resolved), "/")
}

func rejectSymlinksAlongPath(baseDir, relSlash string) error {
	cur := baseDir
	for _, seg := range strings.Split(relSlash, "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return fmt.Errorf("检查工作区路径安全性失败: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("路径 %q 包含不允许的符号链接", relSlash)
		}
	}
	return nil
}

// ResolveSafeWorkPath 将仓库相对路径解析为本地工作区绝对路径，拒绝符号链接并强校验不越出 workDir。
func ResolveSafeWorkPath(workDir, relSlash string) (string, error) {
	cleanedRel := strings.TrimSpace(relSlash)
	if cleanedRel == "" {
		return "", errors.New("目标文件路径不能为空")
	}
	if strings.HasPrefix(cleanedRel, "/") || strings.HasPrefix(cleanedRel, "\\") || filepath.IsAbs(cleanedRel) {
		return "", fmt.Errorf("文件路径 %q 不得为绝对路径", cleanedRel)
	}
	if strings.Contains(cleanedRel, ":") {
		return "", fmt.Errorf("文件路径 %q 包含非法驱动器标识", cleanedRel)
	}
	normalized := path.Clean(filepath.ToSlash(cleanedRel))
	if normalized == "." || normalized == ".." || strings.HasPrefix(normalized, "../") {
		return "", fmt.Errorf("文件路径 %q 包含非法路径片段", cleanedRel)
	}
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("文件路径 %q 包含上级目录穿越片段", cleanedRel)
		}
	}

	absBase, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(filepath.Join(absBase, filepath.FromSlash(normalized)))
	if err != nil {
		return "", err
	}
	relCheck, err := filepath.Rel(absBase, absTarget)
	if err != nil || relCheck == "." || strings.HasPrefix(relCheck, "..") {
		return "", fmt.Errorf("文件路径 %q 越出了仓库工作区边界", cleanedRel)
	}

	if err := rejectSymlinksAlongPath(absBase, normalized); err != nil {
		return "", err
	}
	if realBase, baseErr := filepath.EvalSymlinks(absBase); baseErr == nil {
		// 沿着已存在祖先目录做真实路径边界复核，防止工作区根目录内软链写穿宿主机
		probe := absTarget
		for {
			if _, statErr := os.Lstat(probe); statErr == nil {
				if realProbe, evalErr := filepath.EvalSymlinks(probe); evalErr == nil {
					realRel, relErr := filepath.Rel(realBase, realProbe)
					if relErr != nil || strings.HasPrefix(realRel, "..") {
						return "", fmt.Errorf("真实路径 %q 越出了仓库工作区边界", cleanedRel)
					}
				}
				break
			}
			parent := filepath.Dir(probe)
			if parent == probe {
				break
			}
			probe = parent
		}
	}
	return absTarget, nil
}

// ScanLanguageFiles 在工作区内按文件掩码匹配所有受支持的平铺语言文件路径，返回 langCode -> 绝对路径映射。
func ScanLanguageFiles(workDir, fileMask, namespace string) (map[string]string, error) {
	cleanedMask := path.Clean(strings.TrimLeft(filepath.ToSlash(ApplyNamespace(fileMask, namespace)), "/"))
	starIdx := strings.Index(cleanedMask, "*")
	if starIdx < 0 {
		return nil, fmt.Errorf("文件掩码 %q 缺少通配符 *", fileMask)
	}
	prefix := cleanedMask[:starIdx]
	suffix := cleanedMask[starIdx+1:]
	if strings.Contains(suffix, "*") {
		return nil, fmt.Errorf("文件掩码 %q 仅允许包含一个通配符 *", fileMask)
	}

	out := make(map[string]string)
	err := filepath.WalkDir(workDir, func(entryPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(workDir, entryPath)
		if relErr != nil {
			return relErr
		}
		slashRel := filepath.ToSlash(rel)
		if !strings.HasPrefix(slashRel, prefix) || !strings.HasSuffix(slashRel, suffix) {
			return nil
		}
		langCode := strings.TrimSuffix(strings.TrimPrefix(slashRel, prefix), suffix)
		if !language.IsValid(langCode) {
			return nil
		}
		safePath, safeErr := ResolveSafeWorkPath(workDir, slashRel)
		if safeErr != nil {
			return safeErr
		}
		out[langCode] = safePath
		return nil
	})
	return out, err
}

// ParseGitHubRepo 从 GitHub HTTPS 地址提取仓库所有者与仓库名。
func ParseGitHubRepo(repoURL string) (owner, repo string, ok bool) {
	parsed, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || !strings.EqualFold(parsed.Hostname(), "github.com") {
		return "", "", false
	}
	trimmed := strings.Trim(parsed.Path, "/")
	trimmed = strings.TrimSuffix(trimmed, ".git")
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// BuildForkRepoURL 根据上游 GitHub 地址和 fork 所有者推导推送目标仓库地址。
func BuildForkRepoURL(upstreamURL, forkOwner string) (string, error) {
	cleanForkOwner := strings.TrimSpace(forkOwner)
	if cleanForkOwner == "" || strings.ContainsAny(cleanForkOwner, "/\\ \t\r\n") {
		return "", fmt.Errorf("Fork 所有者名称 %q 不合法", forkOwner)
	}
	_, repo, ok := ParseGitHubRepo(upstreamURL)
	if !ok {
		return "", errors.New("Fork PR 自动推送目前仅支持 github.com 托管仓库")
	}
	hasDotGit := strings.HasSuffix(strings.TrimSpace(upstreamURL), ".git")
	suffix := ""
	if hasDotGit {
		suffix = ".git"
	}
	return fmt.Sprintf("https://github.com/%s/%s%s", cleanForkOwner, repo, suffix), nil
}
