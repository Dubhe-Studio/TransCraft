import { del, get, post, put } from './client'
import type {
  ImportResult,
  LanguageMember,
  LanguageProgress,
  LanguageRole,
  MemberInput,
  Part,
  PartDetail,
  PartInput,
  PartMember,
  PartRole,
  TranslationEntry,
  TranslationSuggestion,
} from './types'

export function createPart(input: PartInput): Promise<Part> {
  return post<Part>('/parts', input)
}

export function partDetail(id: number, language?: string): Promise<PartDetail> {
  const query = language ? `?lang=${encodeURIComponent(language)}` : ''
  return get<PartDetail>(`/parts/${id}${query}`)
}

// 部件页面一律以项目 slug + 部件 slug 寻址，内部接口再按返回的 id 调用
export function partDetailBySlug(projectSlug: string, partSlug: string, language?: string): Promise<PartDetail> {
  const query = language ? `?lang=${encodeURIComponent(language)}` : ''
  return get<PartDetail>(`/projects/${encodeURIComponent(projectSlug)}/parts/${encodeURIComponent(partSlug)}${query}`)
}

export function deletePart(id: number): Promise<void> {
  return del<void>(`/parts/${id}`)
}

export function addPartLanguage(id: number, code: string): Promise<LanguageProgress[]> {
  return post<LanguageProgress[]>(`/parts/${id}/languages`, { code })
}

export function removePartLanguage(id: number, code: string): Promise<void> {
  return del<void>(`/parts/${id}/languages/${encodeURIComponent(code)}`)
}

export function importPartTranslations(
  id: number,
  language: string,
  entries: Record<string, string>,
  overwrite: boolean,
): Promise<ImportResult> {
  return post<ImportResult>(
    `/parts/${id}/entries/import?lang=${encodeURIComponent(language)}`,
    { entries, overwrite },
  )
}

export function partLanguageProgressBySlug(projectSlug: string, partSlug: string): Promise<LanguageProgress[]> {
  return get<LanguageProgress[]>(
    `/projects/${encodeURIComponent(projectSlug)}/parts/${encodeURIComponent(partSlug)}/languages`,
  )
}

export function updatePart(id: number, input: PartInput): Promise<Part> {
  return put<Part>(`/parts/${id}`, input)
}

export function partLanguageProgress(id: number): Promise<LanguageProgress[]> {
  return get<LanguageProgress[]>(`/parts/${id}/languages`)
}

export function partMembers(id: number): Promise<PartMember[]> {
  return get<PartMember[]>(`/parts/${id}/members`)
}

export function addPartMember(id: number, input: MemberInput<PartRole>): Promise<PartMember[]> {
  return post<PartMember[]>(`/parts/${id}/members`, input)
}

export function updatePartMemberRole(id: number, username: string, role: PartRole): Promise<void> {
  return put<void>(`/parts/${id}/members/${encodeURIComponent(username)}`, { role })
}

export function removePartMember(id: number, username: string): Promise<void> {
  return del<void>(`/parts/${id}/members/${encodeURIComponent(username)}`)
}

// 语言级成员以 部件 + 语言代码 定位，只在该部件的该语言下生效
export function languageMembers(partId: number, language: string): Promise<LanguageMember[]> {
  return get<LanguageMember[]>(`/parts/${partId}/languages/${encodeURIComponent(language)}/members`)
}

export function addLanguageMember(partId: number, language: string, input: MemberInput<LanguageRole>): Promise<LanguageMember[]> {
  return post<LanguageMember[]>(`/parts/${partId}/languages/${encodeURIComponent(language)}/members`, input)
}

export function updateLanguageMemberRole(partId: number, language: string, username: string, role: LanguageRole): Promise<void> {
  return put<void>(`/parts/${partId}/languages/${encodeURIComponent(language)}/members/${encodeURIComponent(username)}`, { role })
}

export function removeLanguageMember(partId: number, language: string, username: string): Promise<void> {
  return del<void>(`/parts/${partId}/languages/${encodeURIComponent(language)}/members/${encodeURIComponent(username)}`)
}

// 条目按工作语言返回译文，参考语言原文始终随条目下发
export function partEntries(id: number, language: string): Promise<TranslationEntry[]> {
  return get<TranslationEntry[]>(`/parts/${id}/entries?lang=${encodeURIComponent(language)}`)
}

export function saveTranslation(id: number, language: string, key: string, text: string): Promise<void> {
  return put<void>(`/parts/${id}/entries/${encodeURIComponent(key)}?lang=${encodeURIComponent(language)}`, { text })
}

export function approveEntry(id: number, language: string, key: string): Promise<void> {
  return post<void>(`/parts/${id}/entries/${encodeURIComponent(key)}/approve?lang=${encodeURIComponent(language)}`)
}

// 建议与译文分开存放，提交后交由有批准权限的成员采纳或驳回
export function entrySuggestions(id: number, language: string, key: string): Promise<TranslationSuggestion[]> {
  return get<TranslationSuggestion[]>(`/parts/${id}/entries/${encodeURIComponent(key)}/suggestions?lang=${encodeURIComponent(language)}`)
}

export function saveSuggestion(id: number, language: string, key: string, text: string): Promise<TranslationSuggestion> {
  return post<TranslationSuggestion>(`/parts/${id}/entries/${encodeURIComponent(key)}/suggestions?lang=${encodeURIComponent(language)}`, { text })
}

export function acceptSuggestion(id: number, language: string, key: string, suggestionId: number): Promise<void> {
  return post<void>(`/parts/${id}/entries/${encodeURIComponent(key)}/suggestions/${suggestionId}/accept?lang=${encodeURIComponent(language)}`)
}

export function rejectSuggestion(id: number, language: string, key: string, suggestionId: number): Promise<void> {
  return del<void>(`/parts/${id}/entries/${encodeURIComponent(key)}/suggestions/${suggestionId}?lang=${encodeURIComponent(language)}`)
}
