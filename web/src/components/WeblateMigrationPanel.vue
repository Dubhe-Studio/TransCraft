<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import {
  latestWeblateMigration,
  probeWeblate,
  retryWeblateMigration,
  startWeblateMigration,
  weblateMigrationTask,
} from '../api/migration'
import { useSiteStore } from '../stores/site'
import type {
  MigrationItemStatus,
  MigrationTaskStatus,
  WeblateConflictPolicy,
  WeblateMigrationTask,
  WeblateProbeResult,
  WeblateProjectPreview,
} from '../api/types'

const emit = defineEmits<{
  completed: []
}>()

const { t } = useI18n()
const router = useRouter()
const site = useSiteStore()

const step = ref(1)
const probing = ref(false)
const starting = ref(false)
const probeResult = ref<WeblateProbeResult | null>(null)
const selectedComponents = ref<string[]>([])
const task = ref<WeblateMigrationTask | null>(null)
const latestTask = ref<WeblateMigrationTask | null>(null)
const pollError = ref(false)

const connectForm = reactive({
  baseUrl: '',
  apiToken: '',
})

const optionsForm = reactive<{
  includeApproved: boolean
  includeSuggestions: boolean
  includeUsers: boolean
  preferWeblateTranslations: boolean
  conflictPolicy: WeblateConflictPolicy
}>({
  includeApproved: true,
  includeSuggestions: true,
  includeUsers: true,
  preferWeblateTranslations: true,
  conflictPolicy: 'skip',
})

const retryVisible = ref(false)
const retryToken = ref('')
const retrying = ref(false)

let pollTimer: ReturnType<typeof setInterval> | undefined
let pollSeq = 0
let isUnmounted = false
let hasInteracted = false

function stopPolling() {
  if (pollTimer !== undefined) {
    clearInterval(pollTimer)
    pollTimer = undefined
  }
  pollSeq += 1
}

async function finishIfTerminal(current: WeblateMigrationTask) {
  if (current.status === 'running') return
  stopPolling()
  await site.loadFollowed()
  if (isUnmounted) return
  emit('completed')
}

function startPolling(taskId: string) {
  stopPolling()
  if (isUnmounted) return
  pollError.value = false
  const seq = pollSeq
  let inFlight = false
  pollTimer = setInterval(async () => {
    if (inFlight || isUnmounted || seq !== pollSeq) return
    inFlight = true
    try {
      const next = await weblateMigrationTask(taskId)
      if (isUnmounted || seq !== pollSeq) return
      pollError.value = false
      task.value = next
      latestTask.value = next
      await finishIfTerminal(next)
    } catch (error) {
      if (isUnmounted || seq !== pollSeq) return
      console.error('轮询迁移进度失败:', error)
      pollError.value = true
      Message.error(error instanceof Error ? error.message : t('migration.poll_failed'))
      stopPolling()
    } finally {
      inFlight = false
    }
  }, 600)
}

onMounted(async () => {
  try {
    const latest = await latestWeblateMigration()
    if (isUnmounted || hasInteracted || !latest) return
    latestTask.value = latest
    if (latest.status === 'running') {
      task.value = latest
      step.value = 3
      startPolling(latest.id)
    }
  } catch (error) {
    if (isUnmounted) return
    console.error('加载最近迁移任务失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.poll_failed'))
  }
})

onUnmounted(() => {
  isUnmounted = true
  stopPolling()
})

function validHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw.trim())
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
  } catch {
    return false
  }
}

async function handleProbe() {
  hasInteracted = true
  const baseUrl = connectForm.baseUrl.trim()
  const apiToken = connectForm.apiToken.trim()
  if (!validHttpUrl(baseUrl)) {
    Message.warning(t('migration.base_url_invalid'))
    return
  }
  if (!apiToken) {
    Message.warning(t('migration.api_token_required'))
    return
  }
  probing.value = true
  try {
    const result = await probeWeblate(baseUrl, apiToken)
    if (isUnmounted) return
    probeResult.value = result
    selectNewOnly()
    step.value = 2
    Message.success(t('migration.probe_success', { title: result.siteTitle, version: result.version }))
  } catch (error) {
    if (isUnmounted) return
    console.error('探测 Weblate 实例失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.probe_failed'))
  } finally {
    if (!isUnmounted) {
      probing.value = false
    }
  }
}

function componentTarget(projectSlug: string, componentSlug: string): string {
  return `${projectSlug}/${componentSlug}`
}

const totalComponents = computed(() =>
  probeResult.value?.projects.reduce((sum, p) => sum + p.components.length, 0) ?? 0,
)

function selectAll() {
  if (!probeResult.value) return
  selectedComponents.value = probeResult.value.projects.flatMap((p) =>
    p.components.map((c) => componentTarget(p.slug, c.slug)),
  )
}

function selectNewOnly() {
  if (!probeResult.value) return
  selectedComponents.value = probeResult.value.projects
    .filter((p) => !p.existsLocally)
    .flatMap((p) => p.components.map((c) => componentTarget(p.slug, c.slug)))
}

function clearSelection() {
  selectedComponents.value = []
}

function isProjectAllChecked(project: WeblateProjectPreview): boolean {
  if (project.components.length === 0) return false
  const set = new Set(selectedComponents.value)
  return project.components.every((c) => set.has(componentTarget(project.slug, c.slug)))
}

function isProjectIndeterminate(project: WeblateProjectPreview): boolean {
  const set = new Set(selectedComponents.value)
  const count = project.components.filter((c) => set.has(componentTarget(project.slug, c.slug))).length
  return count > 0 && count < project.components.length
}

function toggleProject(project: WeblateProjectPreview, checked: boolean | (string | number | boolean)[]) {
  const next = new Set(selectedComponents.value)
  const shouldCheck = Boolean(checked)
  for (const comp of project.components) {
    const target = componentTarget(project.slug, comp.slug)
    if (shouldCheck) {
      next.add(target)
    } else {
      next.delete(target)
    }
  }
  selectedComponents.value = [...next]
}

async function handleStartMigration() {
  hasInteracted = true
  if (selectedComponents.value.length === 0) {
    Message.warning(t('migration.select_at_least_one'))
    return
  }
  starting.value = true
  try {
    const created = await startWeblateMigration({
      baseUrl: connectForm.baseUrl.trim(),
      apiToken: connectForm.apiToken.trim(),
      components: selectedComponents.value,
      includeApproved: optionsForm.includeApproved,
      includeSuggestions: optionsForm.includeSuggestions,
      includeUsers: optionsForm.includeUsers,
      preferWeblateTranslations: optionsForm.preferWeblateTranslations,
      conflictPolicy: optionsForm.conflictPolicy,
    })
    if (isUnmounted) return
    task.value = created
    latestTask.value = created
    pollError.value = false
    step.value = 3
    if (created.status === 'running') {
      startPolling(created.id)
    } else {
      await finishIfTerminal(created)
    }
  } catch (error) {
    if (isUnmounted) return
    console.error('启动迁移任务失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.start_failed'))
  } finally {
    if (!isUnmounted) {
      starting.value = false
    }
  }
}

const progressPercent = computed(() => {
  if (!task.value || task.value.totalItems === 0) return 0
  return Number((task.value.completedItems / task.value.totalItems).toFixed(2))
})

const hasFailedItems = computed(() =>
  Boolean(task.value?.items.some((item) => item.status === 'failed')),
)

function taskStatusColor(status: MigrationTaskStatus): string {
  switch (status) {
    case 'running':
      return 'arcoblue'
    case 'completed':
      return 'green'
    case 'completed_with_errors':
      return 'orange'
    case 'failed':
      return 'red'
  }
}

function itemStatusColor(status: MigrationItemStatus): string {
  switch (status) {
    case 'pending':
      return 'gray'
    case 'running':
      return 'arcoblue'
    case 'done':
      return 'green'
    case 'skipped':
      return 'orange'
    case 'failed':
      return 'red'
  }
}

function viewLatestTask() {
  if (!latestTask.value) return
  hasInteracted = true
  task.value = latestTask.value
  pollError.value = false
  step.value = 3
  if (latestTask.value.status === 'running') {
    startPolling(latestTask.value.id)
  }
}

function resumePolling() {
  if (!task.value) return
  startPolling(task.value.id)
}

function openRetryModal() {
  retryToken.value = connectForm.apiToken.trim()
  retryVisible.value = true
}

async function submitRetry(): Promise<boolean> {
  if (!task.value) return false
  const token = retryToken.value.trim()
  if (!token) {
    Message.warning(t('migration.api_token_required'))
    return false
  }
  retrying.value = true
  try {
    const updated = await retryWeblateMigration(task.value.id, token)
    if (isUnmounted) return false
    task.value = updated
    latestTask.value = updated
    pollError.value = false
    Message.success(t('migration.retry_started'))
    if (updated.status === 'running') {
      startPolling(updated.id)
    } else {
      await finishIfTerminal(updated)
    }
    return true
  } catch (error) {
    if (isUnmounted) return false
    console.error('重试迁移失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.retry_failed_error'))
    return false
  } finally {
    if (!isUnmounted) {
      retrying.value = false
    }
  }
}

function resetWizard() {
  stopPolling()
  step.value = 1
  task.value = null
  probeResult.value = null
  selectedComponents.value = []
  connectForm.apiToken = ''
  retryToken.value = ''
  pollError.value = false
}
</script>

<template>
  <div class="migration">
    <a-steps :current="step" class="migration__steps">
      <a-step>{{ $t('migration.step_connect') }}</a-step>
      <a-step>{{ $t('migration.step_select') }}</a-step>
      <a-step>{{ $t('migration.step_execute') }}</a-step>
    </a-steps>

    <template v-if="step === 1">
      <a-alert type="info" class="migration__alert" :title="$t('migration.intro_title')">
        {{ $t('migration.intro_desc') }}
      </a-alert>

      <a-form :model="connectForm" layout="vertical" class="migration__form" @submit-success="handleProbe">
        <a-form-item field="baseUrl" :label="$t('migration.base_url')" required>
          <a-input
            v-model="connectForm.baseUrl"
            :placeholder="$t('migration.base_url_placeholder')"
            allow-clear
          />
        </a-form-item>
        <a-form-item field="apiToken" :label="$t('migration.api_token')" required>
          <a-input-password
            v-model="connectForm.apiToken"
            :placeholder="$t('migration.api_token_placeholder')"
            allow-clear
          />
        </a-form-item>
        <a-form-item>
          <a-button type="primary" html-type="submit" :loading="probing">
            {{ $t('migration.probe_submit') }}
          </a-button>
        </a-form-item>
      </a-form>

      <a-card v-if="latestTask" class="migration__latest" :title="$t('migration.latest_title')">
        <div class="migration__latest-body">
          <div class="migration__latest-meta">
            <a-tag :color="taskStatusColor(latestTask.status)">
              {{ $t(`migration.status_${latestTask.status}`) }}
            </a-tag>
            <span>
              {{
                $t('migration.latest_summary', {
                  url: latestTask.sourceUrl,
                  projects: latestTask.importedProjects,
                  parts: latestTask.importedParts,
                  strings: latestTask.importedStrings,
                })
              }}
            </span>
          </div>
          <a-button size="small" @click="viewLatestTask">{{ $t('migration.view_latest') }}</a-button>
        </div>
      </a-card>
    </template>

    <template v-else-if="step === 2 && probeResult">
      <a-alert type="success" class="migration__alert">
        {{
          $t('migration.site_summary', {
            title: probeResult.siteTitle,
            version: probeResult.version,
            projects: probeResult.projects.length,
            components: totalComponents,
            users: probeResult.userCount,
          })
        }}
      </a-alert>

      <div class="migration__section-head">
        <a-typography-title :heading="6" class="migration__scope-heading">
          {{ $t('migration.scope_title') }}
        </a-typography-title>
        <a-space size="small" wrap>
          <a-button size="mini" @click="selectAll">{{ $t('migration.select_all') }}</a-button>
          <a-button size="mini" @click="selectNewOnly">{{ $t('migration.select_new_only') }}</a-button>
          <a-button size="mini" @click="clearSelection">{{ $t('migration.clear_selection') }}</a-button>
        </a-space>
      </div>

      <div class="migration__projects">
        <a-card v-for="project in probeResult.projects" :key="project.slug" class="migration__project-card">
          <template #title>
            <div class="migration__project-title">
              <a-checkbox
                :model-value="isProjectAllChecked(project)"
                :indeterminate="isProjectIndeterminate(project)"
                @change="(checked) => toggleProject(project, checked)"
              >
                {{ project.name }}
              </a-checkbox>
              <a-tag size="small">{{ project.slug }}</a-tag>
              <a-tag v-if="project.existsLocally" size="small" color="orange">
                {{ $t('migration.exists_locally') }}
              </a-tag>
            </div>
          </template>
          <template #extra>
            <a-typography-text type="secondary">
              {{ $t('migration.reference_lang', { lang: project.referenceLanguage }) }}
            </a-typography-text>
          </template>

          <a-checkbox-group v-model="selectedComponents" class="migration__components">
            <div v-for="comp in project.components" :key="comp.slug" class="migration__component-row">
              <a-checkbox :value="componentTarget(project.slug, comp.slug)">
                <span class="migration__component-name">{{ comp.name }}</span>
                <a-typography-text type="secondary" code class="migration__component-slug">
                  {{ comp.slug }}
                </a-typography-text>
              </a-checkbox>
              <a-typography-text type="secondary" class="migration__component-meta">
                {{
                  $t('migration.component_meta', {
                    branch: comp.branch,
                    languages: comp.languageCount,
                    strings: comp.stringCount,
                  })
                }}
              </a-typography-text>
            </div>
          </a-checkbox-group>
        </a-card>
      </div>

      <a-typography-title :heading="6" class="migration__section-title">
        {{ $t('migration.options_title') }}
      </a-typography-title>

      <a-form :model="optionsForm" layout="vertical" class="migration__options">
        <a-form-item>
          <a-space direction="vertical">
            <a-checkbox v-model="optionsForm.includeApproved">{{ $t('migration.include_approved') }}</a-checkbox>
            <a-checkbox v-model="optionsForm.includeSuggestions">{{ $t('migration.include_suggestions') }}</a-checkbox>
            <a-checkbox v-model="optionsForm.includeUsers">{{ $t('migration.include_users') }}</a-checkbox>
            <a-checkbox v-model="optionsForm.preferWeblateTranslations">{{ $t('migration.prefer_weblate') }}</a-checkbox>
          </a-space>
        </a-form-item>
        <a-form-item :label="$t('migration.conflict_label')">
          <a-radio-group v-model="optionsForm.conflictPolicy">
            <a-radio value="skip">{{ $t('migration.conflict_skip') }}</a-radio>
            <a-radio value="overwrite">{{ $t('migration.conflict_overwrite') }}</a-radio>
          </a-radio-group>
        </a-form-item>
      </a-form>

      <a-space>
        <a-button :disabled="starting" @click="step = 1">{{ $t('migration.prev_step') }}</a-button>
        <a-button
          type="primary"
          :loading="starting"
          :disabled="selectedComponents.length === 0"
          @click="handleStartMigration"
        >
          {{ $t('migration.start_migration', { count: selectedComponents.length }) }}
        </a-button>
      </a-space>
    </template>

    <template v-else-if="step === 3 && task">
      <a-card class="migration__progress-card">
        <div class="migration__progress-head">
          <a-space>
            <a-tag :color="taskStatusColor(task.status)">
              {{ $t(`migration.status_${task.status}`) }}
            </a-tag>
            <a-typography-text type="secondary">
              {{ $t('migration.source_url_label', { url: task.sourceUrl }) }}
            </a-typography-text>
          </a-space>
          <a-typography-text type="secondary">
            {{ task.completedItems }} / {{ task.totalItems }}
          </a-typography-text>
        </div>

        <a-progress :percent="progressPercent" class="migration__progress-bar" />

        <div class="migration__stats">
          <div class="migration__stat">
            <div class="migration__stat-value">{{ task.importedProjects }}</div>
            <div class="migration__stat-label">{{ $t('migration.stat_projects') }}</div>
          </div>
          <div class="migration__stat">
            <div class="migration__stat-value">{{ task.importedParts }}</div>
            <div class="migration__stat-label">{{ $t('migration.stat_parts') }}</div>
          </div>
          <div class="migration__stat">
            <div class="migration__stat-value">{{ task.importedStrings }}</div>
            <div class="migration__stat-label">{{ $t('migration.stat_strings') }}</div>
          </div>
          <div class="migration__stat">
            <div class="migration__stat-value">{{ task.importedSuggestions }}</div>
            <div class="migration__stat-label">{{ $t('migration.stat_suggestions') }}</div>
          </div>
          <div class="migration__stat">
            <div class="migration__stat-value">{{ task.importedUsers }}</div>
            <div class="migration__stat-label">{{ $t('migration.stat_users') }}</div>
          </div>
        </div>
      </a-card>

      <a-table :data="task.items" :pagination="{ pageSize: 20, hideOnSinglePage: true }" class="migration__table">
        <template #columns>
          <a-table-column :title="$t('migration.col_target')" data-index="name" />
          <a-table-column :title="$t('migration.col_status')" :width="110">
            <template #cell="{ record }">
              <a-tag :color="itemStatusColor((record as { status: MigrationItemStatus }).status)">
                {{ $t(`migration.item_${(record as { status: MigrationItemStatus }).status}`) }}
              </a-tag>
            </template>
          </a-table-column>
          <a-table-column :title="$t('migration.col_strings')" data-index="importedStrings" :width="100" />
          <a-table-column :title="$t('migration.col_suggestions')" data-index="importedSuggestions" :width="100" />
          <a-table-column :title="$t('migration.col_message')" data-index="message" />
        </template>
      </a-table>

      <a-space class="migration__footer-actions">
        <a-button type="primary" @click="router.push({ name: 'projects' })">
          {{ $t('migration.go_projects') }}
        </a-button>
        <a-button
          v-if="task.status === 'running' && pollError"
          @click="resumePolling"
        >
          {{ $t('migration.refresh_progress') }}
        </a-button>
        <a-button
          v-if="task.status !== 'running' && hasFailedItems"
          status="warning"
          @click="openRetryModal"
        >
          {{ $t('migration.retry_failed') }}
        </a-button>
        <a-button v-if="task.status !== 'running' || pollError" @click="resetWizard">
          {{ $t('migration.new_migration') }}
        </a-button>
      </a-space>
    </template>

    <a-modal
      v-model:visible="retryVisible"
      :title="$t('migration.retry_token_title')"
      :ok-loading="retrying"
      :on-before-ok="submitRetry"
    >
      <a-form :model="{ retryToken }" layout="vertical" @submit.prevent>
        <a-form-item :label="$t('migration.api_token')" required>
          <a-input-password v-model="retryToken" :placeholder="$t('migration.api_token_placeholder')" allow-clear />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped lang="scss">
.migration {
  &__steps {
    max-width: 720px;
    margin-bottom: 20px;
  }

  &__alert {
    margin-bottom: 16px;
  }

  &__form {
    max-width: 560px;
  }

  &__latest {
    margin-top: 12px;
  }

  &__latest-body {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
  }

  &__latest-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    color: var(--color-text-2);
  }

  &__section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 12px;
  }

  &__scope-heading {
    margin: 0;
  }

  &__section-title {
    margin: 16px 0 12px;
  }

  &__projects {
    display: flex;
    flex-direction: column;
    gap: 12px;
    width: 100%;
  }

  &__project-card {
    width: 100%;
  }

  &__project-title {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }

  &__components {
    display: flex;
    flex-direction: column;
    gap: 8px;
    width: 100%;
  }

  &__component-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 4px;
    background-color: var(--color-fill-1);
  }

  &__component-name {
    color: var(--color-text-1);
    font-weight: 500;
  }

  &__component-slug {
    margin-left: 8px;
  }

  &__component-meta {
    font-size: 12px;
  }

  &__options {
    max-width: 720px;
  }

  &__progress-card {
    margin-bottom: 16px;
  }

  &__progress-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 12px;
  }

  &__progress-bar {
    margin-bottom: 16px;
  }

  &__stats {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
    gap: 12px;
  }

  &__stat {
    padding: 10px 12px;
    border-radius: 4px;
    background-color: var(--color-fill-1);
    border: 1px solid var(--color-border-2);
  }

  &__stat-value {
    font-size: 20px;
    font-weight: 600;
    color: var(--color-text-1);
  }

  &__stat-label {
    font-size: 12px;
    color: var(--color-text-3);
    margin-top: 2px;
  }

  &__table {
    margin-bottom: 16px;
  }

  &__footer-actions {
    margin-top: 8px;
  }
}
</style>
