import { del, get, post, put } from './client'
import type {
  BindEmailInput,
  GitHubDeviceBindPollResult,
  GitHubDeviceStart,
  GitHubOAuthAuthorizeResult,
  ProfileInput,
  UserOption,
  UserProfile,
  UserPublicProfile,
} from './types'

export function updateMe(input: ProfileInput): Promise<UserProfile> {
  return put<UserProfile>('/users/me', input)
}

export function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  return post<void>('/users/me/password', { oldPassword, newPassword })
}

export function sendBindEmailCode(email: string): Promise<void> {
  return post<void>('/users/me/email-code', { email })
}

export function bindEmail(input: BindEmailInput): Promise<UserProfile> {
  return post<UserProfile>('/users/me/email', input)
}

export function startBindGitHubDeviceFlow(): Promise<GitHubDeviceStart> {
  return post<GitHubDeviceStart>('/users/me/github/device/start')
}

export function pollBindGitHubDeviceFlow(deviceCode: string): Promise<GitHubDeviceBindPollResult> {
  return post<GitHubDeviceBindPollResult>('/users/me/github/device/poll', { deviceCode })
}

export function authorizeBindGitHubOAuth(redirect = '/settings'): Promise<GitHubOAuthAuthorizeResult> {
  return post<GitHubOAuthAuthorizeResult>('/users/me/github/oauth/authorize', { redirect })
}

export function unbindGitHub(): Promise<UserProfile> {
  return del<UserProfile>('/users/me/github')
}

export function userProfile(username: string): Promise<UserPublicProfile> {
  return get<UserPublicProfile>(`/users/${encodeURIComponent(username)}`)
}

export function searchUsers(keyword = ''): Promise<UserOption[]> {
  const query = keyword ? `?q=${encodeURIComponent(keyword)}` : ''
  return get<UserOption[]>(`/users${query}`)
}
