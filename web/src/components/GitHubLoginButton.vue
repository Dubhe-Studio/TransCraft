<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import {
  authorizeGitHubOAuth,
  githubPublicConfig,
  pollGitHubDeviceFlow,
  startGitHubDeviceFlow,
} from '../api/githubAuth'
import type { GitHubDeviceStart, GitHubPublicConfig } from '../api/types'
import { redirectTarget } from '../router/redirect'
import { useAuthStore } from '../stores/auth'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const publicConfig = ref<GitHubPublicConfig | null>(null)
const starting = ref(false)
const modalVisible = ref(false)
const deviceSession = ref<GitHubDeviceStart | null>(null)
const expiresRemaining = ref(0)
const deviceError = ref('')

let pollTimer: number | undefined
let countdownTimer: number | undefined
let pollDelayMs = 5000
let sessionSeq = 0
let completing = false
let unmounted = false

function clearTimers() {
  if (pollTimer !== undefined) {
    window.clearTimeout(pollTimer)
    pollTimer = undefined
  }
  if (countdownTimer !== undefined) {
    window.clearInterval(countdownTimer)
    countdownTimer = undefined
  }
}

function closeDeviceModal() {
  sessionSeq += 1
  completing = false
  modalVisible.value = false
  clearTimers()
  deviceSession.value = null
  deviceError.value = ''
  expiresRemaining.value = 0
}

function startCountdown(seconds: number, expectedSeq: number) {
  const expiresAt = Date.now() + Math.max(0, seconds) * 1000
  const updateRemaining = () => {
    if (unmounted || !modalVisible.value || expectedSeq !== sessionSeq) {
      clearTimers()
      return
    }
    const remaining = Math.ceil((expiresAt - Date.now()) / 1000)
    if (remaining <= 0) {
      expiresRemaining.value = 0
      clearTimers()
      deviceError.value = t('github_auth.device_expired')
      return
    }
    expiresRemaining.value = remaining
  }
  updateRemaining()
  countdownTimer = window.setInterval(updateRemaining, 1000)
}

function scheduleNextPoll(expectedSeq: number, deviceCode: string, delayMs: number) {
  if (pollTimer !== undefined) {
    window.clearTimeout(pollTimer)
    pollTimer = undefined
  }
  if (unmounted || !modalVisible.value || expectedSeq !== sessionSeq) {
    return
  }
  pollTimer = window.setTimeout(() => {
    void pollOnce(expectedSeq, deviceCode)
  }, delayMs)
}

function clampServerIntervalMs(intervalSeconds: number | undefined): number {
  if (typeof intervalSeconds === 'number' && Number.isFinite(intervalSeconds) && intervalSeconds > 0) {
    return Math.max(1000, Math.round(intervalSeconds * 1000))
  }
  return 0
}

async function pollOnce(expectedSeq: number, deviceCode: string) {
  if (unmounted || !modalVisible.value || expectedSeq !== sessionSeq || completing) {
    return
  }
  try {
    const result = await pollGitHubDeviceFlow(deviceCode)
    if (unmounted || !modalVisible.value || expectedSeq !== sessionSeq) {
      return
    }
    if (result.status === 'authorized' && result.login) {
      completing = true
      clearTimers()
      modalVisible.value = false
      auth.applyLogin(result.login)
      Message.success(t('github_auth.device_success'))
      try {
        await router.replace(redirectTarget(route.query))
      } finally {
        completing = false
      }
      return
    }
    if (result.status === 'expired') {
      clearTimers()
      deviceError.value = t('github_auth.device_expired')
      return
    }
    if (result.status === 'denied') {
      clearTimers()
      deviceError.value = t('github_auth.device_denied')
      return
    }
    const serverMs = clampServerIntervalMs(result.interval)
    if (result.status === 'slow_down') {
      // GitHub Device Flow 收到 slow_down 后必须至少递增 5 秒且不可在后续 pending 回落
      pollDelayMs = Math.max(pollDelayMs + 5000, serverMs)
      scheduleNextPoll(expectedSeq, deviceCode, pollDelayMs)
      return
    }
    pollDelayMs = Math.max(1000, pollDelayMs, serverMs)
    scheduleNextPoll(expectedSeq, deviceCode, pollDelayMs)
  } catch (error) {
    if (unmounted || !modalVisible.value || expectedSeq !== sessionSeq) {
      return
    }
    console.error('查询 GitHub 设备授权状态失败:', error)
    clearTimers()
    deviceError.value = error instanceof Error ? error.message : t('github_auth.poll_failed')
  }
}

async function startDeviceAuthorization() {
  if (starting.value) {
    return
  }
  clearTimers()
  sessionSeq += 1
  completing = false
  const expectedSeq = sessionSeq
  starting.value = true
  try {
    const start = await startGitHubDeviceFlow()
    if (unmounted || expectedSeq !== sessionSeq) {
      return
    }
    deviceError.value = ''
    deviceSession.value = start
    modalVisible.value = true
    pollDelayMs = Math.max(1000, clampServerIntervalMs(start.interval) || 5000)
    startCountdown(start.expiresIn, expectedSeq)
    scheduleNextPoll(expectedSeq, start.deviceCode, pollDelayMs)
  } catch (error) {
    if (unmounted || expectedSeq !== sessionSeq) {
      return
    }
    console.error('启动 GitHub 设备登录失败:', error)
    const msg = error instanceof Error ? error.message : t('github_auth.start_failed')
    if (modalVisible.value) {
      deviceError.value = msg
    }
    Message.error(msg)
  } finally {
    if (!unmounted && expectedSeq === sessionSeq) {
      starting.value = false
    }
  }
}

function isAllowedAuthorizeUrl(rawUrl: string): boolean {
  try {
    const parsed = new URL(rawUrl, window.location.origin)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:'
  } catch {
    return false
  }
}

async function startGitHubLogin() {
  if (!publicConfig.value?.enabled || starting.value) {
    return
  }
  if (publicConfig.value.mode === 'device_flow') {
    await startDeviceAuthorization()
    return
  }
  starting.value = true
  try {
    const result = await authorizeGitHubOAuth(redirectTarget(route.query))
    if (unmounted) {
      return
    }
    if (!isAllowedAuthorizeUrl(result.authorizeUrl)) {
      throw new Error(t('github_auth.oauth_start_failed'))
    }
    window.location.assign(result.authorizeUrl)
  } catch (error) {
    if (!unmounted) {
      console.error('发起 GitHub OAuth 登录失败:', error)
      Message.error(error instanceof Error ? error.message : t('github_auth.oauth_start_failed'))
      starting.value = false
    }
  }
}

async function copyUserCode() {
  const code = deviceSession.value?.userCode
  if (!code) {
    return
  }
  try {
    await navigator.clipboard.writeText(code)
    Message.success(t('github_auth.code_copied'))
  } catch (error) {
    console.error('复制设备授权码失败:', error)
    Message.error(t('github_auth.copy_failed'))
  }
}

onMounted(async () => {
  try {
    const loaded = await githubPublicConfig()
    if (!unmounted) {
      publicConfig.value = loaded
    }
  } catch (error) {
    console.error('加载 GitHub 登录状态失败:', error)
  }
})

onUnmounted(() => {
  unmounted = true
  sessionSeq += 1
  completing = false
  clearTimers()
})
</script>

<template>
  <div v-if="publicConfig?.enabled" class="github-login">
    <a-divider>{{ $t('github_auth.divider_or') }}</a-divider>
    <a-button long :loading="starting" @click="startGitHubLogin">
      <template #icon>
        <svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true">
          <path
            d="M12 1.5C6.2 1.5 1.5 6.2 1.5 12c0 4.6 3 8.6 7.2 10 .5.1.7-.2.7-.5v-1.8c-2.9.6-3.5-1.4-3.5-1.4-.5-1.2-1.2-1.5-1.2-1.5-1-.7.1-.7.1-.7 1.1.1 1.7 1.1 1.7 1.1 1 .1.7 1.9 2.9 1.3.1-.7.4-1.2.7-1.5-2.3-.3-4.8-1.2-4.8-5.2 0-1.1.4-2.1 1.1-2.8-.1-.3-.5-1.3.1-2.8 0 0 .9-.3 2.9 1.1.8-.2 1.7-.4 2.6-.4s1.8.1 2.6.4c2-1.4 2.9-1.1 2.9-1.1.6 1.5.2 2.5.1 2.8.7.7 1.1 1.7 1.1 2.8 0 4-2.5 4.9-4.8 5.2.4.3.7 1 .7 2v2.9c0 .3.2.6.7.5 4.2-1.4 7.2-5.4 7.2-10C22.5 6.2 17.8 1.5 12 1.5Z"
          />
        </svg>
      </template>
      {{ $t('github_auth.continue_with_github') }}
    </a-button>

    <a-modal
      v-model:visible="modalVisible"
      :title="$t('github_auth.device_modal_title')"
      :footer="false"
      :mask-closable="false"
      @cancel="closeDeviceModal"
    >
      <div v-if="deviceSession" class="device-modal">
        <div class="device-modal__step">
          <div class="device-modal__label">{{ $t('github_auth.device_step_1') }}</div>
          <div class="device-modal__code-row">
            <code class="device-modal__code">{{ deviceSession.userCode }}</code>
            <a-button size="small" @click="copyUserCode">{{ $t('github_auth.copy_code') }}</a-button>
          </div>
        </div>

        <div class="device-modal__step">
          <div class="device-modal__label">{{ $t('github_auth.device_step_2') }}</div>
          <a-link :href="deviceSession.verificationUri" target="_blank" rel="noopener noreferrer">
            {{ $t('github_auth.open_github_verify') }} ({{ deviceSession.verificationUri }})
          </a-link>
        </div>

        <a-alert v-if="deviceError" type="warning">
          <div class="device-modal__error">
            <span>{{ deviceError }}</span>
            <a-button type="primary" size="small" :loading="starting" @click="startDeviceAuthorization">
              {{ $t('github_auth.retry_device') }}
            </a-button>
          </div>
        </a-alert>

        <div v-else class="device-modal__waiting">
          <a-spin :size="16" />
          <div class="device-modal__waiting-text">
            <div>{{ $t('github_auth.device_waiting') }}</div>
            <div class="device-modal__expires">
              {{ $t('github_auth.device_expires_in', { seconds: expiresRemaining }) }}
            </div>
          </div>
        </div>
      </div>
    </a-modal>
  </div>
</template>

<style scoped lang="scss">
.github-login {
  margin-top: 4px;
}

.device-modal {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.device-modal__label {
  margin-bottom: 8px;
  color: var(--color-text-2);
  font-size: 13px;
}

.device-modal__code-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  background: var(--color-fill-2);
  border: 1px solid var(--color-border-2);
  border-radius: 6px;
}

.device-modal__code {
  font-size: 20px;
  font-weight: 600;
  letter-spacing: 2px;
  color: var(--color-text-1);
}

.device-modal__waiting {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 14px;
  background: var(--color-fill-2);
  border-radius: 6px;
}

.device-modal__waiting-text {
  color: var(--color-text-1);
  font-size: 13px;
}

.device-modal__expires {
  margin-top: 4px;
  color: var(--color-text-3);
  font-size: 12px;
}

.device-modal__error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
</style>
