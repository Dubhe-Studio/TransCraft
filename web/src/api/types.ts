export type UserRole = 'admin' | 'owner' | 'user'

export interface GitHubBinding {
  externalId: string
  login: string
  avatarUrl: string
}

export interface UserProfile {
  id: number
  username: string
  email: string
  emailBound: boolean
  hasPassword: boolean
  github: GitHubBinding | null
  displayName: string
  avatarUrl: string
  role: UserRole
  primaryLanguage: string
  secondaryLanguages: string[]
}

export interface BindEmailInput {
  email: string
  emailCode: string
  password?: string
}

export interface LoginResult {
  token: string
  user: UserProfile
}

export interface RegisterConfig {
  inviteRequired: boolean
}

export interface ProjectSummary {
  id: number
  // 项目地址中使用的标识，全站唯一，由项目负责人配置
  slug: string
  name: string
  namespace: string
  description: string
  createdBy: string
  // 最后一次有译文变更的时间，空串表示尚无贡献
  lastContributionAt: string
  followed?: boolean
}

// 项目与部件共用的翻译进度统计口径
export interface ProgressStats {
  translatedPercent: number
  incompleteStrings: number
  incompleteWords: number
  incompleteChars: number
  untranslatedStrings: number
  failingChecks: number
  suggestions: number
  comments: number
}

// 共用进度表接受的行形态，项目进度与部件进度都满足该结构
export type ProgressRow = ProgressStats & { id: number; name: string }

// 项目在指定语言下的翻译进度统计，用于仪表盘进度表
export interface ProjectProgress extends ProjectSummary, ProgressStats {}

// 项目成员在项目内的角色，控制管理入口显隐
export type ProjectRole = 'owner' | 'maintainer' | 'translator'

export interface ProjectDetail extends ProjectSummary {
  fileMask: string
  templatePath: string
  referenceLanguage: string
  role: ProjectRole
  canManage?: boolean
}

export interface ProjectInput {
  slug: string
  name: string
  namespace: string
  description: string
  fileMask: string
  templatePath: string
  referenceLanguage: string
}

/** 全局与部件级 Git 推送策略 */
export type GitPushMode = 'direct' | 'pr'
export type PartPushMode = '' | GitPushMode
export type PartPrForkMode = '' | 'fork' | 'same_repo'

// 部件对应仓库中 assets/<namespace> 的一个命名空间，VCS 配置在部件级管理
export interface Part {
  id: number
  projectId: number
  // 部件在项目地址中使用的标识，项目内唯一，由维护者配置
  slug: string
  name: string
  namespace: string
  repoUrl: string
  branch: string
  // 空串表示继承全局默认推送策略
  pushMode: PartPushMode
  // 空串表示继承全局 PR Fork 策略
  prForkMode: PartPrForkMode
  // fork 为空串表示直接向原仓库推送（或按全局 Fork 策略自动派生）
  forkOwner: string
  forkBranch: string
  // 空串表示从项目同步，非空为部件级自定义值
  fileMask: string
  templatePath: string
}

export interface PartInput {
  projectId: number
  slug: string
  name: string
  namespace: string
  repoUrl: string
  branch: string
  pushMode: PartPushMode
  prForkMode: PartPrForkMode
  forkOwner: string
  forkBranch: string
  fileMask: string
  templatePath: string
}

// 部件级成员角色：维护者可改部件配置，译者只参与翻译
export type PartRole = 'maintainer' | 'translator'

export interface PartMember {
  username: string
  displayName: string
  avatarUrl: string
  role: PartRole
}

// 语言级成员角色：校对可批准该语言译文，译者只参与翻译
export type LanguageRole = 'proofreader' | 'translator'

export interface LanguageMember {
  username: string
  displayName: string
  avatarUrl: string
  role: LanguageRole
}

// 成员添加请求体：部件级与语言级成员接口共用，角色由各接口自行约束
export interface MemberInput<R extends string = string> {
  username: string
  role: R
}

export interface PartDetail extends Part {
  projectName: string
  // 部件所属项目的参考语言，面板据此标注模板语言
  referenceLanguage: string
  // 当前用户是否可管理部件配置、成员与语言列表
  canManage: boolean
  // 当前用户是否可批准译文：所有者/维护者、含批准权限的用户组成员或语言校对
  canApprove: boolean
}

export interface ImportResult {
  imported: number
  skipped: number
}

export interface PartProgress extends Part, ProgressStats {}

export interface ProjectMember {
  username: string
  displayName: string
  avatarUrl: string
  role: ProjectRole
}

// 翻译条目：source 为模板语言原文，primary 为当前用户第一语言的既有译文（对照用，空串表示无），target 为当前语言译文，空串表示未翻译
export interface TranslationEntry {
  key: string
  source: string
  primary: string
  target: string
  approved: boolean
  suggestionCount: number
}

// 译文建议条目
export interface TranslationSuggestion {
  id: number
  username: string
  displayName: string
  text: string
  createdAt: string
}

// 项目级用户组，permissions 为权限标识列表，'approve' 表示批准译文
export interface ProjectGroup {
  id: number
  projectId: number
  name: string
  permissions: string[]
  members: string[]
}

export interface ProjectGroupInput {
  name: string
  permissions: string[]
  members: string[]
}

// 站点级用户组，只做成员归组展示，不参与权限判定
export interface SiteGroup {
  id: number
  name: string
  members: string[]
}

export interface SiteGroupInput {
  name: string
  members: string[]
}

export interface UserPublicProfile {
  username: string
  displayName: string
  avatarUrl: string
  primaryLanguage: string
  secondaryLanguages: string[]
  followed: ProjectSummary[]
}

export interface ProfileInput {
  displayName: string
  avatarUrl: string
  primaryLanguage: string
  secondaryLanguages: string[]
}

export interface UserOption {
  username: string
  displayName: string
  avatarUrl: string
}

export type AdminUserStatusFilter = 'unarchived' | 'disabled' | 'archived' | 'all'

export interface AdminUser extends UserProfile {
  disabled: boolean
  archived: boolean
  archivedAt: string
  createdAt: string
}

export interface InviteCode {
  code: string
  createdAt: string
  // 已使用的邀请码记录使用人，空串表示未使用
  usedBy: string
}

// 顶栏"更多"菜单的外链配置，空串表示该项不展示
export interface SiteLinks {
  contact: string
  docs: string
  contribute: string
  support: string
}

// 站点公开公告配置，目前包含登录页底部公告
export interface SiteAnnouncements {
  login: string
}

export interface LanguageInfo {
  code: string
  name: string
}

// 项目或部件在单个语言下的完成情况
export interface LanguageProgress {
  code: string
  name: string
  translatedPercent: number
  untranslatedStrings: number
  totalStrings: number
}

// Weblate 迁移探测返回的部件预览
export interface WeblateComponentPreview {
  slug: string
  name: string
  repoUrl: string
  branch: string
  fileMask: string
  templatePath: string
  languageCount: number
  stringCount: number
}

// Weblate 迁移探测返回的项目预览
export interface WeblateProjectPreview {
  slug: string
  name: string
  webUrl: string
  referenceLanguage: string
  existsLocally: boolean
  components: WeblateComponentPreview[]
}

export interface WeblateProbeResult {
  version: string
  siteTitle: string
  userCount: number
  projects: WeblateProjectPreview[]
}

export type WeblateConflictPolicy = 'skip' | 'overwrite'

export interface WeblateMigrationInput {
  baseUrl: string
  apiToken: string
  // 选中迁移的部件标识列表，格式为 "<projectSlug>/<componentSlug>"
  components: string[]
  includeApproved: boolean
  includeSuggestions: boolean
  includeUsers: boolean
  preferWeblateTranslations: boolean
  conflictPolicy: WeblateConflictPolicy
}

export type MigrationItemStatus = 'pending' | 'running' | 'done' | 'skipped' | 'failed'

export type MigrationTaskStatus = 'running' | 'completed' | 'completed_with_errors' | 'failed'

export interface MigrationItemResult {
  target: string
  projectSlug: string
  componentSlug: string
  name: string
  status: MigrationItemStatus
  importedStrings: number
  importedSuggestions: number
  message: string
}

export interface WeblateMigrationTask {
  id: string
  sourceUrl: string
  status: MigrationTaskStatus
  totalItems: number
  completedItems: number
  importedProjects: number
  importedParts: number
  importedStrings: number
  importedSuggestions: number
  importedUsers: number
  startedAt: string
  finishedAt: string
  items: MigrationItemResult[]
}

/** GitHub 认证方式：仅 Client ID 时走设备授权流，补充 Client Secret 时走网页开放授权 */
export type GitHubAuthMode = 'device_flow' | 'oauth'

/** 登录与注册页读取的 GitHub 公开认证状态 */
export interface GitHubPublicConfig {
  enabled: boolean
  mode: GitHubAuthMode
  clientId: string
}

/** 管理后台使用的 GitHub 认证配置，绝不向下游返回明文 Client Secret */
export interface GitHubAuthAdminConfig {
  enabled: boolean
  clientId: string
  // 仅标识服务端是否已配置密钥，用于区分默认设备流与标准网页授权模式
  hasClientSecret: boolean
  mode: GitHubAuthMode
  defaultClientId: string
  callbackUrl: string
}

/** 管理员更新 GitHub 认证配置时的提交参数 */
export interface GitHubAuthUpdateInput {
  enabled: boolean
  clientId: string
  clientSecret?: string
  // 显式清空已持久化密钥并回退至设备授权流时设为 true
  clearClientSecret?: boolean
}

/** 启动 GitHub 设备授权流后下发给前端展示与轮询的凭证 */
export interface GitHubDeviceStart {
  deviceCode: string
  userCode: string
  verificationUri: string
  // 设备码总有效期与建议最小轮询间隔，单位均为秒
  expiresIn: number
  interval: number
}

/** 设备授权轮询单次响应的状态枚举 */
export type GitHubDevicePollStatus =
  | 'pending'
  | 'slow_down'
  | 'authorized'
  | 'invite_required'
  | 'expired'
  | 'denied'

/** 设备授权轮询接口返回，授权完成后附带站点登录会话或待校验邀请码令牌 */
export interface GitHubDevicePollResult {
  status: GitHubDevicePollStatus
  // 限流或续期场景下服务端建议的最新轮询间隔，单位为秒
  interval?: number
  login?: LoginResult
  inviteToken?: string
  githubLogin?: string
}

/** 设备授权绑定轮询接口返回，授权完成后附带最新当前用户资料 */
export interface GitHubDeviceBindPollResult {
  status: GitHubDevicePollStatus
  interval?: number
  user?: UserProfile
}

/** 发起网页开放授权时返回的 GitHub 跳转地址与一次性防伪 state */
export interface GitHubOAuthAuthorizeResult {
  authorizeUrl: string
  state: string
}

/** 完成网页开放授权回调兑换后返回的动作类型、会话信息或邀请码校验凭证 */
export interface GitHubOAuthCallbackResult {
  action: 'login' | 'bind' | 'invite_required'
  login?: LoginResult
  redirectPath: string
  inviteToken?: string
  githubLogin?: string
}

/** 版本控制推送令牌的有效来源优先级 */
export type VcsTokenSource = 'part' | 'project' | 'site' | 'none'

/** 部件推送行为实际生效策略的来源 */
export type GitBehaviorSource = 'part' | 'site'

/** 部件级 Git 仓库同步状态与拉取请求汇总 */
export interface PartVcsStatus {
  partId: number
  repoUrl: string
  branch: string
  pushMode: PartPushMode
  prForkMode: PartPrForkMode
  forkOwner: string
  forkBranch: string
  effectivePushMode: GitPushMode
  pushModeSource: GitBehaviorSource
  effectivePrUseFork: boolean
  prForkModeSource: GitBehaviorSource
  effectiveForkOwner: string
  effectivePrBranch: string
  lastSyncedCommit: string
  lastSyncedAt: string
  lastSyncStatus: string
  lastSyncError: string
  pullRequestUrl: string
  pullRequestNumber: number
  pendingTranslations: number
  hasToken: boolean
  tokenSource: VcsTokenSource
}

/** 单次拉取或推送同步完成后的操作结果 */
export interface PartVcsSyncResult {
  commit: string
  languages: number
  entries: number
  importedStrings: number
  pushedFiles: number
  pullRequestUrl: string
  pullRequestNumber: number
  status: PartVcsStatus
}

/** 当前生效 SMTP 配置来源：database（管理后台保存）、file（启动配置文件）或 none（未配置） */
export type SmtpConfigSource = 'database' | 'file' | 'none'

/** 管理后台读取的脱敏 SMTP 发信配置 */
export interface SmtpAdminConfig {
  enabled: boolean
  host: string
  port: number
  username: string
  hasPassword: boolean
  from: string
  useTls: boolean
  source: SmtpConfigSource
}

/** 管理员更新 SMTP 发信配置时的提交参数 */
export interface SmtpConfigUpdateInput {
  enabled: boolean
  host: string
  port: number
  username: string
  password?: string
  clearPassword?: boolean
  from: string
  useTls: boolean
}

/** 发送 SMTP 测试邮件请求参数（可携带当前表单未保存覆盖值） */
export interface SmtpTestInput {
  to: string
  host?: string
  port?: number
  username?: string
  password?: string
  clearPassword?: boolean
  from?: string
  useTls?: boolean
}

/** 当前生效全局 Git 配置来源 */
export type GitConfigSource = 'database' | 'file'
/** 全局 Git 访问令牌来源 */
export type GitTokenSource = 'database' | 'file' | 'none'

/** 管理后台读取的脱敏全局 Git 默认行为与令牌配置 */
export interface GitAdminConfig {
  authorName: string
  authorEmail: string
  hasToken: boolean
  tokenSource: GitTokenSource
  pushMode: GitPushMode
  prUseFork: boolean
  forkOwner: string
  prBranchPrefix: string
  source: GitConfigSource
}

/** 管理员保存全局 Git 配置时的请求体 */
export interface GitConfigUpdateInput {
  authorName: string
  authorEmail: string
  githubToken?: string
  clearToken?: boolean
  pushMode: GitPushMode
  prUseFork: boolean
  forkOwner: string
  prBranchPrefix: string
}

