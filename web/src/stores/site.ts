import { ref } from 'vue'
import { defineStore } from 'pinia'
import { followedProjects } from '../api/project'
import { supportedLanguages } from '../api/language'
import { siteLinks } from '../api/site'
import type { LanguageInfo, ProjectSummary, SiteLinks } from '../api/types'

/**
 * 站点级共享状态：关注的项目列表、平台支持语言与顶栏外链配置。
 * 由顶栏与各业务页面共同订阅，避免修改后仍需刷新整页才生效。
 */
export const useSiteStore = defineStore('site', () => {
  const followed = ref<ProjectSummary[]>([])
  const followedFailed = ref(false)
  const languages = ref<LanguageInfo[]>([])
  const languagesFailed = ref(false)
  const links = ref<SiteLinks>({ contact: '', docs: '', contribute: '', support: '' })

  async function loadFollowed(): Promise<void> {
    try {
      followed.value = await followedProjects()
      followedFailed.value = false
    } catch (error) {
      console.error('加载关注的项目失败:', error)
      followedFailed.value = true
    }
  }

  async function loadLanguages(): Promise<void> {
    try {
      languages.value = await supportedLanguages()
      languagesFailed.value = false
    } catch (error) {
      console.error('加载语言列表失败:', error)
      languagesFailed.value = true
    }
  }

  async function loadLinks(): Promise<void> {
    try {
      links.value = await siteLinks()
    } catch (error) {
      console.error('加载站点链接失败:', error)
    }
  }

  function setLinks(next: SiteLinks): void {
    links.value = { ...next }
  }

  function languageName(code: string): string {
    return languages.value.find((lang) => lang.code === code)?.name ?? code
  }

  function clearSessionData(): void {
    followed.value = []
    followedFailed.value = false
  }

  return {
    followed,
    followedFailed,
    languages,
    languagesFailed,
    links,
    loadFollowed,
    loadLanguages,
    loadLinks,
    setLinks,
    languageName,
    clearSessionData,
  }
})
