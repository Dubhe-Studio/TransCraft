import { get, post, put } from './client'
import type { PartVcsStatus, PartVcsSyncResult } from './types'

export function partVcsStatus(partId: number): Promise<PartVcsStatus> {
  return get<PartVcsStatus>(`/parts/${partId}/vcs/status`)
}

export function pullPartVcs(partId: number): Promise<PartVcsSyncResult> {
  return post<PartVcsSyncResult>(`/parts/${partId}/vcs/pull`)
}

export function pushPartVcs(partId: number): Promise<PartVcsSyncResult> {
  return post<PartVcsSyncResult>(`/parts/${partId}/vcs/push`)
}

export function updatePartVcsToken(partId: number, token: string, clear = false): Promise<PartVcsStatus> {
  return put<PartVcsStatus>(`/parts/${partId}/vcs/token`, { token, clear })
}

export function updateProjectVcsToken(projectId: number, token: string, clear = false): Promise<void> {
  return put<void>(`/projects/${projectId}/vcs/token`, { token, clear })
}
