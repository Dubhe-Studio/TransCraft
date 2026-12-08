import { get, post, put } from './client'
import type {
  GitHubAuthAdminConfig,
  GitHubAuthUpdateInput,
  GitHubDevicePollResult,
  GitHubDeviceStart,
  GitHubOAuthAuthorizeResult,
  GitHubOAuthCallbackResult,
  GitHubPublicConfig,
  LoginResult,
} from './types'

export const DEFAULT_GITHUB_CLIENT_ID = 'Ov23liVqWMFuycFQKwaJ'

export function githubPublicConfig(): Promise<GitHubPublicConfig> {
  return get<GitHubPublicConfig>('/auth/github/config')
}

export function adminGitHubConfig(): Promise<GitHubAuthAdminConfig> {
  return get<GitHubAuthAdminConfig>('/admin/github-auth')
}

export function updateAdminGitHubConfig(input: GitHubAuthUpdateInput): Promise<GitHubAuthAdminConfig> {
  return put<GitHubAuthAdminConfig>('/admin/github-auth', input)
}

export function startGitHubDeviceFlow(): Promise<GitHubDeviceStart> {
  return post<GitHubDeviceStart>('/auth/github/device/start')
}

export function pollGitHubDeviceFlow(deviceCode: string): Promise<GitHubDevicePollResult> {
  return post<GitHubDevicePollResult>('/auth/github/device/poll', { deviceCode })
}

export function authorizeGitHubOAuth(redirect?: string): Promise<GitHubOAuthAuthorizeResult> {
  return post<GitHubOAuthAuthorizeResult>('/auth/github/oauth/authorize', { redirect })
}

export function completeGitHubOAuth(code: string, state: string): Promise<GitHubOAuthCallbackResult> {
  return post<GitHubOAuthCallbackResult>('/auth/github/oauth/callback', { code, state })
}

export function completeGitHubSignup(inviteToken: string, inviteCode: string): Promise<LoginResult> {
  return post<LoginResult>('/auth/github/complete-signup', { inviteToken, inviteCode })
}

