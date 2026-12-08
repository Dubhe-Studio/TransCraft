<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { completeGitHubOAuth, completeGitHubSignup } from '../api/githubAuth'
import AuthLocaleMenu from '../components/AuthLocaleMenu.vue'
import { safeRedirectPath } from '../router/redirect'
import { useAuthStore } from '../stores/auth'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const processing = ref(true)
const errorMessage = ref('')
const inviteToken = ref('')
const githubLogin = ref('')
const inviteCode = ref('')
const inviteSubmitting = ref(false)
const redirectPath = ref('')

onMounted(async () => {
  const errorDescription = typeof route.query.error_description === 'string' ? route.query.error_description.trim() : ''
  const errorCode = typeof route.query.error === 'string' ? route.query.error.trim() : ''
  const oauthError = errorDescription || errorCode
  if (oauthError) {
    errorMessage.value = oauthError
    processing.value = false
    return
  }

  const code = typeof route.query.code === 'string' ? route.query.code.trim() : ''
  const state = typeof route.query.state === 'string' ? route.query.state.trim() : ''
  if (!code || !state) {
    errorMessage.value = t('github_auth.oauth_missing_params')
    processing.value = false
    return
  }

  try {
    const result = await completeGitHubOAuth(code, state)
    if (result.action === 'bind') {
      if (!result.login) {
        errorMessage.value = t('github_auth.oauth_failed')
        processing.value = false
        return
      }
      auth.setUser(result.login.user)
      Message.success(t('settings.github_bound'))
      await router.replace(safeRedirectPath(result.redirectPath || '/settings'))
      return
    }
    if (auth.isLoggedIn) {
      errorMessage.value = t('github_auth.oauth_already_logged_in')
      processing.value = false
      return
    }
    if (result.action === 'invite_required') {
      if (!result.inviteToken) {
        errorMessage.value = t('github_auth.oauth_failed')
        processing.value = false
        return
      }
      inviteToken.value = result.inviteToken
      githubLogin.value = result.githubLogin || ''
      redirectPath.value = safeRedirectPath(result.redirectPath)
      processing.value = false
      return
    }
    if (!result.login) {
      errorMessage.value = t('github_auth.oauth_failed')
      processing.value = false
      return
    }
    auth.applyLogin(result.login)
    Message.success(t('github_auth.oauth_success'))
    await router.replace(safeRedirectPath(result.redirectPath))
  } catch (error) {
    console.error('GitHub OAuth 回调失败:', error)
    errorMessage.value = error instanceof Error ? error.message : t('github_auth.oauth_failed')
    processing.value = false
  }
})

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
    auth.applyLogin(login)
    Message.success(t('github_auth.oauth_success'))
    await router.replace(redirectPath.value || '/')
  } catch (error) {
    console.error('GitHub 邀请码注册完成失败:', error)
    Message.error(error instanceof Error ? error.message : t('github_auth.invite_submit_failed'))
  } finally {
    inviteSubmitting.value = false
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
        {{ $t('route.github_callback') }}
      </a-typography-title>

      <div v-if="processing" class="oauth-callback-status">
        <a-spin />
        <span>{{ $t('github_auth.oauth_processing') }}</span>
      </div>

      <div v-else-if="inviteToken">
        <a-alert type="info" :show-icon="false" class="auth-card__hint">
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
          <a-button type="primary" long html-type="submit" :loading="inviteSubmitting">
            {{ $t('github_auth.invite_submit') }}
          </a-button>
        </a-form>
        <div class="auth-card__footer">
          <router-link :to="{ name: 'login' }">{{ $t('github_auth.back_to_login') }}</router-link>
        </div>
      </div>

      <a-result v-else status="error" :title="$t('github_auth.oauth_failed')" :subtitle="errorMessage">
        <template #extra>
          <a-button v-if="auth.isLoggedIn" type="primary" @click="router.replace({ name: 'settings' })">
            {{ $t('github_auth.back_to_settings') }}
          </a-button>
          <a-button v-else type="primary" @click="router.replace({ name: 'login' })">
            {{ $t('github_auth.back_to_login') }}
          </a-button>
        </template>
      </a-result>
    </a-card>
  </div>
</template>

<style scoped lang="scss">
@use '../styles/auth.scss';

.oauth-callback-status {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
  padding: 24px 0;
  color: var(--color-text-2);
}
</style>
