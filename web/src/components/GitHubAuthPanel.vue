<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { adminGitHubConfig, DEFAULT_GITHUB_CLIENT_ID, updateAdminGitHubConfig } from '../api/githubAuth'
import type { GitHubAuthAdminConfig, GitHubAuthMode } from '../api/types'

const { t } = useI18n()

const loading = ref(false)
const saving = ref(false)
const config = ref<GitHubAuthAdminConfig | null>(null)
const form = reactive({
  enabled: false,
  clientId: DEFAULT_GITHUB_CLIENT_ID,
  clientSecret: '',
  clearClientSecret: false,
})

const effectiveMode = computed<GitHubAuthMode>(() => {
  if (form.clientSecret.trim()) {
    return 'oauth'
  }
  if (config.value?.hasClientSecret && !form.clearClientSecret) {
    return 'oauth'
  }
  return 'device_flow'
})

async function loadConfig() {
  loading.value = true
  try {
    const data = await adminGitHubConfig()
    config.value = data
    form.enabled = data.enabled
    form.clientId = data.clientId || data.defaultClientId
    form.clientSecret = ''
    form.clearClientSecret = false
  } catch (error) {
    console.error('加载 GitHub 登录配置失败:', error)
    Message.error(error instanceof Error ? error.message : t('github_auth.load_failed'))
  } finally {
    loading.value = false
  }
}

function resetDefaultClientId() {
  form.clientId = config.value?.defaultClientId || DEFAULT_GITHUB_CLIENT_ID
}

function handleSecretInput(value: string) {
  form.clientSecret = value
  if (value.trim()) {
    form.clearClientSecret = false
  }
}

function markClearSecret() {
  form.clientSecret = ''
  form.clearClientSecret = true
}

async function copyCallbackUrl() {
  const url = config.value?.callbackUrl
  if (!url) {
    return
  }
  try {
    await navigator.clipboard.writeText(url)
    Message.success(t('github_auth.callback_copied'))
  } catch (error) {
    console.error('复制回调地址失败:', error)
    Message.error(t('github_auth.copy_failed'))
  }
}

async function save() {
  const trimmedClientId = form.clientId.trim()
  if (form.enabled && !trimmedClientId) {
    Message.warning(t('github_auth.client_id_required'))
    return
  }
  if (saving.value) {
    return
  }
  saving.value = true
  try {
    const updated = await updateAdminGitHubConfig({
      enabled: form.enabled,
      clientId: trimmedClientId,
      clientSecret: form.clientSecret.trim() || undefined,
      clearClientSecret: form.clearClientSecret || undefined,
    })
    config.value = updated
    form.enabled = updated.enabled
    form.clientId = updated.clientId || updated.defaultClientId
    form.clientSecret = ''
    form.clearClientSecret = false
    Message.success(t('github_auth.saved'))
  } catch (error) {
    console.error('保存 GitHub 登录配置失败:', error)
    Message.error(error instanceof Error ? error.message : t('github_auth.save_failed'))
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  void loadConfig()
})
</script>

<template>
  <a-spin :loading="loading" class="github-auth-spin">
    <div class="github-auth-panel">
      <a-alert type="info" :title="$t('github_auth.intro_title')">
        {{ $t('github_auth.intro_desc') }}
      </a-alert>

      <div class="github-auth-summary">
        <a-space wrap>
          <span class="github-auth-summary__label">{{ $t('github_auth.status_label') }}:</span>
          <a-tag :color="form.enabled ? 'green' : 'gray'">
            {{ form.enabled ? $t('github_auth.status_enabled') : $t('github_auth.status_disabled') }}
          </a-tag>
          <span class="github-auth-summary__label">{{ $t('github_auth.mode_label') }}:</span>
          <a-tag :color="effectiveMode === 'oauth' ? 'arcoblue' : 'purple'">
            {{ effectiveMode === 'oauth' ? $t('github_auth.mode_oauth') : $t('github_auth.mode_device_flow') }}
          </a-tag>
        </a-space>
        <div class="github-auth-summary__hint">
          {{ effectiveMode === 'oauth' ? $t('github_auth.mode_oauth_hint') : $t('github_auth.mode_device_flow_hint') }}
        </div>
      </div>

      <a-form :model="form" layout="vertical" @submit-success="save">
        <a-form-item field="enabled" :label="$t('github_auth.enabled_label')">
          <div class="github-auth-switch-row">
            <a-switch v-model="form.enabled" />
            <span class="github-auth-field-hint">{{ $t('github_auth.enabled_help') }}</span>
          </div>
        </a-form-item>

        <a-form-item field="clientId" :label="$t('github_auth.client_id_label')" hide-asterisk>
          <div class="github-auth-input-row">
            <a-input
              v-model="form.clientId"
              :placeholder="$t('github_auth.client_id_placeholder')"
              allow-clear
            />
            <a-button @click="resetDefaultClientId">
              {{ $t('github_auth.reset_default_client_id', { id: config?.defaultClientId || DEFAULT_GITHUB_CLIENT_ID }) }}
            </a-button>
          </div>
          <template #extra>
            {{ $t('github_auth.client_id_hint', { id: config?.defaultClientId || DEFAULT_GITHUB_CLIENT_ID }) }}
          </template>
        </a-form-item>

        <a-form-item field="clientSecret" :label="$t('github_auth.client_secret_label')">
          <div class="github-auth-input-row">
            <a-input-password
              :model-value="form.clientSecret"
              :placeholder="$t('github_auth.client_secret_placeholder')"
              allow-clear
              @update:model-value="handleSecretInput"
            />
            <a-button
              v-if="config?.hasClientSecret && !form.clearClientSecret"
              status="warning"
              @click="markClearSecret"
            >
              {{ $t('github_auth.clear_client_secret') }}
            </a-button>
          </div>
          <template #extra>
            <div v-if="form.clearClientSecret" class="github-auth-warning-text">
              {{ $t('github_auth.will_clear_secret_tag') }}
            </div>
            <div v-else-if="config?.hasClientSecret" class="github-auth-configured-row">
              <a-tag color="green" size="small">{{ $t('github_auth.client_secret_configured') }}</a-tag>
              <span>{{ $t('github_auth.client_secret_keep_hint') }}</span>
            </div>
          </template>
        </a-form-item>

        <a-form-item :label="$t('github_auth.callback_url_label')">
          <div class="github-auth-input-row">
            <a-input :model-value="config?.callbackUrl ?? ''" readonly />
            <a-button @click="copyCallbackUrl">
              {{ $t('github_auth.copy_callback') }}
            </a-button>
          </div>
          <template #extra>
            {{ $t('github_auth.callback_url_hint') }}
          </template>
        </a-form-item>

        <a-button type="primary" html-type="submit" :loading="saving">
          {{ $t('github_auth.save') }}
        </a-button>
      </a-form>
    </div>
  </a-spin>
</template>

<style scoped lang="scss">
.github-auth-spin {
  display: block;
}

.github-auth-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
  max-width: 680px;
}

.github-auth-summary {
  padding: 12px 14px;
  background: var(--color-fill-2);
  border: 1px solid var(--color-border-2);
  border-radius: 6px;
}

.github-auth-summary__label {
  color: var(--color-text-2);
  font-size: 13px;
}

.github-auth-summary__hint {
  margin-top: 8px;
  color: var(--color-text-2);
  font-size: 13px;
}

.github-auth-switch-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.github-auth-field-hint {
  color: var(--color-text-2);
  font-size: 13px;
}

.github-auth-input-row {
  display: flex;
  width: 100%;
  gap: 8px;
  align-items: center;
}

.github-auth-configured-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.github-auth-warning-text {
  color: rgb(var(--warning-6));
}

@media (max-width: 640px) {
  .github-auth-input-row {
    flex-direction: column;
    align-items: stretch;
  }
}
</style>
