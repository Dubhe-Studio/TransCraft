import type { IncomingMessage } from 'node:http'
import crypto from 'node:crypto'
import type {
  AdminUser,
  GitHubAuthAdminConfig,
  GitHubAuthMode,
  GitHubAuthUpdateInput,
  GitHubDeviceBindPollResult,
  GitHubDevicePollResult,
  GitHubDeviceStart,
  GitHubOAuthAuthorizeResult,
  GitHubOAuthCallbackResult,
  GitHubPublicConfig,
  LoginResult,
  UserProfile,
} from '../src/api/types.ts'
import { safeRedirectPath } from '../src/router/redirect.ts'

export const DEFAULT_GITHUB_CLIENT_ID = 'Ov23liVqWMFuycFQKwaJ'
export const MOCK_GITHUB_AVATAR_URL = 'https://avatars.githubusercontent.com/u/4242'

export function resolveAvatarUrl(avatarUrl: string, github: { avatarUrl: string } | null): string {
  return avatarUrl.trim() || github?.avatarUrl || ''
}

interface DeviceSession {
  polls: number
  createdAt: number
}

interface OAuthStateRecord {
  purpose: 'login' | 'bind'
  userId?: number
  redirectPath: string
  createdAt: number
}

let enabled = false
let clientId = DEFAULT_GITHUB_CLIENT_ID
let clientSecret = ''

const deviceSessions = new Map<string, DeviceSession>()
const oauthStates = new Map<string, OAuthStateRecord>()

function currentMode(): GitHubAuthMode {
  return clientSecret.trim() ? 'oauth' : 'device_flow'
}

export function requestOrigin(req: IncomingMessage): string {
  const host = req.headers.host || '127.0.0.1:5173'
  const forwardedProto = req.headers['x-forwarded-proto']
  const proto = typeof forwardedProto === 'string' && forwardedProto ? forwardedProto : 'http'
  return `${proto}://${host}`
}

export function getGitHubPublicConfig(): GitHubPublicConfig {
  return {
    enabled,
    mode: currentMode(),
    clientId,
  }
}

export function getGitHubAdminConfig(origin: string): GitHubAuthAdminConfig {
  return {
    enabled,
    clientId,
    hasClientSecret: Boolean(clientSecret.trim()),
    mode: currentMode(),
    defaultClientId: DEFAULT_GITHUB_CLIENT_ID,
    callbackUrl: `${origin}/auth/github/callback`,
  }
}

export function updateGitHubAdminConfig(
  input: GitHubAuthUpdateInput,
  origin: string,
): { config?: GitHubAuthAdminConfig; error?: string } {
  const nextClientId = input.clientId.trim()
  if (input.enabled && !nextClientId) {
    return { error: '启用 GitHub 登录时必须填写 Client ID' }
  }
  enabled = input.enabled
  clientId = nextClientId || DEFAULT_GITHUB_CLIENT_ID
  if (input.clearClientSecret) {
    clientSecret = ''
  } else if (typeof input.clientSecret === 'string' && input.clientSecret.trim()) {
    clientSecret = input.clientSecret.trim()
  }
  return { config: getGitHubAdminConfig(origin) }
}

function toUserProfile(account: AdminUser): UserProfile {
  return {
    id: account.id,
    username: account.username,
    email: account.email,
    emailBound: account.emailBound,
    hasPassword: account.hasPassword,
    github: account.github,
    displayName: account.displayName,
    avatarUrl: resolveAvatarUrl(account.avatarUrl, account.github),
    role: account.role,
    primaryLanguage: account.primaryLanguage,
    secondaryLanguages: account.secondaryLanguages,
  }
}

function provisionGitHubLogin(mockUsers: AdminUser[], demoToken: string): LoginResult {
  const existing = mockUsers.find((u) => u.github?.externalId === '4242' || u.username === 'octocat')
  let account: AdminUser
  if (existing) {
    if (!existing.github) {
      existing.github = { externalId: '4242', login: 'octocat', avatarUrl: MOCK_GITHUB_AVATAR_URL }
    }
    account = existing
  } else {
    const nextId = Math.max(0, ...mockUsers.map((u) => u.id)) + 1
    account = {
      id: nextId,
      username: 'octocat',
      displayName: 'GitHub Octocat',
      avatarUrl: MOCK_GITHUB_AVATAR_URL,
      email: '4242+octocat@users.noreply.github.com',
      emailBound: false,
      hasPassword: false,
      github: { externalId: '4242', login: 'octocat', avatarUrl: MOCK_GITHUB_AVATAR_URL },
      role: 'user',
      primaryLanguage: 'zh_cn',
      secondaryLanguages: ['en_us'],
      createdAt: new Date().toISOString().slice(0, 10),
    }
    mockUsers.push(account)
  }
  return { token: demoToken, user: toUserProfile(account) }
}

function issueDeviceSession(): GitHubDeviceStart {
  const deviceCode = `mock-dev-${crypto.randomBytes(6).toString('hex')}`
  const part1 = crypto.randomBytes(2).toString('hex').toUpperCase()
  const part2 = crypto.randomBytes(2).toString('hex').toUpperCase()
  const userCode = `${part1}-${part2}`
  deviceSessions.set(deviceCode, { polls: 0, createdAt: Date.now() })
  return {
    deviceCode,
    userCode,
    verificationUri: 'https://github.com/login/device',
    expiresIn: 900,
    // 模拟接口使用 1 秒轮询间隔，兼顾真实轮询状态变化与界面体验
    interval: 1,
  }
}

export function startMockDeviceFlow(): { data?: GitHubDeviceStart; error?: string } {
  if (!enabled || !clientId.trim()) {
    return { error: '站点尚未启用 GitHub 登录' }
  }
  if (currentMode() !== 'device_flow') {
    return { error: '当前已配置 Client Secret，请使用 Web OAuth 登录流程' }
  }
  return { data: issueDeviceSession() }
}

export function startMockBindDeviceFlow(currentUser: UserProfile): {
  data?: GitHubDeviceStart
  status?: number
  error?: string
} {
  if (!enabled || !clientId.trim()) {
    return { status: 400, error: '站点尚未启用 GitHub 登录' }
  }
  if (currentMode() !== 'device_flow') {
    return { status: 400, error: '当前已配置 Client Secret，请使用 Web OAuth 完成绑定' }
  }
  if (currentUser.github) {
    return { status: 409, error: '当前账号已绑定 GitHub 账号，如需更换请先解除绑定' }
  }
  return { data: issueDeviceSession() }
}

export function pollMockDeviceFlow(
  deviceCode: string,
  mockUsers: AdminUser[],
  demoToken: string,
  onLogin: (user: UserProfile) => void,
): GitHubDevicePollResult {
  const session = deviceSessions.get(deviceCode)
  if (!session) {
    return { status: 'expired' }
  }
  if (Date.now() - session.createdAt > 900_000) {
    deviceSessions.delete(deviceCode)
    return { status: 'expired' }
  }
  session.polls += 1
  if (session.polls < 2) {
    return { status: 'pending', interval: 1 }
  }
  deviceSessions.delete(deviceCode)
  const login = provisionGitHubLogin(mockUsers, demoToken)
  onLogin(login.user)
  return { status: 'authorized', login }
}

export function pollMockBindDeviceFlow(
  deviceCode: string,
  currentUser: UserProfile,
  mockUsers: AdminUser[],
  onBind: (user: UserProfile) => void,
): { data?: GitHubDeviceBindPollResult; status?: number; error?: string } {
  const session = deviceSessions.get(deviceCode)
  if (!session) {
    return { data: { status: 'expired' } }
  }
  if (Date.now() - session.createdAt > 900_000) {
    deviceSessions.delete(deviceCode)
    return { data: { status: 'expired' } }
  }
  session.polls += 1
  if (session.polls < 2) {
    return { data: { status: 'pending', interval: 1 } }
  }
  deviceSessions.delete(deviceCode)
  const conflict = mockUsers.find((u) => u.id !== currentUser.id && u.github?.externalId === '4242')
  if (conflict) {
    return { status: 409, error: '该 GitHub 账号已绑定到其他站内账号' }
  }
  const github = { externalId: '4242', login: 'octocat', avatarUrl: MOCK_GITHUB_AVATAR_URL }
  const updated: UserProfile = {
    ...currentUser,
    github,
    avatarUrl: resolveAvatarUrl(currentUser.avatarUrl, github),
  }
  onBind(updated)
  return { data: { status: 'authorized', user: updated } }
}

export function startMockOAuthAuthorize(
  origin: string,
  redirect: unknown,
): { data?: GitHubOAuthAuthorizeResult; error?: string } {
  if (!enabled || !clientId.trim()) {
    return { error: '站点尚未启用 GitHub 登录' }
  }
  if (currentMode() !== 'oauth') {
    return { error: '当前未配置 Client Secret，请使用 Device Flow 登录流程' }
  }
  const state = `mock-state-${crypto.randomBytes(8).toString('hex')}`
  const redirectPath = safeRedirectPath(redirect)
  oauthStates.set(state, { purpose: 'login', redirectPath, createdAt: Date.now() })
  const authorizeUrl = `${origin}/auth/github/callback?code=mock-oauth-code&state=${encodeURIComponent(state)}`
  return { data: { authorizeUrl, state } }
}

export function startMockBindOAuthAuthorize(
  origin: string,
  currentUser: UserProfile,
  redirect: unknown,
): { data?: GitHubOAuthAuthorizeResult; status?: number; error?: string } {
  if (!enabled || !clientId.trim()) {
    return { status: 400, error: '站点尚未启用 GitHub 登录' }
  }
  if (currentMode() !== 'oauth') {
    return { status: 400, error: '当前未配置 Client Secret，请使用 Device Flow' }
  }
  if (currentUser.github) {
    return { status: 409, error: '当前账号已绑定 GitHub 账号，如需更换请先解除绑定' }
  }
  const state = `mock-bind-${crypto.randomBytes(8).toString('hex')}`
  const redirectPath = safeRedirectPath(typeof redirect === 'string' && redirect ? redirect : '/settings')
  oauthStates.set(state, { purpose: 'bind', userId: currentUser.id, redirectPath, createdAt: Date.now() })
  const authorizeUrl = `${origin}/auth/github/callback?code=mock-oauth-code&state=${encodeURIComponent(state)}`
  return { data: { authorizeUrl, state } }
}

export function completeMockOAuthCallback(
  code: string,
  state: string,
  mockUsers: AdminUser[],
  demoToken: string,
  sessionUser: UserProfile | null,
  onLogin: (user: UserProfile) => void,
  onBind: (user: UserProfile) => void,
): { data?: GitHubOAuthCallbackResult; status?: number; error?: string } {
  if (!enabled || currentMode() !== 'oauth') {
    return { status: 400, error: '站点尚未启用 GitHub OAuth 登录' }
  }
  if (!code.trim() || !state.trim()) {
    return { status: 400, error: '缺少授权码或状态参数，请重新发起授权' }
  }
  const record = oauthStates.get(state)
  if (!record || Date.now() - record.createdAt > 600_000) {
    oauthStates.delete(state)
    return { status: 400, error: '授权状态无效或已过期，请返回重试' }
  }
  // state 一次性消费，防止回调页面刷新时重复兑换
  oauthStates.delete(state)

  if (record.purpose === 'bind') {
    if (!sessionUser || sessionUser.id !== record.userId) {
      return { status: 403, error: '当前登录账号与发起绑定的账号不一致，请返回设置页重试' }
    }
    const conflict = mockUsers.find((u) => u.id !== sessionUser.id && u.github?.externalId === '4242')
    if (conflict) {
      return { status: 409, error: '该 GitHub 账号已绑定到其他站内账号' }
    }
    const github = { externalId: '4242', login: 'octocat', avatarUrl: MOCK_GITHUB_AVATAR_URL }
    const updated: UserProfile = {
      ...sessionUser,
      github,
      avatarUrl: resolveAvatarUrl(sessionUser.avatarUrl, github),
    }
    onBind(updated)
    return {
      data: {
        action: 'bind',
        login: { token: '', user: updated },
        redirectPath: record.redirectPath,
      },
    }
  }

  const login = provisionGitHubLogin(mockUsers, demoToken)
  onLogin(login.user)
  return {
    data: {
      action: 'login',
      login,
      redirectPath: record.redirectPath,
    },
  }
}
