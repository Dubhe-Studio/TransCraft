import { computed, ref, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { searchUsers } from '../api/user'
import type { UserOption } from '../api/types'

/**
 * 成员添加弹窗共用的站内用户搜索与已存在成员过滤逻辑。
 */
export function useUserPicker(existingMembers: Ref<{ username: string }[]>) {
  const { t } = useI18n()
  const candidates = ref<UserOption[]>([])
  const searching = ref(false)

  const options = computed(() => {
    const existing = new Set(existingMembers.value.map((m) => m.username))
    return candidates.value
      .filter((u) => !existing.has(u.username))
      .map((u) => ({ label: `${u.displayName} (@${u.username})`, value: u.username }))
  })

  async function loadCandidates(keyword = ''): Promise<void> {
    searching.value = true
    try {
      candidates.value = await searchUsers(keyword)
    } catch (error) {
      console.error('加载用户候选失败:', error)
      Message.error(error instanceof Error ? error.message : t('member.candidates_load_failed'))
    } finally {
      searching.value = false
    }
  }

  return {
    searching,
    options,
    loadCandidates,
  }
}
