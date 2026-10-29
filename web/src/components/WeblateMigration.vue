<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import {
  checkWeblateConnection,
  startWeblateMigration,
  type WeblateConnectionInput,
  type WeblateMigrationContent,
  type WeblateMigrationInput,
  type WeblateMigrationJob,
  type WeblatePreview,
} from '../api/migration'
import { latestWeblateMigrationJob, weblateMigrationJob } from '../api/admin'
import { formatDate, formatNumber } from '../format'
import { useLocaleStore } from '../i18n'

const { t } = useI18n()
const localeStore = useLocaleStore()

const form = reactive<WeblateConnectionInput>({
  dataDirectory: '/app/data',
  host: '127.0.0.1',
  port: 5432,
  database: 'weblate',
  username: '',
  password: '',
  schema: 'public',
  sslMode: 'prefer',
})
const checking = ref(false)
const preview = ref<WeblatePreview | null>(null)
const selectedProjects = ref<string[]>([])
const selectAllProjects = ref(true)
const starting = ref(false)
const job = ref<WeblateMigrationJob | null>(null)
const jobLoading = ref(false)
let pollTimer: ReturnType<typeof setTimeout> | undefined
let checkRequest = 0
let jobRequest = 0

const hasErrors = computed(() => preview.value?.checks.some((check) => check.level === 'error') ?? true)
const selectedProjectRows = computed(() => {
  if (!preview.value) return []
  return selectAllProjects.value
    ? preview.value.projects
    : preview.value.projects.filter((project) => selectedProjects.value.includes(project.externalId))
})
const scopeForm = reactive({})
const contents = ref<WeblateMigrationContent[]>([
  'translations',
  'suggestions',
  'comments',
  'reviews',
  'glossary',
  'memory',
  'members',
])
const conflictStrategy = ref<WeblateMigrationInput['conflictStrategy']>('skip')
const contentOptions: { value: WeblateMigrationContent; labelKey: string }[] = [
  { value: 'translations', labelKey: 'migration.content_translations' },
  { value: 'suggestions', labelKey: 'migration.content_suggestions' },
  { value: 'comments', labelKey: 'migration.content_comments' },
  { value: 'reviews', labelKey: 'migration.content_reviews' },
  { value: 'glossary', labelKey: 'migration.content_glossary' },
  { value: 'memory', labelKey: 'migration.content_memory' },
  { value: 'members', labelKey: 'migration.content_members' },
]

function connectionInput(): WeblateConnectionInput {
  return {
    ...form,
    dataDirectory: form.dataDirectory.trim(),
    host: form.host.trim(),
    database: form.database.trim(),
    username: form.username.trim(),
    schema: form.schema.trim(),
  }
}

function validConnection(): boolean {
  const input = connectionInput()
  if (!input.dataDirectory.startsWith('/')) {
    Message.error(t('migration.data_directory_invalid'))
    return false
  }
  if (!input.host || !input.database || !input.username || !input.password) {
    Message.error(t('migration.connection_required'))
    return false
  }
  if (!Number.isInteger(input.port) || input.port < 1 || input.port > 65535) {
    Message.error(t('migration.port_invalid'))
    return false
  }
  if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(input.schema)) {
    Message.error(t('migration.schema_invalid'))
    return false
  }
  return true
}

async function checkConnection() {
  if (!validConnection()) return
  checking.value = true
  const request = ++checkRequest
  stopPolling()
  preview.value = null
  job.value = null
  try {
    const result = await checkWeblateConnection(connectionInput())
    if (request !== checkRequest) return
    preview.value = result
    selectedProjects.value = result.projects.map((project) => project.externalId)
    selectAllProjects.value = true
  } catch (error) {
    if (request !== checkRequest) return
    console.error('检查 Weblate 连接失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.check_failed'))
  } finally {
    if (request === checkRequest) checking.value = false
  }
}

function onSelectAllChange(selected: string | number | boolean) {
  selectAllProjects.value = Boolean(selected)
}

function stopPolling() {
  jobRequest += 1
  if (pollTimer !== undefined) {
    clearTimeout(pollTimer)
    pollTimer = undefined
  }
}

function schedulePoll(id: string) {
  pollTimer = setTimeout(() => refreshJob(id), 800)
}

async function refreshJob(id: string) {
  const request = ++jobRequest
  jobLoading.value = true
  try {
    const result = await weblateMigrationJob(id)
    if (request !== jobRequest) return
    job.value = result
    if (result.status === 'queued' || result.status === 'running') {
      schedulePoll(id)
    }
  } catch (error) {
    console.error('读取 Weblate 迁移任务失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.job_load_failed'))
  } finally {
    if (request === jobRequest) jobLoading.value = false
  }
}

async function startMigration() {
  stopPolling()
  if (!preview.value || hasErrors.value || selectedProjectRows.value.length === 0 || contents.value.length === 0) return
  starting.value = true
  try {
    const created = await startWeblateMigration({
      projectIds: selectedProjectRows.value.map((project) => project.externalId),
      contents: [...contents.value],
      conflictStrategy: conflictStrategy.value,
    })
    job.value = created
    schedulePoll(created.id)
  } catch (error) {
    console.error('启动 Weblate 迁移失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.start_failed'))
  } finally {
    starting.value = false
  }
}

function jobStatusColor(status: WeblateMigrationJob['status']): string {
  if (status === 'completed') return 'green'
  if (status === 'failed') return 'red'
  return 'arcoblue'
}

async function loadLatestJob() {
  const request = ++jobRequest
  try {
    const latest = await latestWeblateMigrationJob()
    if (request !== jobRequest) return
    job.value = latest
    if (latest && (latest.status === 'queued' || latest.status === 'running')) {
      schedulePoll(latest.id)
    }
  } catch (error) {
    if (request !== jobRequest) return
    console.error('恢复 Weblate 迁移任务失败:', error)
    Message.error(error instanceof Error ? error.message : t('migration.job_load_failed'))
  }
}

onMounted(loadLatestJob)

onBeforeUnmount(() => {
  checkRequest += 1
  stopPolling()
})
</script>

<template>
  <div class="migration">
    <a-spin :loading="checking" class="migration__spin">
    <a-alert type="info" class="migration__notice">
      {{ $t('migration.description') }}
      <a-link href="https://docs.weblate.org/en/latest/admin/backup.html" target="_blank">
        {{ $t('migration.official_backup_docs') }}
      </a-link>
    </a-alert>

    <a-form :model="form" layout="vertical" class="migration__connection" @submit-success="checkConnection">
      <a-form-item field="dataDirectory" :label="$t('migration.data_directory')" required :extra="$t('migration.data_directory_hint')">
        <a-input id="weblate-data-directory" v-model="form.dataDirectory" placeholder="/app/data" />
      </a-form-item>
      <div class="migration__grid">
        <a-form-item field="host" :label="$t('migration.host')" required>
          <a-input v-model="form.host" placeholder="database.example.com" />
        </a-form-item>
        <a-form-item field="port" :label="$t('migration.port')" required>
          <a-input-number v-model="form.port" :min="1" :max="65535" :precision="0" />
        </a-form-item>
        <a-form-item field="database" :label="$t('migration.database')" required>
          <a-input v-model="form.database" placeholder="weblate" />
        </a-form-item>
        <a-form-item field="username" :label="$t('migration.username')" required>
          <a-input id="weblate-username" v-model="form.username" autocomplete="username" />
        </a-form-item>
        <a-form-item field="password" :label="$t('migration.password')" required :extra="$t('migration.password_hint')">
          <a-input-password id="weblate-password" v-model="form.password" autocomplete="new-password" />
        </a-form-item>
        <a-form-item field="schema" :label="$t('migration.schema')" required>
          <a-input v-model="form.schema" placeholder="public" />
        </a-form-item>
        <a-form-item :label="$t('migration.ssl_mode')" required>
          <a-select v-model="form.sslMode">
            <a-option value="disable">disable</a-option>
            <a-option value="prefer">prefer</a-option>
            <a-option value="require">require</a-option>
            <a-option value="verify-ca">verify-ca</a-option>
            <a-option value="verify-full">verify-full</a-option>
          </a-select>
        </a-form-item>
      </div>
      <a-button type="primary" html-type="submit" :loading="checking">
        {{ $t('migration.check_connection') }}
      </a-button>
    </a-form>

    <template v-if="preview">
      <a-divider />
      <a-descriptions :column="3" :title="$t('migration.preview_title')">
        <a-descriptions-item :label="$t('migration.weblate_version')">{{ preview.weblateVersion }}</a-descriptions-item>
        <a-descriptions-item :label="$t('migration.projects')">{{ formatNumber(preview.projectCount, localeStore.current.bcp47) }}</a-descriptions-item>
        <a-descriptions-item :label="$t('migration.parts')">{{ formatNumber(preview.partCount, localeStore.current.bcp47) }}</a-descriptions-item>
        <a-descriptions-item :label="$t('migration.users')">{{ formatNumber(preview.userCount, localeStore.current.bcp47) }}</a-descriptions-item>
      </a-descriptions>

      <div class="migration__checks">
        <a-alert
          v-for="(check, index) in preview.checks"
          :key="index"
          :type="check.level === 'error' ? 'error' : check.level"
          :show-icon="true"
        >
          {{ check.message }}
        </a-alert>
      </div>

      <a-form :model="scopeForm" layout="vertical" class="migration__scope" @submit-success="startMigration">
        <a-form-item :label="$t('migration.project_scope')" required>
          <a-radio-group :model-value="selectAllProjects" type="button" @change="onSelectAllChange">
            <a-radio :value="true">{{ $t('migration.all_projects') }}</a-radio>
            <a-radio :value="false">{{ $t('migration.selected_projects') }}</a-radio>
          </a-radio-group>
          <a-select
            v-if="!selectAllProjects"
            v-model="selectedProjects"
            multiple
            :placeholder="$t('migration.select_projects')"
            class="migration__project-select"
          >
            <a-option v-for="project in preview.projects" :key="project.externalId" :value="project.externalId">
              {{ project.name }} ({{ project.slug }})
            </a-option>
          </a-select>
        </a-form-item>

        <a-table :data="selectedProjectRows" :pagination="false" row-key="externalId" size="small">
          <template #columns>
            <a-table-column :title="$t('migration.project')" data-index="name" />
            <a-table-column :title="$t('migration.parts')" data-index="parts" />
            <a-table-column :title="$t('migration.languages')" data-index="languages" />
            <a-table-column :title="$t('migration.strings')" data-index="strings" />
            <a-table-column :title="$t('migration.conflict')">
              <template #cell="{ record }">
                <a-tag v-if="record.conflict" color="orange">{{ $t('migration.conflict_existing') }}</a-tag>
                <span v-else>{{ $t('migration.conflict_none') }}</span>
              </template>
            </a-table-column>
          </template>
        </a-table>

        <a-form-item :label="$t('migration.contents')" required>
          <a-checkbox-group v-model="contents">
            <a-space wrap>
              <a-checkbox v-for="option in contentOptions" :key="option.value" :value="option.value">
                {{ $t(option.labelKey) }}
              </a-checkbox>
            </a-space>
          </a-checkbox-group>
        </a-form-item>
        <a-form-item :label="$t('migration.conflict_strategy')" required :extra="$t('migration.conflict_hint')">
          <a-radio-group v-model="conflictStrategy">
            <a-radio value="skip">{{ $t('migration.conflict_skip') }}</a-radio>
            <a-radio value="merge">{{ $t('migration.conflict_merge') }}</a-radio>
          </a-radio-group>
        </a-form-item>
        <a-button
          type="primary"
          html-type="submit"
          :loading="starting"
          :disabled="hasErrors || selectedProjectRows.length === 0 || contents.length === 0"
        >
          {{ $t('migration.start') }}
        </a-button>
      </a-form>
    </template>

    <a-card v-if="job" class="migration__job" :title="$t('migration.job_title')">
      <template #extra>
        <a-button size="small" :loading="jobLoading" @click="refreshJob(job.id)">{{ $t('migration.refresh_job') }}</a-button>
      </template>
      <a-space class="migration__job-meta" wrap>
        <a-tag :color="jobStatusColor(job.status)">{{ $t(`migration.status_${job.status}`) }}</a-tag>
        <span>{{ job.stage }}</span>
        <span>{{ formatDate(job.createdAt, localeStore.current.bcp47) }}</span>
      </a-space>
      <a-progress :percent="job.progress / 100" :status="job.status === 'failed' ? 'danger' : undefined" />
      <p>{{ $t('migration.job_counts', { processed: job.processed, total: job.total }) }}</p>
      <p>{{ $t('migration.job_results', { imported: job.imported, skipped: job.skipped, failed: job.failed }) }}</p>
      <a-alert v-if="job.error" type="error">{{ job.error }}</a-alert>
    </a-card>
    </a-spin>
  </div>
</template>

<style scoped lang="scss">
.migration {
  max-width: 900px;

  &__notice,
  &__checks,
  &__scope,
  &__job {
    margin-bottom: 20px;
  }

  &__connection {
    margin-top: 20px;
  }

  &__grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    column-gap: 20px;
  }

  &__checks {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  &__project-select {
    width: 100%;
    margin-top: 12px;
  }

  &__job {
    margin-top: 20px;
  }

  &__job-meta {
    margin-bottom: 16px;
  }
}

@media (max-width: 640px) {
  .migration__grid {
    grid-template-columns: 1fr;
  }
}
</style>
