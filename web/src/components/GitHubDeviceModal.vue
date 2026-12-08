<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { completeGitHubSignup, pollGitHubDeviceFlow, startGitHubDeviceFlow } from '../api/githubAuth'
import { pollBindGitHubDeviceFlow, startBindGitHubDeviceFlow } from '../api/user'
import type { GitHubDeviceStart, LoginResult, UserProfile } from '../api/types'

const props = defineProps<{
  visible: boolean
  mode: 'login' | 'bind'
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  loginSuccess: [login: LoginResult]
  bindSuccess: [user: UserProfile]
}>()

const { t } = useI18n()

const starting = ref(false)
const deviceSession = ref<GitHubDeviceStart | null>(null)
const expiresRemaining = ref(0)
const deviceError = ref('')
const inviteToken = ref('')
const githubLogin = ref('')
const inviteCode = ref('')
const inviteSubmitting = ref(false)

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

function resetState() {
  sessionSeq += 1
  completing = false
  clearTimers()
  starting.value = false
  deviceSession.value = null
  deviceError.value = ''
  expiresRemaining.value = 0
  inviteToken.value = ''
  githubLogin.value = ''
  inviteCode.value = ''
  inviteSubmitting.value = false
}

function handleCancel() {
  resetState()
  emit('update:visible', false)
}

function startCountdown(seconds: number, expectedSeq: number) {
  const expiresAt = Date.now() + Math.max(0, seconds) * 1000
  const updateRemaining = () => {
    if (unmounted || !props.visible || expectedSeq !== sessionSeq) {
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
  if (unmounted || !props.visible || expectedSeq !== sessionSeq) {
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

function isAllowedVerifyUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:'
  } catch {
    return false
  }
}

async function pollOnce(expectedSeq: number, deviceCode: string) {
  if (unmounted || !props.visible || expectedSeq !== sessionSeq || completing) {
    return
  }
  try {
    if (props.mode === 'bind') {
      const result = await pollBindGitHubDeviceFlow(deviceCode)
      if (unmounted || !props.visible || expectedSeq !== sessionSeq) {
        return
      }
      if (result.status === 'authorized') {
        clearTimers()
        if (!result.user) {
          deviceError.value = t('github_auth.poll_failed')
          return
        }
        completing = true
        emit('update:visible', false)
        emit('bindSuccess', result.user)
        completing = false
        return
      }
      handlePendingStatus(expectedSeq, deviceCode, result.status, result.interval)
      return
    }

    const result = await pollGitHubDeviceFlow(deviceCode)
    if (unmounted || !props.visible || expectedSeq !== sessionSeq) {
      return
    }
    if (result.status === 'authorized') {
      clearTimers()
      if (!result.login) {
        deviceError.value = t('github_auth.poll_failed')
        return
      }
      completing = true
      emit('update:visible', false)
      emit('loginSuccess', result.login)
      completing = false
      return
    }
    if (result.status === 'invite_required') {
      clearTimers()
      if (!result.inviteToken) {
        deviceError.value = t('github_auth.poll_failed')
        return
      }
      inviteToken.value = result.inviteToken
      githubLogin.value = result.githubLogin || ''
      return
    }
    handlePendingStatus(expectedSeq, deviceCode, result.status, result.interval)
  } catch (error) {
    if (unmounted || !props.visible || expectedSeq !== sessionSeq) {
      return
    }
    console.error('查询 GitHub 设备授权状态失败:', error)
    clearTimers()
    deviceError.value = error instanceof Error ? error.message : t('github_auth.poll_failed')
  }
}

async function submitInviteSignup() {
  const code = inviteCode.value.trim()
  if (!code) {
    Message.warning(t('register.invite_required'))
    return
  }
  if (inviteSubmitting.value) {
    return
  }
  inviteSubmitting.value = true
  try {
    const login = await completeGitHubSignup(inviteToken.value, code)
    completing = true
    emit('update:visible', false)
    emit('loginSuccess', login)
    completing = false
  } catch (error) {
    console.error('GitHub 设备流邀请码注册完成失败:', error)
    Message.error(error instanceof Error ? error.message : t('github_auth.invite_submit_failed'))
  } finally {
    inviteSubmitting.value = false
  }
}

function handlePendingStatus(expectedSeq: number, deviceCode: string, status: string, interval?: number) {
  if (status === 'expired') {
    clearTimers()
    deviceError.value = t('github_auth.device_expired')
    return
  }
  if (status === 'denied') {
    clearTimers()
    deviceError.value = t('github_auth.device_denied')
    return
  }
  const serverMs = clampServerIntervalMs(interval)
  if (status === 'slow_down') {
    // GitHub Device Flow 收到 slow_down 后必须至少递增 5 秒且不可在后续 pending 回落
    pollDelayMs = Math.max(pollDelayMs + 5000, serverMs)
    scheduleNextPoll(expectedSeq, deviceCode, pollDelayMs)
    return
  }
  if (status === 'pending') {
    pollDelayMs = Math.max(1000, pollDelayMs, serverMs)
    scheduleNextPoll(expectedSeq, deviceCode, pollDelayMs)
    return
  }
  clearTimers()
  deviceError.value = t('github_auth.poll_failed')
}

async function startDeviceAuthorization() {
  if (starting.value) {
    return
  }
  clearTimers()
  sessionSeq += 1
  completing = false
  inviteToken.value = ''
  githubLogin.value = ''
  inviteCode.value = ''
  inviteSubmitting.value = false
  const expectedSeq = sessionSeq
  starting.value = true
  try {
    const start = props.mode === 'bind' ? await startBindGitHubDeviceFlow() : await startGitHubDeviceFlow()
    if (unmounted || !props.visible || expectedSeq !== sessionSeq) {
      return
    }
    deviceError.value = ''
    deviceSession.value = start
    pollDelayMs = Math.max(1000, clampServerIntervalMs(start.interval) || 5000)
    startCountdown(start.expiresIn, expectedSeq)
    scheduleNextPoll(expectedSeq, start.deviceCode, pollDelayMs)
  } catch (error) {
    if (unmounted || expectedSeq !== sessionSeq) {
      return
    }
    console.error('启动 GitHub 设备授权失败:', error)
    const msg = error instanceof Error ? error.message : t('github_auth.start_failed')
    Message.error(msg)
    if (deviceSession.value) {
      deviceError.value = msg
    } else {
      emit('update:visible', false)
    }
  } finally {
    if (!unmounted && expectedSeq === sessionSeq) {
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

watch(
  () => props.visible,
  (visible) => {
    if (visible) {
      void startDeviceAuthorization()
    } else {
      resetState()
    }
  },
)

onUnmounted(() => {
  unmounted = true
  resetState()
})
</script>

<template>
  <a-modal
    :visible="visible"
    :title="mode === 'bind' ? $t('github_auth.device_bind_modal_title') : $t('github_auth.device_modal_title')"
    :footer="false"
    :mask-closable="false"
    @cancel="handleCancel"
  >
    <div v-if="inviteToken" class="device-modal">
      <a-alert type="info" :show-icon="false">
        {{ $t('github_auth.invite_required_desc', { account: githubLogin ? `@${githubLogin}` : 'GitHub' }) }}
      </a-alert>
      <a-form layout="vertical" :model="{ inviteCode }" @submit-success="submitInviteSignup">
        <a-form-item field="inviteCode" :label="$t('register.invite_code')" hide-asterisk>
          <a-input
            v-model="inviteCode"
            :placeholder="$t('register.invite_code_placeholder')"
            allow-clear
          />
        </a-form-item>
        <div class="device-modal__invite-actions">
          <a-button @click="handleCancel">{{ $t('common.cancel') }}</a-button>
          <a-button type="primary" html-type="submit" :loading="inviteSubmitting">
            {{ $t('github_auth.invite_submit') }}
          </a-button>
        </div>
      </a-form>
    </div>

    <div v-else-if="starting && !deviceSession" class="device-modal__loading">
      <a-spin />
      <span>{{ $t('github_auth.device_preparing') }}</span>
    </div>

    <div v-else-if="deviceSession" class="device-modal">
      <div class="device-modal__step">
        <div class="device-modal__label">{{ $t('github_auth.device_step_1') }}</div>
        <div class="device-modal__code-row">
          <code class="device-modal__code">{{ deviceSession.userCode }}</code>
          <a-button size="small" @click="copyUserCode">{{ $t('github_auth.copy_code') }}</a-button>
        </div>
      </div>

      <div class="device-modal__step">
        <div class="device-modal__label">{{ $t('github_auth.device_step_2') }}</div>
        <a-link
          v-if="isAllowedVerifyUrl(deviceSession.verificationUri)"
          :href="deviceSession.verificationUri"
          target="_blank"
          rel="noopener noreferrer"
        >
          {{ $t('github_auth.open_github_verify') }} ({{ deviceSession.verificationUri }})
        </a-link>
        <span v-else>{{ deviceSession.verificationUri }}</span>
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
          <div>{{ mode === 'bind' ? $t('github_auth.device_bind_waiting') : $t('github_auth.device_waiting') }}</div>
          <div class="device-modal__expires">
            {{ $t('github_auth.device_expires_in', { seconds: expiresRemaining }) }}
          </div>
        </div>
      </div>
    </div>
  </a-modal>
</template>

<style scoped lang="scss">
.device-modal {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.device-modal__loading {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 24px 0;
  color: var(--color-text-2);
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

.device-modal__invite-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 8px;
}
</style>
