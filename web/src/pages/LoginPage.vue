<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { siteAnnouncements } from '../api/site'
import { redirectTarget } from '../router/redirect'
import { useAuthStore } from '../stores/auth'
import AuthLocaleMenu from '../components/AuthLocaleMenu.vue'
import GitHubLoginButton from '../components/GitHubLoginButton.vue'

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const form = reactive({ account: '', password: '' })
const loading = ref(false)
const loginAnnouncement = ref('')

onMounted(async () => {
  try {
    const res = await siteAnnouncements()
    loginAnnouncement.value = (res.login ?? '').trim()
  } catch (error) {
    console.warn('加载登录页公告失败:', error)
  }
})

async function submit() {
  if (!form.account || !form.password) {
    Message.warning(t('login.enter_account_password'))
    return
  }
  if (loading.value) {
    return
  }
  loading.value = true
  try {
    await auth.login(form.account, form.password)
    await router.replace(redirectTarget(route.query))
  } catch (error) {
    console.error('登录失败:', error)
    Message.error(error instanceof Error ? error.message : t('login.failed'))
  } finally {
    loading.value = false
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
      <a-typography-title :heading="5" class="auth-card__title">{{ $t('login.login') }}</a-typography-title>

      <a-form :model="form" layout="vertical" @submit-success="submit">
        <a-form-item field="account" :label="$t('login.account')" hide-asterisk>
          <a-input v-model="form.account" :placeholder="$t('login.username_or_email')" allow-clear />
        </a-form-item>
        <a-form-item field="password" :label="$t('login.password')" hide-asterisk>
          <a-input-password v-model="form.password" :placeholder="$t('login.password')" />
        </a-form-item>
        <div class="auth-login-links">
          <router-link :to="{ name: 'reset-password', query: route.query }">
            {{ $t('login.forgot_password') }}
          </router-link>
        </div>
        <a-button type="primary" long html-type="submit" :loading="loading">{{ $t('login.login') }}</a-button>
      </a-form>

      <GitHubLoginButton />

      <div class="auth-card__footer">
        {{ $t('login.no_account') }}
        <router-link :to="{ name: 'register', query: route.query }">{{ $t('login.sign_up') }}</router-link>
      </div>

      <div v-if="loginAnnouncement" class="auth-card__announcement">
        <div class="auth-card__announcement-box">
          <div class="auth-card__announcement-title">{{ $t('login.announcement_title') }}</div>
          <div class="auth-card__announcement-body">{{ loginAnnouncement }}</div>
        </div>
      </div>
    </a-card>
  </div>
</template>

<style scoped lang="scss">
@use '../styles/auth.scss';
</style>
