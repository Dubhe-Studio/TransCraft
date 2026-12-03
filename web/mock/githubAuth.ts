import type { IncomingMessage } from 'node:http'
import crypto from 'node:crypto'
import type {
  AdminUser,
  GitHubAuthAdminConfig,
  GitHubAuthMode,
  GitHubAuthUpdateInput,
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

interface DeviceSession {
  polls: number
  createdAt: number
}

interface OAuthStateRecord {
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

function provisionGitHubLogin(mockUsers: AdminUser[], demoToken: string): LoginResult {
  const existing = mockUsers.find((u) => u.username === 'octocat')
  let account: AdminUser
  if (existing) {
    account = existing
  } else {
    const nextId = Math.max(0, ...mockUsers.map((u) => u.id)) + 1
    account = {
      id: nextId,
      username: 'octocat',
      displayName: 'GitHub Octocat',
      avatarUrl: '',
      email: 'octocat@users.noreply.github.com',
      role: 'user',
      primaryLanguage: 'zh_cn',
      secondaryLanguages: ['en_us'],
      createdAt: new Date().toISOString().slice(0, 10),
    }
    mockUsers.push(account)
  }
  const user: UserProfile = {
    id: account.id,
    username: account.username,
    displayName: account.displayName,
    avatarUrl: account.avatarUrl,
    role: account.role,
    primaryLanguage: account.primaryLanguage,
    secondaryLanguages: account.secondaryLanguages,
  }
  return { token: demoToken, user }
}

export function startMockDeviceFlow(): { data?: GitHubDeviceStart; error?: string } {
  if (!enabled || !clientId.trim()) {
    return { error: '站点尚未启用 GitHub 登录' }
  }
  if (currentMode() !== 'device_flow') {
    return { error: '当前已配置 Client Secret，请使用 Web OAuth 登录流程' }
  }
  const deviceCode = `mock-dev-${crypto.randomBytes(6).toString('hex')}`
  const part1 = crypto.randomBytes(2).toString('hex').toUpperCase()
  const part2 = crypto.randomBytes(2).toString('hex').toUpperCase()
  const userCode = `${part1}-${part2}`
  deviceSessions.set(deviceCode, { polls: 0, createdAt: Date.now() })
  return {
    data: {
      deviceCode,
      userCode,
      verificationUri: 'https://github.com/login/device',
      expiresIn: 900,
      // 模拟接口使用 1 秒轮询间隔，兼顾真实轮询状态变化与界面体验
      interval: 1,
    },
  }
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
  oauthStates.set(state, { redirectPath, createdAt: Date.now() })
  const authorizeUrl = `${origin}/auth/github/callback?code=mock-oauth-code&state=${encodeURIComponent(state)}`
  return { data: { authorizeUrl, state } }
}

export function completeMockOAuthCallback(
  code: string,
  state: string,
  mockUsers: AdminUser[],
  demoToken: string,
  onLogin: (user: UserProfile) => void,
): { data?: GitHubOAuthCallbackResult; error?: string } {
  if (!enabled || currentMode() !== 'oauth') {
    return { error: '站点尚未启用 GitHub OAuth 登录' }
  }
  if (!code.trim() || !state.trim()) {
    return { error: '缺少授权码或状态参数，请重新发起登录' }
  }
  const record = oauthStates.get(state)
  if (!record || Date.now() - record.createdAt > 600_000) {
    oauthStates.delete(state)
    return { error: '登录状态无效或已过期，请返回登录页重试' }
  }
  // state 一次性消费，防止回调页面刷新时重复兑换
  oauthStates.delete(state)
  const login = provisionGitHubLogin(mockUsers, demoToken)
  onLogin(login.user)
  return {
    data: {
      login,
      redirectPath: record.redirectPath,
    },
  }
}
