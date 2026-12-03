import { del, get, post, put } from './client'
import type {
  LanguageProgress,
  PartProgress,
  ProjectDetail,
  ProjectInput,
  ProjectMember,
  ProjectProgress,
  ProjectRole,
  ProjectSummary,
} from './types'

export function followedProjects(): Promise<ProjectSummary[]> {
  return get<ProjectSummary[]>('/projects/followed')
}

export function manageableProjects(): Promise<ProjectSummary[]> {
  return get<ProjectSummary[]>('/projects/manageable')
}

export function followProject(id: number): Promise<void> {
  return post<void>(`/projects/${id}/follow`)
}

export function unfollowProject(id: number): Promise<void> {
  return del<void>(`/projects/${id}/follow`)
}

export function deleteProject(id: number): Promise<void> {
  return del<void>(`/projects/${id}`)
}

// 站点全部项目的排序维度
export type ProjectSort = 'name' | 'creator' | 'activity'

export function siteProjects(sort: ProjectSort): Promise<ProjectSummary[]> {
  return get<ProjectSummary[]>(`/projects?sort=${sort}`)
}

// 进度统计与当前工作语言挂钩，切换语言需重新拉取
export function followedProgress(language: string): Promise<ProjectProgress[]> {
  return get<ProjectProgress[]>(`/projects/followed/progress?lang=${encodeURIComponent(language)}`)
}

export function createProject(input: ProjectInput): Promise<ProjectDetail> {
  return post<ProjectDetail>('/projects', input)
}

// 详情接口同时接受数字 id 与 slug，页面按地址段传入
export function projectDetail(key: number | string): Promise<ProjectDetail> {
  return get<ProjectDetail>(`/projects/${encodeURIComponent(key)}`)
}

export function updateProject(id: number, input: ProjectInput): Promise<ProjectDetail> {
  return put<ProjectDetail>(`/projects/${id}`, input)
}

export function projectProgress(id: number, language: string): Promise<PartProgress[]> {
  return get<PartProgress[]>(`/projects/${id}/progress?lang=${encodeURIComponent(language)}`)
}

export function projectLanguageProgress(id: number): Promise<LanguageProgress[]> {
  return get<LanguageProgress[]>(`/projects/${id}/languages`)
}

export function projectMembers(id: number): Promise<ProjectMember[]> {
  return get<ProjectMember[]>(`/projects/${id}/members`)
}

export function addMember(id: number, username: string, role: ProjectRole): Promise<ProjectMember[]> {
  return post<ProjectMember[]>(`/projects/${id}/members`, { username, role })
}

export function updateMemberRole(id: number, username: string, role: ProjectRole): Promise<void> {
  return put<void>(`/projects/${id}/members/${encodeURIComponent(username)}`, { role })
}

export function removeMember(id: number, username: string): Promise<void> {
  return del<void>(`/projects/${id}/members/${encodeURIComponent(username)}`)
}
