<script setup lang="ts">
import { onBeforeUnmount, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { resetPassword, sendPasswordResetCode } from '../api/auth'
import AuthLocaleMenu from '../components/AuthLocaleMenu.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const form = reactive({
  email: '',
  emailCode: '',
  newPassword: '',
  confirmPassword: '',
})

const sendingCode = ref(false)
const submitting = ref(false)
const countdown = ref(0)
let timer: number | undefined

function stopCountdown() {
  if (timer !== undefined) {
    window.clearInterval(timer)
    timer = undefined
  }
}

onBeforeUnmount(stopCountdown)

function startCountdown(seconds = 60) {
  stopCountdown()
  countdown.value = seconds
  timer = window.setInterval(() => {
    if (countdown.value <= 1) {
      countdown.value = 0
      stopCountdown()
    } else {
      countdown.value -= 1
    }
  }, 1000)
}

async function handleSendCode() {
  const email = form.email.trim()
  if (!email || !email.includes('@')) {
    Message.warning(t('reset_password.email_invalid'))
    return
  }
  if (sendingCode.value || countdown.value > 0) {
    return
  }
  sendingCode.value = true
  try {
    await sendPasswordResetCode(email)
    Message.success(t('reset_password.code_sent'))
    startCountdown(60)
  } catch (error) {
    console.error('发送重置密码验证码失败:', error)
    Message.error(error instanceof Error ? error.message : t('reset_password.send_code_failed'))
  } finally {
    sendingCode.value = false
  }
}

async function submit() {
  const email = form.email.trim()
  const emailCode = form.emailCode.trim()
  if (!email || !email.includes('@')) {
    Message.warning(t('reset_password.email_invalid'))
    return
  }
  if (!emailCode) {
    Message.warning(t('reset_password.code_required'))
    return
  }
  if (form.newPassword.length < 6) {
    Message.warning(t('reset_password.password_min_length'))
    return
  }
  if (form.newPassword !== form.confirmPassword) {
    Message.warning(t('reset_password.password_mismatch'))
    return
  }
  if (submitting.value) {
    return
  }
  submitting.value = true
  try {
    await resetPassword({
      email,
      emailCode,
      newPassword: form.newPassword,
    })
    Message.success(t('reset_password.success'))
    await router.replace({ name: 'login', query: route.query })
  } catch (error) {
    console.error('重置密码失败:', error)
    Message.error(error instanceof Error ? error.message : t('reset_password.failed'))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="auth-page">
    <AuthLocaleMenu />

    <a-card class="auth-card" :bordered="false">
      <div class="auth-card__brand">
        <img src="/favicon.svg" alt="TransCraft" class="auth-card__logo" />
        <span class="auth-card__name">TransCraft</span>
      </div>
      <a-typography-title :heading="5" class="auth-card__title">
        {{ $t('reset_password.title') }}
      </a-typography-title>
      <a-alert type="info" :show-icon="false" class="auth-card__hint">
        {{ $t('reset_password.hint') }}
      </a-alert>

      <a-form :model="form" layout="vertical" @submit-success="submit">
        <a-form-item field="email" :label="$t('reset_password.email')" hide-asterisk>
          <a-input v-model="form.email" :placeholder="$t('reset_password.email_placeholder')" allow-clear />
        </a-form-item>

        <a-form-item field="emailCode" :label="$t('reset_password.email_code')" hide-asterisk>
          <div class="auth-code-row">
            <a-input
              v-model="form.emailCode"
              :max-length="6"
              :placeholder="$t('reset_password.code_placeholder')"
            />
            <a-button
              :loading="sendingCode"
              :disabled="countdown > 0"
              @click="handleSendCode"
            >
              {{ countdown > 0 ? $t('reset_password.resend_code', { seconds: countdown }) : $t('reset_password.send_code') }}
            </a-button>
          </div>
        </a-form-item>

        <a-form-item field="newPassword" :label="$t('reset_password.new_password')" hide-asterisk>
          <a-input-password
            v-model="form.newPassword"
            :placeholder="$t('reset_password.new_password_placeholder')"
          />
        </a-form-item>

        <a-form-item field="confirmPassword" :label="$t('reset_password.confirm_password')" hide-asterisk>
          <a-input-password
            v-model="form.confirmPassword"
            :placeholder="$t('reset_password.confirm_password_placeholder')"
          />
        </a-form-item>

        <a-button type="primary" long html-type="submit" :loading="submitting">
          {{ $t('reset_password.submit') }}
        </a-button>
      </a-form>

      <div class="auth-card__footer">
        <router-link :to="{ name: 'login', query: route.query }">{{ $t('reset_password.back_to_login') }}</router-link>
      </div>
    </a-card>
  </div>
</template>

<style scoped lang="scss">
@use '../styles/auth.scss';
</style>
