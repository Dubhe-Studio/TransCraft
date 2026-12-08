<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { adminGitConfig, updateAdminGitConfig } from '../api/admin'
import type { GitAdminConfig, GitPushMode } from '../api/types'

const { t } = useI18n()

const loading = ref(true)
const saving = ref(false)
const loadError = ref('')
const config = ref<GitAdminConfig | null>(null)
let unmounted = false

const form = reactive({
  authorName: '',
  authorEmail: '',
  githubToken: '',
  clearToken: false,
  pushMode: 'direct' as GitPushMode,
  prUseFork: false,
  forkOwner: '',
  prBranchPrefix: 'transcraft',
})

function applyConfig(next: GitAdminConfig) {
  config.value = next
  form.authorName = next.authorName
  form.authorEmail = next.authorEmail
  form.githubToken = ''
  form.clearToken = false
  form.pushMode = next.pushMode === 'pr' ? 'pr' : 'direct'
  form.prUseFork = next.prUseFork
  form.forkOwner = next.forkOwner
  form.prBranchPrefix = next.prBranchPrefix || 'transcraft'
}

const sourceLabel = computed(() =>
  config.value?.source === 'database' ? t('git_config.source_db') : t('git_config.source_file'),
)

const tokenStatusColor = computed(() => {
  if (!config.value?.hasToken) {
    return 'gray'
  }
  return config.value.tokenSource === 'database' ? 'green' : 'blue'
})

const tokenStatusLabel = computed(() => {
  if (!config.value?.hasToken) {
    return t('git_config.token_unset')
  }
  return config.value.tokenSource === 'database'
    ? t('git_config.token_source_db')
    : t('git_config.token_source_file')
})

function handleTokenInput(value: string) {
  form.githubToken = value
  if (value !== '') {
    form.clearToken = false
  }
}

function markClearToken() {
  form.githubToken = ''
  form.clearToken = true
}

async function loadConfig() {
  loading.value = true
  loadError.value = ''
  try {
    const data = await adminGitConfig()
    if (unmounted) return
    applyConfig(data)
  } catch (error) {
    if (unmounted) return
    console.error('读取全局 Git 配置失败:', error)
    loadError.value = error instanceof Error ? error.message : t('git_config.load_failed')
  } finally {
    if (!unmounted) {
      loading.value = false
    }
  }
}

async function save() {
  if (saving.value) return
  saving.value = true
  try {
    const trimmedToken = form.githubToken.trim()
    const saved = await updateAdminGitConfig({
      authorName: form.authorName.trim(),
      authorEmail: form.authorEmail.trim(),
      githubToken: trimmedToken !== '' ? trimmedToken : undefined,
      clearToken: form.clearToken || undefined,
      pushMode: form.pushMode,
      prUseFork: form.prUseFork,
      forkOwner: form.forkOwner.trim(),
      prBranchPrefix: form.prBranchPrefix.trim(),
    })
    if (unmounted) return
    applyConfig(saved)
    Message.success(t('git_config.saved'))
  } catch (error) {
    if (unmounted) return
    console.error('保存全局 Git 配置失败:', error)
    Message.error(error instanceof Error ? error.message : t('git_config.save_failed'))
  } finally {
    if (!unmounted) {
      saving.value = false
    }
  }
}

onMounted(() => {
  void loadConfig()
})

onUnmounted(() => {
  unmounted = true
})
</script>

<template>
  <a-spin :loading="loading" class="git-spin">
    <a-result v-if="loadError" status="error" :title="loadError">
      <template #extra>
        <a-button type="primary" @click="loadConfig">{{ $t('common.retry') }}</a-button>
      </template>
    </a-result>

    <div v-else class="git-panel">
      <a-alert type="info" :title="$t('git_config.intro_title')">
        {{ $t('git_config.intro_desc') }}
      </a-alert>

      <div class="git-summary">
        <a-space wrap>
          <span class="git-summary__label">{{ $t('git_config.source_label') }}:</span>
          <a-tag :color="config?.source === 'database' ? 'green' : 'blue'">{{ sourceLabel }}</a-tag>
          <span class="git-summary__label">{{ $t('git_config.token_status_label') }}:</span>
          <a-tag :color="tokenStatusColor">{{ tokenStatusLabel }}</a-tag>
        </a-space>
      </div>

      <a-form :model="form" layout="vertical" @submit-success="save">
        <div class="git-row-2col">
          <a-form-item field="authorName" :label="$t('git_config.author_name_label')" class="git-row-2col__item">
            <a-input v-model="form.authorName" :placeholder="$t('git_config.author_name_placeholder')" allow-clear />
          </a-form-item>
          <a-form-item field="authorEmail" :label="$t('git_config.author_email_label')" class="git-row-2col__item">
            <a-input v-model="form.authorEmail" :placeholder="$t('git_config.author_email_placeholder')" allow-clear />
          </a-form-item>
        </div>

        <a-form-item field="githubToken" :label="$t('git_config.token_label')">
          <div class="git-input-row">
            <a-input-password
              :model-value="form.githubToken"
              :placeholder="$t('git_config.token_placeholder')"
              allow-clear
              @update:model-value="handleTokenInput"
            />
            <a-button
              v-if="config?.hasToken && !form.clearToken"
              status="warning"
              @click="markClearToken"
            >
              {{ $t('git_config.clear_token') }}
            </a-button>
          </div>
          <template #extra>
            <div v-if="form.clearToken" class="git-warning-text">
              {{ $t('git_config.will_clear_token_tag') }}
            </div>
            <div v-else-if="config?.hasToken" class="git-configured-row">
              <a-tag :color="tokenStatusColor" size="small">{{ tokenStatusLabel }}</a-tag>
              <span>{{ $t('git_config.token_keep_hint') }}</span>
            </div>
            <div v-else>{{ $t('git_config.token_help') }}</div>
          </template>
        </a-form-item>

        <a-divider class="git-divider" />

        <a-form-item field="pushMode" :label="$t('git_config.push_mode_label')" :extra="$t('git_config.push_mode_help')">
          <a-radio-group v-model="form.pushMode" type="button">
            <a-radio value="direct">{{ $t('git_config.push_direct') }}</a-radio>
            <a-radio value="pr">{{ $t('git_config.push_pr') }}</a-radio>
          </a-radio-group>
        </a-form-item>

        <div class="git-pr-box">
          <div class="git-pr-box__title">{{ $t('git_config.pr_defaults_title') }}</div>
          <a-form-item field="prUseFork" :label="$t('git_config.pr_use_fork_label')">
            <div class="git-switch-row">
              <a-switch v-model="form.prUseFork" />
              <span class="git-field-hint">{{ $t('git_config.pr_use_fork_help') }}</span>
            </div>
          </a-form-item>

          <div class="git-row-2col">
            <a-form-item
              field="forkOwner"
              :label="$t('git_config.fork_owner_label')"
              :extra="$t('git_config.fork_owner_help')"
              class="git-row-2col__item"
            >
              <a-input
                v-model="form.forkOwner"
                :placeholder="$t('git_config.fork_owner_placeholder')"
                allow-clear
              />
            </a-form-item>

            <a-form-item
              field="prBranchPrefix"
              :label="$t('git_config.pr_branch_prefix_label')"
              :extra="$t('git_config.pr_branch_prefix_help')"
              class="git-row-2col__item"
            >
              <a-input
                v-model="form.prBranchPrefix"
                :placeholder="$t('git_config.pr_branch_prefix_placeholder')"
                allow-clear
              />
            </a-form-item>
          </div>
        </div>

        <div class="git-actions">
          <a-button type="primary" html-type="submit" :loading="saving" :disabled="loading">
            {{ $t('git_config.save') }}
          </a-button>
        </div>
      </a-form>
    </div>
  </a-spin>
</template>

<style scoped lang="scss">
.git-spin {
  display: block;
}

.git-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
  max-width: 720px;
}

.git-summary {
  padding: 12px 14px;
  border-radius: 6px;
  background-color: var(--color-fill-1);
  border: 1px solid var(--color-border-2);

  &__label {
    color: var(--color-text-2);
    font-size: 13px;
  }
}

.git-row-2col {
  display: flex;
  gap: 12px;

  &__item {
    flex: 1;
    min-width: 0;
  }
}

.git-input-row {
  display: flex;
  width: 100%;
  gap: 8px;
  align-items: center;
}

.git-configured-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.git-warning-text {
  color: rgb(var(--warning-6));
}

.git-divider {
  margin: 4px 0 16px;
}

.git-pr-box {
  padding: 14px 16px 4px;
  border-radius: 6px;
  background-color: var(--color-fill-1);
  border: 1px solid var(--color-border-2);
  margin-bottom: 16px;

  &__title {
    font-weight: 500;
    color: var(--color-text-1);
    margin-bottom: 12px;
  }
}

.git-switch-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.git-field-hint {
  color: var(--color-text-2);
  font-size: 13px;
}

.git-actions {
  margin-top: 4px;
}

@media (max-width: 640px) {
  .git-row-2col,
  .git-input-row {
    flex-direction: column;
    align-items: stretch;
  }
}
</style>
