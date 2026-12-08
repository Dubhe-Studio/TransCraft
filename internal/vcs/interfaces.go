// Package vcs 提供受控的 Git 仓库拉取、译文提交推送、并发锁与 GitHub 拉取请求集成能力。
package vcs

import "context"

// PullRequestSpec 描述在 GitHub 上发起或更新拉取请求所需的仓库与分支参数。
type PullRequestSpec struct {
	Owner string
	Repo  string
	// Head 格式为 "<forkOwner>:<forkBranch>" 或同仓库分支名。
	Head  string
	Base  string
	Title string
	Body  string
}

// ForkInfo 描述在代码托管平台检索或自动创建后的 Fork 仓库归属与克隆地址。
type ForkInfo struct {
	Owner    string
	CloneURL string
}

// PullRequestInfo 记录创建或检索到的 GitHub 拉取请求编号与网页链接。
type PullRequestInfo struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// SyncStatus 为部件详情页展示的版本控制同步状态、有效策略来源与令牌配置概览。
type SyncStatus struct {
	PartID              uint64 `json:"partId"`
	RepoURL             string `json:"repoUrl"`
	Branch              string `json:"branch"`
	PushMode            string `json:"pushMode"`
	PRForkMode          string `json:"prForkMode"`
	ForkOwner           string `json:"forkOwner"`
	ForkBranch          string `json:"forkBranch"`
	EffectivePushMode   string `json:"effectivePushMode"`
	PushModeSource      string `json:"pushModeSource"`
	EffectivePRUseFork  bool   `json:"effectivePrUseFork"`
	PRForkModeSource    string `json:"prForkModeSource"`
	EffectiveForkOwner  string `json:"effectiveForkOwner"`
	EffectivePRBranch   string `json:"effectivePrBranch"`
	LastSyncedCommit    string `json:"lastSyncedCommit"`
	LastSyncedAt        string `json:"lastSyncedAt"`
	LastSyncStatus      string `json:"lastSyncStatus"`
	LastSyncError       string `json:"lastSyncError"`
	PullRequestURL      string `json:"pullRequestUrl"`
	PullRequestNumber   int    `json:"pullRequestNumber"`
	PendingTranslations int64  `json:"pendingTranslations"`
	HasToken            bool   `json:"hasToken"`
	TokenSource         string `json:"tokenSource"`
}

// SyncResult 返回单次拉取或推送同步完成后的汇总统计和最新状态。
type SyncResult struct {
	Commit            string     `json:"commit"`
	Languages         int        `json:"languages"`
	Entries           int        `json:"entries"`
	ImportedStrings   int        `json:"importedStrings"`
	PushedFiles       int        `json:"pushedFiles"`
	PullRequestURL    string     `json:"pullRequestUrl"`
	PullRequestNumber int        `json:"pullRequestNumber"`
	Status            SyncStatus `json:"status"`
}

// GitRunner 抽象原生 git 命令执行器，禁止任何 shell 字符串拼接以消除命令注入风险。
type GitRunner interface {
	// Clone 将远端指定分支浅克隆至本地目标目录。
	Clone(ctx context.Context, repoURL, branch, destDir, token string) error
	// FetchAndReset 从远端抓取目标分支最新提交并重置工作区，确保与上游一致。
	FetchAndReset(ctx context.Context, workDir, branch, token string) error
	// RemoteURL 读取本地工作区当前 origin 远端地址。
	RemoteURL(ctx context.Context, workDir string) (string, error)
	// FetchRemoteTip 查询指定远端地址上目标分支的当前提交哈希；分支不存在时返回空串。
	FetchRemoteTip(ctx context.Context, workDir, remoteURL, branch, token string) (string, error)
	// HeadCommit 返回当前本地工作区 HEAD 提交哈希。
	HeadCommit(ctx context.Context, workDir string) (string, error)
	// HasChanges 检测工作区是否存在未提交的文件改动。
	HasChanges(ctx context.Context, workDir string) (bool, error)
	// CommitAll 暂存工作区全部改动并生成携带指定作者信息的提交。
	CommitAll(ctx context.Context, workDir, authorName, authorEmail, message string) (string, error)
	// Push 将本地分支推送至指定远端地址的目标分支；expectedTip 非空时使用 force-with-lease 更新 Fork 分支。
	Push(ctx context.Context, workDir, remoteURL, localBranch, remoteBranch, expectedTip, token string) error
}

// PullRequestHost 抽象代码托管平台自动 Fork 与创建或更新拉取请求的接口。
type PullRequestHost interface {
	// EnsureFork 确认目标拥有者名下存在指定上游仓库的 Fork（未指定 forkOwner 时自动识别当前令牌所属账号），不存在则自动创建并等待就绪。
	EnsureFork(ctx context.Context, token, upstreamOwner, upstreamRepo, forkOwner string) (*ForkInfo, error)
	// EnsurePullRequest 检查是否已有打开的同源拉取请求；存在则返回已有条目，否则新建。
	EnsurePullRequest(ctx context.Context, token string, spec PullRequestSpec) (*PullRequestInfo, error)
}
