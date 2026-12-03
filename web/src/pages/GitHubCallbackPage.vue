<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { completeGitHubOAuth } from '../api/githubAuth'
import AuthLocaleMenu from '../components/AuthLocaleMenu.vue'
import { safeRedirectPath } from '../router/redirect'
import { useAuthStore } from '../stores/auth'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const processing = ref(true)
const errorMessage = ref('')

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
    auth.applyLogin(result.login)
    Message.success(t('github_auth.oauth_success'))
    await router.replace(safeRedirectPath(result.redirectPath))
  } catch (error) {
    console.error('GitHub OAuth 回调登录失败:', error)
    errorMessage.value = error instanceof Error ? error.message : t('github_auth.oauth_failed')
    processing.value = false
  }
})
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

      <a-result v-else status="error" :title="$t('github_auth.oauth_failed')" :subtitle="errorMessage">
        <template #extra>
          <a-button type="primary" @click="router.replace({ name: 'login' })">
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
