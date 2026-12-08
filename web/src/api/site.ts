import { get, put } from './client'
import type { SiteAnnouncements, SiteLinks } from './types'

export function siteLinks(): Promise<SiteLinks> {
  return get<SiteLinks>('/site/links')
}

export function updateSiteLinks(links: SiteLinks): Promise<SiteLinks> {
  return put<SiteLinks>('/admin/site-links', links)
}

export function siteAnnouncements(): Promise<SiteAnnouncements> {
  return get<SiteAnnouncements>('/site/announcements')
}

export function updateSiteAnnouncements(announcements: SiteAnnouncements): Promise<SiteAnnouncements> {
  return put<SiteAnnouncements>('/admin/announcements', announcements)
}

