<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { authorizeGitHubOAuth, githubPublicConfig } from '../api/githubAuth'
import type { GitHubPublicConfig, LoginResult } from '../api/types'
import { redirectTarget } from '../router/redirect'
import { useAuthStore } from '../stores/auth'
import GitHubDeviceModal from './GitHubDeviceModal.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const publicConfig = ref<GitHubPublicConfig | null>(null)
const starting = ref(false)
const modalVisible = ref(false)
let unmounted = false

function isAllowedAuthorizeUrl(rawUrl: string): boolean {
  try {
    const parsed = new URL(rawUrl, window.location.origin)
    return parsed.protocol === 'https:' || parsed.protocol === 'http:'
  } catch {
    return false
  }
}

async function handleLoginSuccess(login: LoginResult) {
  auth.applyLogin(login)
  Message.success(t('github_auth.device_success'))
  await router.replace(redirectTarget(route.query))
}

async function startGitHubLogin() {
  if (!publicConfig.value?.enabled || starting.value) {
    return
  }
  if (publicConfig.value.mode === 'device_flow') {
    modalVisible.value = true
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

    <GitHubDeviceModal v-model:visible="modalVisible" mode="login" @login-success="handleLoginSuccess" />
  </div>
</template>

<style scoped lang="scss">
.github-login {
  margin-top: 4px;
}
</style>
