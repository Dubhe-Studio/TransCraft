package vcs

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type commandGitRunner struct{}

// NewCommandGitRunner 构造基于原生 git 命令行进程的仓库操作执行器。
func NewCommandGitRunner() GitRunner {
	return &commandGitRunner{}
}

func basicAuthHeader(token string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return "Authorization: Basic " + encoded
}

func redactSecrets(text, token string) string {
	if token == "" {
		return text
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	out := strings.ReplaceAll(text, encoded, "***")
	return strings.ReplaceAll(out, token, "***")
}

func runGit(ctx context.Context, dir, token string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	env := append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=echo",
	)
	if token != "" {
		// 通过环境变量而非命令行参数传递鉴权头，防止同机进程列表暴露令牌
		env = append(env,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraheader",
			"GIT_CONFIG_VALUE_0="+basicAuthHeader(token),
		)
	}
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s 失败: %s", strings.Join(args, " "), redactSecrets(msg, token))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (r *commandGitRunner) Clone(ctx context.Context, repoURL, branch, destDir, token string) error {
	_, err := runGit(ctx, "", token, "clone", "--branch", branch, "--single-branch", repoURL, destDir)
	return err
}

func (r *commandGitRunner) FetchAndReset(ctx context.Context, workDir, branch, token string) error {
	if _, err := runGit(ctx, workDir, token, "fetch", "origin", branch); err != nil {
		return err
	}
	if _, err := runGit(ctx, workDir, "", "checkout", "-B", branch, "FETCH_HEAD"); err != nil {
		return err
	}
	_, err := runGit(ctx, workDir, "", "reset", "--hard", "FETCH_HEAD")
	return err
}

func (r *commandGitRunner) RemoteURL(ctx context.Context, workDir string) (string, error) {
	return runGit(ctx, workDir, "", "remote", "get-url", "origin")
}

func (r *commandGitRunner) FetchRemoteTip(ctx context.Context, workDir, remoteURL, branch, token string) (string, error) {
	out, err := runGit(ctx, workDir, token, "ls-remote", "--heads", remoteURL, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", nil
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

func (r *commandGitRunner) HeadCommit(ctx context.Context, workDir string) (string, error) {
	return runGit(ctx, workDir, "", "rev-parse", "HEAD")
}

func (r *commandGitRunner) HasChanges(ctx context.Context, workDir string) (bool, error) {
	out, err := runGit(ctx, workDir, "", "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

func (r *commandGitRunner) CommitAll(ctx context.Context, workDir, authorName, authorEmail, message string) (string, error) {
	if _, err := runGit(ctx, workDir, "", "add", "-A"); err != nil {
		return "", err
	}
	_, err := runGit(
		ctx,
		workDir,
		"",
		"-c", "user.name="+authorName,
		"-c", "user.email="+authorEmail,
		"commit", "-m", message,
	)
	if err != nil {
		return "", err
	}
	return r.HeadCommit(ctx, workDir)
}

func (r *commandGitRunner) Push(ctx context.Context, workDir, remoteURL, localBranch, remoteBranch, expectedTip, token string) error {
	refspec := fmt.Sprintf("refs/heads/%s:refs/heads/%s", localBranch, remoteBranch)
	args := []string{"push"}
	if expectedTip != "" {
		args = append(args, fmt.Sprintf("--force-with-lease=refs/heads/%s:%s", remoteBranch, expectedTip))
	}
	args = append(args, remoteURL, refspec)
	_, err := runGit(ctx, workDir, token, args...)
	return err
}
