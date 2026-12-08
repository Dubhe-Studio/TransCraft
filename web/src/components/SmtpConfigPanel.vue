<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { adminSmtpConfig, testAdminSmtpConfig, updateAdminSmtpConfig } from '../api/admin'
import type { SmtpAdminConfig, SmtpConfigSource } from '../api/types'
import { useAuthStore } from '../stores/auth'

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+$/

const { t } = useI18n()
const auth = useAuthStore()

const loading = ref(false)
const loadError = ref('')
const saving = ref(false)
const testing = ref(false)
const config = ref<SmtpAdminConfig | null>(null)
let unmounted = false
let loadSeq = 0

const form = reactive({
  enabled: false,
  host: '',
  port: 587,
  username: '',
  password: '',
  clearPassword: false,
  from: '',
  useTls: true,
})

const testRecipient = ref(auth.user?.emailBound ? auth.user.email : '')

watch(
  () => auth.user,
  (user) => {
    if (!testRecipient.value && user?.emailBound) {
      testRecipient.value = user.email
    }
  },
)

const effectiveSource = computed<SmtpConfigSource>(() => config.value?.source ?? 'none')

const sourceTagColor = computed(() => {
  if (effectiveSource.value === 'database') return 'arcoblue'
  if (effectiveSource.value === 'file') return 'purple'
  return 'gray'
})

const sourceLabel = computed(() => {
  if (effectiveSource.value === 'database') return t('smtp.source_database')
  if (effectiveSource.value === 'file') return t('smtp.source_file')
  return t('smtp.source_none')
})

const sourceHint = computed(() => {
  if (effectiveSource.value === 'database') return t('smtp.source_hint_database')
  if (effectiveSource.value === 'file') return t('smtp.source_hint_file')
  return t('smtp.source_hint_none')
})

function applyLoadedConfig(data: SmtpAdminConfig) {
  config.value = data
  form.enabled = data.enabled
  form.host = data.host
  form.port = data.port || 587
  form.username = data.username
  form.password = ''
  form.clearPassword = false
  form.from = data.from
  form.useTls = data.useTls
}

async function loadConfig() {
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  try {
    const data = await adminSmtpConfig()
    if (unmounted || seq !== loadSeq) return
    applyLoadedConfig(data)
  } catch (error) {
    if (unmounted || seq !== loadSeq) return
    console.error('加载 SMTP 配置失败:', error)
    const msg = error instanceof Error ? error.message : t('smtp.load_failed')
    loadError.value = msg
    Message.error(msg)
  } finally {
    if (!unmounted && seq === loadSeq) {
      loading.value = false
    }
  }
}

function handlePasswordInput(value: string) {
  form.password = value
  if (value !== '') {
    form.clearPassword = false
  }
}

function markClearPassword() {
  form.password = ''
  form.clearPassword = true
}

function validateSmtpForm(requireEnabledFields: boolean): boolean {
  const port = Number(form.port)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    Message.warning(t('smtp.port_invalid'))
    return false
  }
  if (!requireEnabledFields) {
    return true
  }
  if (!form.host.trim()) {
    Message.warning(t('smtp.host_required'))
    return false
  }
  if (!form.from.trim() && !form.username.trim()) {
    Message.warning(t('smtp.sender_required'))
    return false
  }
  return true
}

async function save() {
  if (loading.value || saving.value || testing.value || !validateSmtpForm(form.enabled)) {
    return
  }
  saving.value = true
  try {
    const updated = await updateAdminSmtpConfig({
      enabled: form.enabled,
      host: form.host.trim(),
      port: Number(form.port) || 587,
      username: form.username.trim(),
      password: form.password !== '' ? form.password : undefined,
      clearPassword: form.clearPassword || undefined,
      from: form.from.trim(),
      useTls: form.useTls,
    })
    if (unmounted) return
    applyLoadedConfig(updated)
    Message.success(t('smtp.saved'))
  } catch (error) {
    if (unmounted) return
    console.error('保存 SMTP 配置失败:', error)
    Message.error(error instanceof Error ? error.message : t('smtp.save_failed'))
  } finally {
    if (!unmounted) {
      saving.value = false
    }
  }
}

async function sendTestEmail() {
  if (loading.value || saving.value || testing.value) {
    return
  }
  const to = testRecipient.value.trim()
  if (!EMAIL_PATTERN.test(to)) {
    Message.warning(t('smtp.test_to_invalid'))
    return
  }
  if (!validateSmtpForm(true)) {
    return
  }
  testing.value = true
  try {
    await testAdminSmtpConfig({
      to,
      host: form.host.trim(),
      port: Number(form.port) || 587,
      username: form.username.trim(),
      password: form.password !== '' ? form.password : undefined,
      clearPassword: form.clearPassword || undefined,
      from: form.from.trim(),
      useTls: form.useTls,
    })
    if (unmounted) return
    Message.success(t('smtp.test_sent', { to }))
  } catch (error) {
    if (unmounted) return
    console.error('发送 SMTP 测试邮件失败:', error)
    Message.error(error instanceof Error ? error.message : t('smtp.test_failed'))
  } finally {
    if (!unmounted) {
      testing.value = false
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
  <a-spin :loading="loading" class="smtp-spin">
    <a-result v-if="loadError" status="error" :title="loadError">
      <template #extra>
        <a-button type="primary" @click="loadConfig">{{ $t('common.retry') }}</a-button>
      </template>
    </a-result>

    <div v-else class="smtp-panel">
      <a-alert type="info" :title="$t('smtp.intro_title')">
        {{ $t('smtp.intro_desc') }}
      </a-alert>

      <div class="smtp-summary">
        <a-space wrap>
          <span class="smtp-summary__label">{{ $t('smtp.status_label') }}:</span>
          <a-tag :color="form.enabled ? 'green' : 'gray'">
            {{ form.enabled ? $t('smtp.status_enabled') : $t('smtp.status_disabled') }}
          </a-tag>
          <span class="smtp-summary__label">{{ $t('smtp.source_label') }}:</span>
          <a-tag :color="sourceTagColor">{{ sourceLabel }}</a-tag>
        </a-space>
        <div class="smtp-summary__hint">{{ sourceHint }}</div>
      </div>

      <a-form :model="form" layout="vertical" @submit-success="save">
        <a-form-item field="enabled" :label="$t('smtp.enabled_label')">
          <div class="smtp-switch-row">
            <a-switch v-model="form.enabled" />
            <span class="smtp-field-hint">{{ $t('smtp.enabled_help') }}</span>
          </div>
        </a-form-item>

        <div class="smtp-row-2col">
          <a-form-item field="host" :label="$t('smtp.host_label')" class="smtp-row-2col__host">
            <a-input v-model="form.host" :placeholder="$t('smtp.host_placeholder')" allow-clear />
          </a-form-item>
          <a-form-item field="port" :label="$t('smtp.port_label')" class="smtp-row-2col__port">
            <a-input-number v-model="form.port" :min="1" :max="65535" :precision="0" />
          </a-form-item>
        </div>

        <a-form-item field="useTls" :label="$t('smtp.use_tls_label')">
          <div class="smtp-switch-row">
            <a-switch v-model="form.useTls" />
            <span class="smtp-field-hint">{{ $t('smtp.use_tls_help') }}</span>
          </div>
        </a-form-item>

        <a-form-item field="username" :label="$t('smtp.username_label')">
          <a-input v-model="form.username" :placeholder="$t('smtp.username_placeholder')" allow-clear />
        </a-form-item>

        <a-form-item field="password" :label="$t('smtp.password_label')">
          <div class="smtp-input-row">
            <a-input-password
              :model-value="form.password"
              :placeholder="$t('smtp.password_placeholder')"
              allow-clear
              @update:model-value="handlePasswordInput"
            />
            <a-button
              v-if="config?.hasPassword && !form.clearPassword"
              status="warning"
              @click="markClearPassword"
            >
              {{ $t('smtp.clear_password') }}
            </a-button>
          </div>
          <template #extra>
            <div v-if="form.clearPassword" class="smtp-warning-text">
              {{ $t('smtp.will_clear_password_tag') }}
            </div>
            <div v-else-if="config?.hasPassword" class="smtp-configured-row">
              <a-tag color="green" size="small">{{ $t('smtp.password_configured') }}</a-tag>
              <span>{{ $t('smtp.password_keep_hint') }}</span>
            </div>
          </template>
        </a-form-item>

        <a-form-item field="from" :label="$t('smtp.from_label')" :extra="$t('smtp.from_hint')">
          <a-input v-model="form.from" :placeholder="$t('smtp.from_placeholder')" allow-clear />
        </a-form-item>

        <a-button type="primary" html-type="submit" :loading="saving" :disabled="loading || testing">
          {{ $t('smtp.save') }}
        </a-button>
      </a-form>

      <a-divider class="smtp-divider" />

      <div class="smtp-test">
        <div class="smtp-test__title">{{ $t('smtp.test_title') }}</div>
        <div class="smtp-test__desc">{{ $t('smtp.test_desc') }}</div>
        <div class="smtp-input-row">
          <a-input
            v-model="testRecipient"
            :placeholder="$t('smtp.test_to_placeholder')"
            allow-clear
            @press-enter="sendTestEmail"
          />
          <a-button :loading="testing" :disabled="loading || saving" @click="sendTestEmail">
            {{ $t('smtp.send_test') }}
          </a-button>
        </div>
      </div>
    </div>
  </a-spin>
</template>

<style scoped lang="scss">
.smtp-spin {
  display: block;
}

.smtp-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
  max-width: 680px;
}

.smtp-summary {
  padding: 12px 14px;
  background: var(--color-fill-2);
  border: 1px solid var(--color-border-2);
  border-radius: 6px;
}

.smtp-summary__label {
  color: var(--color-text-2);
  font-size: 13px;
}

.smtp-summary__hint {
  margin-top: 8px;
  color: var(--color-text-2);
  font-size: 13px;
}

.smtp-switch-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.smtp-field-hint {
  color: var(--color-text-2);
  font-size: 13px;
}

.smtp-row-2col {
  display: flex;
  gap: 12px;
}

.smtp-row-2col__host {
  flex: 1;
}

.smtp-row-2col__port {
  width: 150px;
}

.smtp-input-row {
  display: flex;
  width: 100%;
  gap: 8px;
  align-items: center;
}

.smtp-configured-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.smtp-warning-text {
  color: rgb(var(--warning-6));
}

.smtp-divider {
  margin: 4px 0;
}

.smtp-test {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.smtp-test__title {
  font-weight: 500;
  color: var(--color-text-1);
}

.smtp-test__desc {
  color: var(--color-text-2);
  font-size: 13px;
}

@media (max-width: 640px) {
  .smtp-row-2col,
  .smtp-input-row {
    flex-direction: column;
    align-items: stretch;
  }

  .smtp-row-2col__port {
    width: 100%;
  }
}
</style>
