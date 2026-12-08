import { del, get, post, put } from './client'
import type {
  AdminUser,
  InviteCode,
  RegisterConfig,
  SiteGroup,
  SiteGroupInput,
  SmtpAdminConfig,
  SmtpConfigUpdateInput,
  SmtpTestInput,
  UserRole,
} from './types'

export function adminUsers(): Promise<AdminUser[]> {
  return get<AdminUser[]>('/admin/users')
}

export function updateUserRole(username: string, role: UserRole): Promise<void> {
  return put<void>(`/admin/users/${encodeURIComponent(username)}/role`, { role })
}

export function adminRegisterConfig(): Promise<RegisterConfig> {
  return get<RegisterConfig>('/admin/register-config')
}

export function updateRegisterConfig(config: RegisterConfig): Promise<RegisterConfig> {
  return put<RegisterConfig>('/admin/register-config', config)
}

export function invites(): Promise<InviteCode[]> {
  return get<InviteCode[]>('/admin/invites')
}

export function createInvite(): Promise<InviteCode> {
  return post<InviteCode>('/admin/invites')
}

export function deleteInvite(code: string): Promise<void> {
  return del<void>(`/admin/invites/${encodeURIComponent(code)}`)
}

export function siteGroups(): Promise<SiteGroup[]> {
  return get<SiteGroup[]>('/admin/groups')
}

export function createSiteGroup(input: SiteGroupInput): Promise<SiteGroup[]> {
  return post<SiteGroup[]>('/admin/groups', input)
}

export function updateSiteGroup(id: number, input: SiteGroupInput): Promise<SiteGroup[]> {
  return put<SiteGroup[]>(`/admin/groups/${id}`, input)
}

export function deleteSiteGroup(id: number): Promise<void> {
  return del<void>(`/admin/groups/${id}`)
}

export function adminSmtpConfig(): Promise<SmtpAdminConfig> {
  return get<SmtpAdminConfig>('/admin/smtp')
}

export function updateAdminSmtpConfig(input: SmtpConfigUpdateInput): Promise<SmtpAdminConfig> {
  return put<SmtpAdminConfig>('/admin/smtp', input)
}

export function testAdminSmtpConfig(input: SmtpTestInput): Promise<void> {
  return post<void>('/admin/smtp/test', input)
}
