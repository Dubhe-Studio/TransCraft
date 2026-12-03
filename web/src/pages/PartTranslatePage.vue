<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message, Modal } from '@arco-design/web-vue'
import {
  acceptSuggestion,
  approveEntry,
  entrySuggestions,
  partDetailBySlug,
  partEntries,
  partLanguageProgress,
  rejectSuggestion,
  saveSuggestion,
  saveTranslation,
} from '../api/part'
import { formatDate } from '../format'
import { downloadTranslationJson } from '../jsonLangFile'
import { fromLangSegment, toLangSegment } from '../langSegment'
import { checkTranslationFormat } from '../translationCheck'
import type {
  LanguageProgress as LanguageProgressRow,
  PartDetail,
  TranslationEntry,
  TranslationSuggestion,
} from '../api/types'
import LanguageProgress from '../components/LanguageProgress.vue'
import { useLocaleStore } from '@/i18n'
import { useAuthStore } from '../stores/auth'
import { useSiteStore } from '../stores/site'
import { useUiStore } from '../stores/ui'

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const ui = useUiStore()
const auth = useAuthStore()
const site = useSiteStore()
const localeStore = useLocaleStore()

// 部件以地址中的 项目 slug + 部件 slug 定位，翻译语言由地址中的语言段决定
const projectSlug = computed(() => String(route.params.slug))
const partSlug = computed(() => String(route.params.partSlug))
const language = ref(fromLangSegment(String(route.params.lang)))
const partId = ref(0)
let loadedRoutePart = ''

const part = ref<PartDetail | null>(null)
const entries = ref<TranslationEntry[]>([])
// 每次加载或切语言生成固定排序快照，避免保存单条后条目立即掉队跳动
const orderedKeys = ref<string[]>([])
const languageRows = ref<LanguageProgressRow[]>([])
const loading = ref(true)
const entriesLoading = ref(false)
const loadError = ref('')

type FilterMode = 'all' | 'untranslated' | 'unapproved' | 'approved'
const VALID_FILTERS = new Set<FilterMode>(['all', 'untranslated', 'unapproved', 'approved'])

function initialFilter(): FilterMode {
  const q = String(route.query.filter ?? '')
  return VALID_FILTERS.has(q as FilterMode) ? (q as FilterMode) : 'all'
}

const filterMode = ref<FilterMode>(initialFilter())
const keyword = ref('')

const sortedEntries = computed(() => {
  const rank = new Map<string, number>()
  orderedKeys.value.forEach((key, index) => rank.set(key, index))
  return [...entries.value].sort((a, b) => (rank.get(a.key) ?? 0) - (rank.get(b.key) ?? 0))
})

const filteredEntries = computed(() => {
  return sortedEntries.value.filter((entry) => {
    if (filterMode.value === 'untranslated' && entry.target) return false
    if (filterMode.value === 'unapproved' && (!entry.target || entry.approved)) return false
    if (filterMode.value === 'approved' && !entry.approved) return false
    if (!keyword.value) return true
    const text = keyword.value.toLowerCase()
    return entry.key.toLowerCase().includes(text)
      || entry.source.toLowerCase().includes(text)
      || entry.target.toLowerCase().includes(text)
  })
})

const selectedKey = ref('')
const selected = computed(() => entries.value.find((e) => e.key === selectedKey.value) ?? null)
const draft = ref('')
const saving = ref(false)
const approving = ref(false)
const discardDialogOpen = ref(false)

// 当前选中条目的建议列表与处理状态
const suggestions = ref<TranslationSuggestion[]>([])
const suggestionsLoading = ref(false)
const suggestionBusyId = ref<number | null>(null)

const suggestVisible = ref(false)
const suggestText = ref('')
const suggesting = ref(false)

const primaryLanguage = computed(() => auth.user?.primaryLanguage ?? '')
const showPrimaryBlock = computed(
  () => primaryLanguage.value !== '' && primaryLanguage.value !== language.value,
)

const formatWarnings = computed(() => {
  if (!selected.value) return []
  return checkTranslationFormat(selected.value.source, draft.value)
})

const canClickApprove = computed(() => {
  if (!selected.value) return false
  const hasDraftOrSaved = draft.value.trim() !== '' || selected.value.target.trim() !== ''
  if (!hasDraftOrSaved) return false
  return !(selected.value.approved && draft.value === selected.value.target)
})

// 地址中的语言可能不在部件已有语言列表中，补一个可展示本地化名称的选项
const languageOptions = computed<LanguageProgressRow[]>(() => {
  const rows = languageRows.value
  if (language.value && !rows.some((r) => r.code === language.value)) {
    return [
      ...rows,
      {
        code: language.value,
        name: site.languageName(language.value),
        translatedPercent: 0,
        untranslatedStrings: 0,
        totalStrings: 0,
      },
    ]
  }
  return rows
})

function buildOrderedKeys(list: TranslationEntry[]): string[] {
  return [...list]
    .sort((a, b) => Number(!a.target) * -1 + Number(!b.target))
    .map((e) => e.key)
}

function applyEntries(list: TranslationEntry[]) {
  entries.value = list
  orderedKeys.value = buildOrderedKeys(list)
  const preferred = filteredEntries.value.find((e) => !e.target)
    ?? filteredEntries.value[0]
    ?? list.find((e) => !e.target)
    ?? list[0]
  selectedKey.value = preferred?.key ?? ''
  draft.value = preferred?.target ?? ''
}

function resetPartState() {
  partId.value = 0
  part.value = null
  entries.value = []
  orderedKeys.value = []
  languageRows.value = []
  selectedKey.value = ''
  draft.value = ''
  suggestions.value = []
  suggestVisible.value = false
  entriesLoading.value = false
}

let loadSeq = 0

async function load() {
  const seq = ++loadSeq
  const routePartKey = `${projectSlug.value}/${partSlug.value}`
  loadedRoutePart = routePartKey
  loading.value = true
  loadError.value = ''
  try {
    const partInfo = await partDetailBySlug(projectSlug.value, partSlug.value, language.value)
    if (seq !== loadSeq) return
    partId.value = partInfo.id
    const [list, langRows] = await Promise.all([
      partEntries(partInfo.id, language.value),
      partLanguageProgress(partInfo.id),
    ])
    if (seq !== loadSeq) return
    part.value = partInfo
    languageRows.value = langRows
    applyEntries(list)
  } catch (error) {
    if (seq !== loadSeq) return
    console.error('加载翻译条目失败:', error)
    loadError.value = error instanceof Error ? error.message : t('part_translate.load_failed')
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

// 同部件下切换目标语言时同步刷新语言级批准权限与条目，保留筛选条件与搜索关键词
async function reloadLanguageEntries() {
  if (!partId.value) {
    await load()
    return
  }
  const seq = ++loadSeq
  entriesLoading.value = true
  loadError.value = ''
  try {
    const [partInfo, list] = await Promise.all([
      partDetailBySlug(projectSlug.value, partSlug.value, language.value),
      partEntries(partId.value, language.value),
    ])
    if (seq !== loadSeq) return
    part.value = partInfo
    applyEntries(list)
  } catch (error) {
    if (seq !== loadSeq) return
    console.error('加载翻译条目失败:', error)
    loadError.value = error instanceof Error ? error.message : t('part_translate.load_failed')
  } finally {
    if (seq === loadSeq) {
      entriesLoading.value = false
    }
  }
}

function exportJson() {
  downloadTranslationJson(`${language.value}.json`, entries.value)
  Message.success(t('part_language.exported'))
}

let suggestionsSeq = 0
async function loadSuggestions() {
  const entry = selected.value
  if (!partId.value || !entry) {
    suggestions.value = []
    suggestionsLoading.value = false
    return
  }
  const seq = ++suggestionsSeq
  suggestionsLoading.value = true
  try {
    const list = await entrySuggestions(partId.value, language.value, entry.key)
    if (seq !== suggestionsSeq) return
    suggestions.value = list
  } catch (error) {
    if (seq !== suggestionsSeq) return
    console.error('加载建议列表失败:', error)
    suggestions.value = []
    Message.error(error instanceof Error ? error.message : t('part_translate.load_failed'))
  } finally {
    if (seq === suggestionsSeq) {
      suggestionsLoading.value = false
    }
  }
}

watch(
  () => [partId.value, language.value, selectedKey.value],
  () => {
    void loadSuggestions()
  },
)

// 切换条目或语言前，当前译文若未保存需经用户确认丢弃
function confirmDiscardDraft(next: () => void, onCancel?: () => void) {
  if (selected.value && draft.value !== selected.value.target) {
    if (discardDialogOpen.value) return
    discardDialogOpen.value = true
    Modal.confirm({
      title: t('part_translate.unsaved_title'),
      content: t('part_translate.unsaved_content'),
      onOk: () => {
        discardDialogOpen.value = false
        next()
      },
      onCancel: () => {
        discardDialogOpen.value = false
        onCancel?.()
      },
    })
    return
  }
  next()
}

// 页内选择器切换语言即切换地址，地址变化驱动条目重载
function changeLanguage(
  value: string | number | boolean | Record<string, unknown> | (string | number | boolean | Record<string, unknown>)[],
  onCancel?: () => void,
) {
  const code = String(value)
  if (code === language.value) return
  confirmDiscardDraft(() => {
    void router.push({
      name: 'part-translate',
      params: { slug: projectSlug.value, partSlug: partSlug.value, lang: toLangSegment(code) },
    })
  }, onCancel)
}

// 合并监听路由三段参数，避免同时跨部件与跨语言跳转时发生两路并发 watch 竞态
watch(
  () => [route.params.slug, route.params.partSlug, route.params.lang],
  ([slugParam, partParam, langParam]) => {
    if (route.name !== 'part-translate' || !slugParam || !partParam || !langParam) return
    const nextPartKey = `${String(slugParam)}/${String(partParam)}`
    const nextLang = fromLangSegment(String(langParam))
    const partChanged = nextPartKey !== loadedRoutePart
    const langChanged = nextLang !== language.value

    if (!partChanged && !langChanged && partId.value) {
      return
    }
    language.value = nextLang
    ui.setCurrentLanguage(nextLang)
    if (partChanged) {
      filterMode.value = initialFilter()
      keyword.value = ''
      resetPartState()
      void load()
    } else {
      void reloadLanguageEntries()
    }
  },
)

watch(() => ui.currentLanguage, (code) => {
  if (route.name !== 'part-translate' || !code || code === language.value) return
  changeLanguage(code, () => {
    ui.setCurrentLanguage(language.value)
  })
})

function handleKeydown(event: KeyboardEvent) {
  if (
    event.isComposing
    || suggestVisible.value
    || discardDialogOpen.value
    || loading.value
    || entriesLoading.value
    || Boolean(loadError.value)
    || !selected.value
    || saving.value
    || approving.value
  ) {
    return
  }
  const mod = event.ctrlKey || event.metaKey
  if (mod && event.key === 'Enter') {
    event.preventDefault()
    if (event.shiftKey) {
      void saveAndStay()
    } else {
      void saveAndNext()
    }
    return
  }
  if (event.altKey && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
    event.preventDefault()
    const step = event.key === 'ArrowDown' ? 1 : -1
    moveAdjacent(step)
  }
}

onMounted(() => {
  ui.setCurrentLanguage(language.value)
  void load()
  window.addEventListener('keydown', handleKeydown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeydown)
})

function selectEntry(entry: TranslationEntry) {
  if (entry.key === selectedKey.value) return
  confirmDiscardDraft(() => {
    moveTo(entry)
  })
}

function moveAdjacent(offset: number) {
  const list = filteredEntries.value
  if (list.length === 0) return
  const index = list.findIndex((e) => e.key === selectedKey.value)
  const nextIndex = index < 0 ? 0 : (index + offset + list.length) % list.length
  const target = list[nextIndex]
  if (!target || target.key === selectedKey.value) return
  confirmDiscardDraft(() => {
    moveTo(target)
  })
}

// 从当前条目之后开始找第一个未翻译条目，找不到则绕回列表开头再找一遍
function nextUntranslated(): TranslationEntry | null {
  const list = filteredEntries.value
  if (list.length === 0) return null
  const index = list.findIndex((e) => e.key === selectedKey.value)
  if (index < 0) {
    return list.find((e) => !e.target) ?? null
  }
  for (let offset = 1; offset < list.length; offset += 1) {
    const entry = list[(index + offset) % list.length]
    if (!entry.target) return entry
  }
  return null
}

function moveTo(entry: TranslationEntry) {
  selectedKey.value = entry.key
  draft.value = entry.target
}

function moveToNextUntranslated() {
  const next = nextUntranslated()
  if (next) {
    moveTo(next)
  } else {
    Message.info(t('part_translate.no_more_untranslated'))
  }
}

function copyToDraft(text: string) {
  if (!text) return
  draft.value = text
  Message.success(t('part_translate.copied_to_draft'))
}

// 返回是否保存成功，供"保存并继续"与"批准"决定后续操作
async function persistDraft(): Promise<boolean> {
  const entry = selected.value
  const currentPartId = partId.value
  const currentLang = language.value
  if (!entry || !currentPartId) return false
  const text = draft.value
  saving.value = true
  try {
    await saveTranslation(currentPartId, currentLang, entry.key, text)
    if (partId.value !== currentPartId || language.value !== currentLang) {
      return false
    }
    entry.target = text
    entry.approved = false
    languageRows.value = await partLanguageProgress(currentPartId)
    return true
  } catch (error) {
    console.error('保存译文失败:', error)
    Message.error(error instanceof Error ? error.message : t('part_translate.save_failed'))
    return false
  } finally {
    saving.value = false
  }
}

async function saveAndStay() {
  if (await persistDraft()) {
    Message.success(t('part_translate.saved'))
  }
}

async function saveAndNext() {
  // 在修改 entry.target（可能导致条目从 untranslated 筛选列表移出）前先预计算后续未翻译目标
  const listBeforeSave = filteredEntries.value
  const idxBeforeSave = listBeforeSave.findIndex((e) => e.key === selectedKey.value)
  let nextCandidate: TranslationEntry | null = null
  if (idxBeforeSave >= 0 && listBeforeSave.length > 1) {
    for (let offset = 1; offset < listBeforeSave.length; offset += 1) {
      const candidate = listBeforeSave[(idxBeforeSave + offset) % listBeforeSave.length]
      if (!candidate.target) {
        nextCandidate = candidate
        break
      }
    }
  }
  if (await persistDraft()) {
    Message.success(t('part_translate.saved'))
    if (nextCandidate && filteredEntries.value.some((e) => e.key === nextCandidate?.key)) {
      moveTo(nextCandidate)
    } else {
      moveToNextUntranslated()
    }
  }
}

async function approve() {
  const entry = selected.value
  const currentPartId = partId.value
  const currentLang = language.value
  if (!entry || !currentPartId) return
  if (!draft.value.trim() && !entry.target.trim()) {
    Message.warning(t('part_translate.empty_cannot_approve'))
    return
  }
  if (draft.value !== entry.target) {
    if (!draft.value.trim()) {
      Message.warning(t('part_translate.empty_cannot_approve'))
      return
    }
    const saved = await persistDraft()
    if (!saved) return
  }
  approving.value = true
  try {
    await approveEntry(currentPartId, currentLang, entry.key)
    if (partId.value === currentPartId && language.value === currentLang) {
      entry.approved = true
      Message.success(t('part_translate.approved'))
    }
  } catch (error) {
    console.error('批准译文失败:', error)
    Message.error(error instanceof Error ? error.message : t('part_translate.approve_failed'))
  } finally {
    approving.value = false
  }
}

function openSuggest() {
  suggestText.value = draft.value
  suggestVisible.value = true
}

async function submitSuggestion(): Promise<boolean> {
  const entry = selected.value
  const currentPartId = partId.value
  const currentLang = language.value
  if (!entry || !currentPartId) return false
  const text = suggestText.value.trim()
  if (!text) {
    Message.error(t('part_translate.suggestion_required'))
    return false
  }
  suggesting.value = true
  try {
    const created = await saveSuggestion(currentPartId, currentLang, entry.key, text)
    if (partId.value === currentPartId && language.value === currentLang) {
      entry.suggestionCount += 1
      if (selectedKey.value === entry.key) {
        suggestions.value = [...suggestions.value, created]
      }
    }
    Message.success(t('part_translate.suggestion_submitted'))
    return true
  } catch (error) {
    console.error('提交建议失败:', error)
    Message.error(error instanceof Error ? error.message : t('part_translate.submit_failed'))
    return false
  } finally {
    suggesting.value = false
  }
}

async function handleAcceptSuggestion(item: TranslationSuggestion) {
  const entry = selected.value
  const currentPartId = partId.value
  const currentLang = language.value
  if (!entry || !currentPartId) return
  suggestionBusyId.value = item.id
  try {
    await acceptSuggestion(currentPartId, currentLang, entry.key, item.id)
    if (partId.value !== currentPartId || language.value !== currentLang) {
      return
    }
    entry.target = item.text
    entry.approved = true
    entry.suggestionCount = Math.max(0, entry.suggestionCount - 1)
    if (selectedKey.value === entry.key) {
      draft.value = item.text
      suggestions.value = suggestions.value.filter((s) => s.id !== item.id)
    }
    languageRows.value = await partLanguageProgress(currentPartId)
    Message.success(t('part_translate.suggestion_accepted'))
  } catch (error) {
    console.error('采纳建议失败:', error)
    Message.error(error instanceof Error ? error.message : t('part_translate.suggestion_action_failed'))
  } finally {
    suggestionBusyId.value = null
  }
}

async function handleRejectSuggestion(item: TranslationSuggestion) {
  const entry = selected.value
  const currentPartId = partId.value
  const currentLang = language.value
  if (!entry || !currentPartId) return
  suggestionBusyId.value = item.id
  try {
    await rejectSuggestion(currentPartId, currentLang, entry.key, item.id)
    if (partId.value !== currentPartId || language.value !== currentLang) {
      return
    }
    entry.suggestionCount = Math.max(0, entry.suggestionCount - 1)
    if (selectedKey.value === entry.key) {
      suggestions.value = suggestions.value.filter((s) => s.id !== item.id)
    }
    Message.success(t('part_translate.suggestion_rejected'))
  } catch (error) {
    console.error('驳回建议失败:', error)
    Message.error(error instanceof Error ? error.message : t('part_translate.suggestion_action_failed'))
  } finally {
    suggestionBusyId.value = null
  }
}
</script>

<template>
  <div class="translate">
    <a-spin :loading="loading" class="translate__spin">
      <a-result v-if="loadError" status="error" :title="loadError">
        <template #extra>
          <a-button type="primary" @click="load">{{ $t('common.retry') }}</a-button>
        </template>
      </a-result>

      <template v-else-if="part">
        <div class="translate__header">
          <div>
            <a-typography-title :heading="5" style="margin: 0">
              <router-link
                :to="{ name: 'part-language', params: { slug: projectSlug, partSlug, lang: toLangSegment(language) } }"
                class="translate__part-link"
              >
                {{ part.projectName }} / {{ part.name }}
              </router-link>
            </a-typography-title>
            <a-typography-text type="secondary">{{ part.namespace }}</a-typography-text>
          </div>
          <a-space wrap>
            <a-select
              :model-value="language"
              class="translate__lang-select"
              @change="(val) => changeLanguage(val)"
            >
              <a-option v-for="row in languageOptions" :key="row.code" :value="row.code">
                <div class="translate__lang-option">
                  <span>{{ row.name }}</span>
                  <span class="translate__lang-percent">{{ row.translatedPercent }}%</span>
                </div>
              </a-option>
            </a-select>
            <a-popover
              :title="$t('part_translate.progress_by_language')"
              trigger="click"
              position="br"
              :content-style="{ width: '360px' }"
            >
              <a-button>{{ $t('part_translate.progress') }}</a-button>
              <template #content>
                <LanguageProgress :rows="languageRows" />
              </template>
            </a-popover>
            <a-button @click="exportJson">{{ $t('part_language.export_json') }}</a-button>
          </a-space>
        </div>

        <a-spin :loading="entriesLoading" class="translate__spin">
          <div v-if="selected" class="translate__panel">
            <div class="translate__key-row">
              <a-typography-text class="translate__key" code>{{ selected.key }}</a-typography-text>
              <a-tag v-if="selected.approved" color="green" size="small">{{ $t('part_translate.approved') }}</a-tag>
            </div>

            <div class="translate__field">
              <div class="translate__field-head">
                <span class="translate__field-label">{{ $t('part_translate.field_template', { lang: part.referenceLanguage }) }}</span>
                <a-button size="mini" type="text" @click="copyToDraft(selected.source)">
                  {{ $t('part_translate.copy') }}
                </a-button>
              </div>
              <div class="translate__block">{{ selected.source }}</div>
            </div>

            <div v-if="showPrimaryBlock" class="translate__field">
              <div class="translate__field-head">
                <span class="translate__field-label">{{ $t('part_translate.field_primary', { lang: primaryLanguage }) }}</span>
                <a-button
                  v-if="selected.primary"
                  size="mini"
                  type="text"
                  @click="copyToDraft(selected.primary)"
                >
                  {{ $t('part_translate.copy') }}
                </a-button>
              </div>
              <div class="translate__block" :class="{ 'translate__block--empty': !selected.primary }">
                {{ selected.primary || $t('part_translate.no_primary') }}
              </div>
            </div>

            <div class="translate__field">
              <div class="translate__field-head">
                <span class="translate__field-label">{{ $t('part_translate.field_current', { lang: language }) }}</span>
                <span class="translate__counter">
                  {{ $t('part_translate.char_count', { source: selected.source.length, target: draft.length }) }}
                </span>
              </div>
              <a-textarea
                v-model="draft"
                :auto-size="{ minRows: 3 }"
                :placeholder="$t('part_translate.draft_placeholder')"
              />
            </div>

            <a-alert
              v-for="warning in formatWarnings"
              :key="warning.kind"
              type="warning"
              class="translate__warning"
            >
              {{ $t(`part_translate.warn_${warning.kind}`) }}
            </a-alert>

            <div class="translate__actions">
              <a-tooltip :content="$t('part_translate.save_and_next_tip')">
                <a-button type="primary" :loading="saving" @click="saveAndNext">{{ $t('part_translate.save_and_next') }}</a-button>
              </a-tooltip>
              <a-tooltip :content="$t('part_translate.save_and_stay_tip')">
                <a-button :loading="saving" @click="saveAndStay">{{ $t('part_translate.save_and_stay') }}</a-button>
              </a-tooltip>
              <a-button
                v-if="part.canApprove"
                status="success"
                :loading="approving || saving"
                :disabled="!canClickApprove"
                @click="approve"
              >
                {{ $t('part_translate.approve') }}
              </a-button>
              <a-button @click="openSuggest">{{ $t('part_translate.suggest') }}</a-button>
              <a-button @click="confirmDiscardDraft(moveToNextUntranslated)">{{ $t('part_translate.skip') }}</a-button>
            </div>

            <div v-if="suggestionsLoading || suggestions.length > 0" class="translate__suggestions">
              <div class="translate__suggestions-title">
                {{ $t('part_translate.suggestions_title', { count: suggestions.length }) }}
              </div>
              <a-spin :loading="suggestionsLoading" class="translate__spin">
                <div v-for="item in suggestions" :key="item.id" class="translate__suggestion-item">
                  <div class="translate__suggestion-main">
                    <div class="translate__suggestion-text">{{ item.text }}</div>
                    <div class="translate__suggestion-meta">
                      {{ item.displayName }} (@{{ item.username }}) · {{ formatDate(item.createdAt, localeStore.current.bcp47) }}
                    </div>
                  </div>
                  <a-space v-if="part.canApprove" size="small">
                    <a-button
                      size="mini"
                      type="primary"
                      status="success"
                      :loading="suggestionBusyId === item.id"
                      :disabled="suggestionBusyId !== null && suggestionBusyId !== item.id"
                      @click="handleAcceptSuggestion(item)"
                    >
                      {{ $t('part_translate.accept_suggestion') }}
                    </a-button>
                    <a-button
                      size="mini"
                      status="danger"
                      :loading="suggestionBusyId === item.id"
                      :disabled="suggestionBusyId !== null && suggestionBusyId !== item.id"
                      @click="handleRejectSuggestion(item)"
                    >
                      {{ $t('part_translate.reject_suggestion') }}
                    </a-button>
                  </a-space>
                </div>
              </a-spin>
            </div>
          </div>
          <a-empty v-else :description="$t('part_translate.select_entry_hint')" />

          <div class="translate__list">
            <div class="translate__toolbar">
              <a-radio-group v-model="filterMode" type="button" size="small" class="translate__filters">
                <a-radio value="all">{{ $t('part_translate.filter_all') }}</a-radio>
                <a-radio value="untranslated">{{ $t('part_translate.filter_untranslated') }}</a-radio>
                <a-radio value="unapproved">{{ $t('part_translate.filter_unapproved') }}</a-radio>
                <a-radio value="approved">{{ $t('part_translate.filter_approved') }}</a-radio>
              </a-radio-group>
              <a-input-search
                v-model="keyword"
                size="small"
                class="translate__search"
                :placeholder="$t('part_translate.search_placeholder')"
                allow-clear
              />
            </div>

            <a-empty v-if="filteredEntries.length === 0" :description="$t('part_translate.no_matching_entries')" />
            <a-scrollbar v-else class="translate__scroll">
              <div
                v-for="entry in filteredEntries"
                :key="entry.key"
                class="translate__entry"
                :class="{ 'translate__entry--active': entry.key === selectedKey }"
                @click="selectEntry(entry)"
              >
                <div class="translate__entry-head">
                  <span class="translate__entry-key">{{ entry.key }}</span>
                  <a-tag v-if="entry.suggestionCount > 0" size="small" color="arcoblue">
                    {{ entry.suggestionCount }}
                  </a-tag>
                </div>
                <div class="translate__entry-text">{{ entry.target || entry.source }}</div>
                <icon-check-circle-fill v-if="entry.approved" class="translate__entry-approved" />
                <icon-check-circle-fill v-else-if="entry.target" class="translate__entry-done" />
              </div>
            </a-scrollbar>
          </div>
        </a-spin>
      </template>
    </a-spin>

    <a-modal
      v-model:visible="suggestVisible"
      :title="$t('part_translate.suggest_title')"
      :ok-loading="suggesting"
      :on-before-ok="submitSuggestion"
    >
      <a-typography-text type="secondary">
        {{ $t('part_translate.suggest_hint') }}
      </a-typography-text>
      <a-textarea v-model="suggestText" :auto-size="{ minRows: 3 }" :placeholder="$t('part_translate.suggest_placeholder')" />
    </a-modal>
  </div>
</template>

<style scoped lang="scss">
.translate {
  &__spin {
    width: 100%;
  }

  &__header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    margin-bottom: 16px;
  }

  &__part-link {
    color: var(--color-text-1);
    text-decoration: none;

    &:hover {
      color: rgb(var(--primary-6));
    }
  }

  &__lang-select {
    width: 240px;
  }

  &__lang-option {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    width: 100%;
  }

  &__lang-percent {
    color: rgb(var(--success-6));
    flex-shrink: 0;
  }

  &__panel {
    display: flex;
    flex-direction: column;
    gap: 12px;
    margin-bottom: 20px;
    padding: 16px;
    border-radius: 6px;
    background-color: var(--color-bg-2);
    border: 1px solid var(--color-border-2);
  }

  &__key-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  &__field-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 6px;
  }

  &__field-label {
    color: var(--color-text-2);
    font-size: 13px;
  }

  &__counter {
    color: var(--color-text-3);
    font-size: 12px;
  }

  &__block {
    padding: 10px 12px;
    border-radius: 4px;
    background-color: var(--color-fill-2);
    border: 1px solid var(--color-border-2);
    color: var(--color-text-1);
    white-space: pre-wrap;
    word-break: break-word;

    &--empty {
      color: var(--color-text-3);
    }
  }

  &__warning {
    padding: 6px 12px;
  }

  &__actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  &__suggestions {
    padding-top: 12px;
    border-top: 1px solid var(--color-border-2);
  }

  &__suggestions-title {
    font-size: 13px;
    font-weight: 500;
    color: var(--color-text-2);
    margin-bottom: 8px;
  }

  &__suggestion-item {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 8px 10px;
    border-radius: 4px;
    background-color: var(--color-fill-1);
    border: 1px solid var(--color-border-2);
    margin-bottom: 6px;

    &:last-child {
      margin-bottom: 0;
    }
  }

  &__suggestion-main {
    min-width: 0;
    flex: 1;
  }

  &__suggestion-text {
    color: var(--color-text-1);
    word-break: break-word;
  }

  &__suggestion-meta {
    color: var(--color-text-3);
    font-size: 12px;
    margin-top: 2px;
  }

  &__list {
    border: 1px solid var(--color-border-2);
    border-radius: 6px;
    background-color: var(--color-bg-2);
  }

  &__scroll {
    max-height: 40vh;
  }

  &__toolbar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px;
    border-bottom: 1px solid var(--color-border-2);
  }

  &__filters {
    flex-shrink: 0;
    white-space: nowrap;
  }

  &__search {
    flex: 1;
    min-width: 180px;
  }

  &__entry {
    position: relative;
    padding: 8px 36px 8px 12px;
    cursor: pointer;
    border-bottom: 1px solid var(--color-border-2);

    &:hover {
      background-color: var(--color-fill-1);
    }

    &--active {
      background-color: var(--color-fill-2);
    }
  }

  &__entry-head {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  &__entry-key {
    font-size: 12px;
    color: var(--color-text-3);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  &__entry-text {
    color: var(--color-text-1);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  &__entry-done {
    position: absolute;
    right: 10px;
    top: 50%;
    transform: translateY(-50%);
    color: rgb(var(--primary-6));
  }

  &__entry-approved {
    position: absolute;
    right: 10px;
    top: 50%;
    transform: translateY(-50%);
    color: rgb(var(--success-6));
  }
}
</style>
