<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { ApiError } from '../api/client'
import { githubPublicConfig } from '../api/githubAuth'
import { supportedLanguages } from '../api/language'
import {
  authorizeBindGitHubOAuth,
  bindEmail,
  changePassword,
  sendBindEmailCode,
  unbindGitHub,
  updateMe,
} from '../api/user'
import type { GitHubPublicConfig, LanguageInfo, UserProfile } from '../api/types'
import GitHubDeviceModal from '../components/GitHubDeviceModal.vue'
import { useAuthStore } from '../stores/auth'

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/
const CODE_RESEND_SECONDS = 60

const { t } = useI18n()

const auth = useAuthStore()

const activeTab = ref('profile')
const languageList = ref<LanguageInfo[]>([])
const githubConfig = ref<GitHubPublicConfig | null>(null)
const githubConfigLoadFailed = ref(false)

const profileForm = reactive({
  displayName: '',
  avatarUrl: '',
  primaryLanguage: '',
  secondaryLanguages: [] as string[],
})
const profileSaving = ref(false)

const passwordForm = reactive({
  oldPassword: '',
  newPassword: '',
  confirmPassword: '',
})
const passwordSaving = ref(false)

const emailModalVisible = ref(false)
const emailForm = reactive({
  email: '',
  emailCode: '',
  password: '',
  confirmPassword: '',
})
const sendingEmailCode = ref(false)
const emailCodeCountdown = ref(0)
let emailCountdownTimer: ReturnType<typeof setInterval> | undefined

const deviceModalVisible = ref(false)
const githubBinding = ref(false)
const githubUnbinding = ref(false)
let unmounted = false

const canUnbindGitHub = computed(() => Boolean(auth.user?.emailBound && auth.user?.hasPassword))
const avatarPreviewUrl = computed(() => profileForm.avatarUrl.trim() || auth.user?.github?.avatarUrl || '')
const avatarInitial = computed(() => (profileForm.displayName.trim() || auth.user?.displayName || '?').charAt(0))

function clearEmailCountdown() {
  if (emailCountdownTimer !== undefined) {
    clearInterval(emailCountdownTimer)
    emailCountdownTimer = undefined
  }
  emailCodeCountdown.value = 0
}

function resetEmailModal() {
  emailForm.email = ''
  emailForm.emailCode = ''
  emailForm.password = ''
  emailForm.confirmPassword = ''
}

function openBindEmailModal() {
  resetEmailModal()
  if (auth.user?.emailBound) {
    emailForm.email = auth.user.email
  }
  emailModalVisible.value = true
}

function startEmailCountdown() {
  clearEmailCountdown()
  emailCodeCountdown.value = CODE_RESEND_SECONDS
  emailCountdownTimer = setInterval(() => {
    emailCodeCountdown.value -= 1
    if (emailCodeCountdown.value <= 0) {
      clearEmailCountdown()
    }
  }, 1000)
}

onMounted(async () => {
  try {
    const [langs, ghCfg] = await Promise.all([
      supportedLanguages(),
      githubPublicConfig().catch((err) => {
        console.error('加载 GitHub 登录配置失败:', err)
        if (!unmounted) {
          githubConfigLoadFailed.value = true
          Message.error(err instanceof Error ? err.message : t('settings.github_config_load_failed'))
        }
        return null
      }),
      auth.refreshMe().catch((err) => {
        console.error('刷新当前用户信息失败:', err)
        if (!unmounted && !(err instanceof ApiError && err.status === 401)) {
          Message.error(err instanceof Error ? err.message : t('user_home.load_failed'))
        }
      }),
    ])
    if (unmounted) return
    languageList.value = langs
    githubConfig.value = ghCfg
    if (ghCfg !== null) {
      githubConfigLoadFailed.value = false
    }
  } catch (error) {
    if (unmounted) return
    console.error('加载语言列表失败:', error)
    Message.error(t('common.load_languages_failed'))
  }
})

onUnmounted(() => {
  unmounted = true
  clearEmailCountdown()
})

// 会话用户可能晚于本页挂载到达（刷新直达时 MainLayout 的 fetchMe 未完成），
// 因此跟随 user 变化填表，immediate 覆盖用户已就绪的情形
watch(
  () => auth.user,
  (user) => {
    if (!user) return
    profileForm.displayName = user.displayName
    const usesGitHubAvatar = Boolean(user.github?.avatarUrl && user.avatarUrl === user.github.avatarUrl)
    profileForm.avatarUrl = usesGitHubAvatar ? '' : user.avatarUrl
    profileForm.primaryLanguage = user.primaryLanguage
    profileForm.secondaryLanguages = [...user.secondaryLanguages]
  },
  { immediate: true },
)

async function saveProfile() {
  if (profileSaving.value) return
  profileSaving.value = true
  try {
    const updated = await updateMe({ ...profileForm })
    if (unmounted) return
    auth.setUser(updated)
    Message.success(t('settings.profile_saved'))
  } catch (error) {
    if (unmounted) return
    console.error('保存个人资料失败:', error)
    Message.error(error instanceof Error ? error.message : t('settings.save_failed'))
  } finally {
    if (!unmounted) {
      profileSaving.value = false
    }
  }
}

async function sendEmailBindCode() {
  const email = emailForm.email.trim()
  if (!EMAIL_PATTERN.test(email)) {
    Message.warning(t('settings.email_invalid'))
    return
  }
  if (sendingEmailCode.value || emailCodeCountdown.value > 0) {
    return
  }
  sendingEmailCode.value = true
  try {
    await sendBindEmailCode(email)
    if (unmounted) return
    Message.success(t('settings.email_code_sent'))
    startEmailCountdown()
  } catch (error) {
    if (unmounted) return
    console.error('发送绑定邮箱验证码失败:', error)
    Message.error(error instanceof Error ? error.message : t('settings.email_code_send_failed'))
  } finally {
    if (!unmounted) {
      sendingEmailCode.value = false
    }
  }
}

async function submitBindEmail(): Promise<boolean> {
  const email = emailForm.email.trim()
  const emailCode = emailForm.emailCode.trim()
  if (!EMAIL_PATTERN.test(email)) {
    Message.warning(t('settings.email_invalid'))
    return false
  }
  if (!emailCode) {
    Message.warning(t('settings.email_code_required'))
    return false
  }
  const needPassword = !auth.user?.hasPassword
  if (needPassword) {
    if (emailForm.password.length < 6) {
      Message.warning(t('settings.password_min_length'))
      return false
    }
    if (emailForm.password !== emailForm.confirmPassword) {
      Message.warning(t('settings.password_mismatch'))
      return false
    }
  } else if (emailForm.password) {
    if (emailForm.password.length < 6) {
      Message.warning(t('settings.password_min_length'))
      return false
    }
    if (emailForm.password !== emailForm.confirmPassword) {
      Message.warning(t('settings.password_mismatch'))
      return false
    }
  }

  try {
    const updated = await bindEmail({
      email,
      emailCode,
      password: emailForm.password || undefined,
    })
    if (unmounted) return false
    auth.setUser(updated)
    Message.success(t('settings.email_bound'))
    resetEmailModal()
    return true
  } catch (error) {
    if (unmounted) return false
    console.error('绑定邮箱失败:', error)
    Message.error(error instanceof Error ? error.message : t('settings.email_bind_failed'))
    return false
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

async function startBindGitHub() {
  if (!githubConfig.value?.enabled || githubBinding.value) {
    return
  }
  if (githubConfig.value.mode === 'device_flow') {
    deviceModalVisible.value = true
    return
  }
  githubBinding.value = true
  try {
    const res = await authorizeBindGitHubOAuth('/settings')
    if (unmounted) return
    if (!isAllowedAuthorizeUrl(res.authorizeUrl)) {
      throw new Error(t('github_auth.oauth_start_failed'))
    }
    window.location.assign(res.authorizeUrl)
  } catch (error) {
    if (!unmounted) {
      console.error('发起 GitHub OAuth 绑定失败:', error)
      Message.error(error instanceof Error ? error.message : t('settings.github_bind_failed'))
      githubBinding.value = false
    }
  }
}

function handleDeviceBindSuccess(updated: UserProfile) {
  auth.setUser(updated)
  Message.success(t('settings.github_bound'))
}

async function handleUnbindGitHub() {
  if (githubUnbinding.value) return
  githubUnbinding.value = true
  try {
    const updated = await unbindGitHub()
    if (unmounted) return
    auth.setUser(updated)
    Message.success(t('settings.github_unbound'))
  } catch (error) {
    if (unmounted) return
    console.error('解绑 GitHub 失败:', error)
    Message.error(error instanceof Error ? error.message : t('settings.github_unbind_failed'))
  } finally {
    if (!unmounted) {
      githubUnbinding.value = false
    }
  }
}

async function savePassword() {
  if (passwordSaving.value) return
  if (passwordForm.newPassword.length < 6) {
    Message.warning(t('settings.password_min_length'))
    return
  }
  if (passwordForm.newPassword !== passwordForm.confirmPassword) {
    Message.error(t('settings.password_mismatch'))
    return
  }
  passwordSaving.value = true
  try {
    const hadPassword = Boolean(auth.user?.hasPassword)
    await changePassword(hadPassword ? passwordForm.oldPassword : '', passwordForm.newPassword)
    if (unmounted) return
    await auth.refreshMe()
    if (unmounted) return
    Message.success(hadPassword ? t('settings.password_changed') : t('settings.password_set_success'))
    passwordForm.oldPassword = ''
    passwordForm.newPassword = ''
    passwordForm.confirmPassword = ''
  } catch (error) {
    if (unmounted) return
    console.error('修改密码失败:', error)
    Message.error(error instanceof Error ? error.message : t('settings.password_failed'))
  } finally {
    if (!unmounted) {
      passwordSaving.value = false
    }
  }
}
</script>

<template>
  <div class="settings">
    <a-typography-title :heading="5">{{ $t('settings.title') }}</a-typography-title>

    <a-tabs v-model:active-key="activeTab">
      <a-tab-pane key="profile" :title="$t('settings.tab_profile')">
        <a-form :model="profileForm" layout="vertical" class="settings__form" @submit-success="saveProfile">
          <a-form-item :label="$t('settings.username')">
            <a-input :model-value="auth.user?.username ?? ''" disabled />
          </a-form-item>
          <a-form-item field="displayName" :label="$t('settings.display_name')">
            <a-input v-model="profileForm.displayName" allow-clear />
          </a-form-item>
          <a-form-item
            field="avatarUrl"
            :label="$t('settings.avatar_url')"
            :extra="auth.user?.github ? $t('settings.avatar_hint_github') : $t('settings.avatar_hint')"
          >
            <div class="settings__avatar-row">
              <a-avatar
                :key="avatarPreviewUrl || 'initial'"
                :size="40"
                :image-url="avatarPreviewUrl || undefined"
                object-fit="cover"
                class="settings__avatar-preview"
              >
                {{ avatarInitial }}
                <template #error>{{ avatarInitial }}</template>
              </a-avatar>
              <a-input
                v-model="profileForm.avatarUrl"
                :placeholder="auth.user?.github?.avatarUrl || 'https://…'"
                allow-clear
              />
              <a-button
                v-if="auth.user?.github && profileForm.avatarUrl.trim() !== ''"
                @click="profileForm.avatarUrl = ''"
              >
                {{ $t('settings.use_github_avatar') }}
              </a-button>
            </div>
          </a-form-item>
          <a-form-item field="primaryLanguage" :label="$t('settings.primary_language')">
            <a-select
              v-model="profileForm.primaryLanguage"
              :options="languageList.map((l) => ({ label: l.name, value: l.code }))"
            />
          </a-form-item>
          <a-form-item field="secondaryLanguages" :label="$t('settings.secondary_languages')" :extra="$t('settings.secondary_hint')">
            <a-select
              v-model="profileForm.secondaryLanguages"
              multiple
              :options="languageList.map((l) => ({ label: l.name, value: l.code }))"
            />
          </a-form-item>
          <a-form-item>
            <a-button type="primary" html-type="submit" :loading="profileSaving">{{ $t('settings.save_profile') }}</a-button>
          </a-form-item>
        </a-form>

        <a-divider class="settings__divider" />

        <div class="settings__bindings">
          <a-typography-title :heading="6" class="settings__bindings-title">
            {{ $t('settings.bindings_title') }}
          </a-typography-title>
          <p class="settings__bindings-desc">{{ $t('settings.bindings_desc') }}</p>

          <div class="settings__binding-list">
            <div class="settings__binding-row">
              <div class="settings__binding-info">
                <div class="settings__binding-head">
                  <span class="settings__binding-name">{{ $t('settings.email_label') }}</span>
                  <a-tag v-if="auth.user?.emailBound" size="small" color="green">{{ $t('settings.bound_tag') }}</a-tag>
                  <a-tag v-else size="small">{{ $t('settings.unbound_tag') }}</a-tag>
                  <a-tag v-if="auth.user?.emailBound && !auth.user?.hasPassword" size="small" color="orange">
                    {{ $t('settings.password_unset_tag') }}
                  </a-tag>
                </div>
                <div class="settings__binding-detail">
                  <template v-if="auth.user?.emailBound">{{ auth.user.email }}</template>
                  <template v-else>{{ $t('settings.email_unbound_hint') }}</template>
                </div>
              </div>
              <a-space size="small">
                <a-button
                  v-if="auth.user?.emailBound && !auth.user?.hasPassword"
                  size="small"
                  @click="activeTab = 'security'"
                >
                  {{ $t('settings.go_set_password') }}
                </a-button>
                <a-button size="small" type="outline" @click="openBindEmailModal">
                  {{ auth.user?.emailBound ? $t('settings.change_email') : $t('settings.bind_email') }}
                </a-button>
              </a-space>
            </div>

            <div class="settings__binding-row">
              <div class="settings__binding-info">
                <div class="settings__binding-head">
                  <span class="settings__binding-name">GitHub</span>
                  <a-tag v-if="auth.user?.github" size="small" color="green">{{ $t('settings.bound_tag') }}</a-tag>
                  <a-tag v-else size="small">{{ $t('settings.unbound_tag') }}</a-tag>
                </div>
                <div class="settings__binding-detail">
                  <template v-if="auth.user?.github">@{{ auth.user.github.login }}</template>
                  <template v-else-if="githubConfigLoadFailed">{{ $t('settings.github_config_load_failed') }}</template>
                  <template v-else-if="githubConfig && !githubConfig.enabled">{{ $t('settings.github_disabled_hint') }}</template>
                  <template v-else>{{ $t('settings.github_unbound_hint') }}</template>
                </div>
              </div>
              <a-space size="small">
                <template v-if="auth.user?.github">
                  <a-tooltip v-if="!canUnbindGitHub" :content="$t('settings.unbind_github_guard')">
                    <a-button size="small" status="danger" disabled>{{ $t('settings.unbind_github') }}</a-button>
                  </a-tooltip>
                  <a-popconfirm v-else :content="$t('settings.unbind_github_confirm')" @ok="handleUnbindGitHub">
                    <a-button size="small" status="danger" :loading="githubUnbinding">
                      {{ $t('settings.unbind_github') }}
                    </a-button>
                  </a-popconfirm>
                </template>
                <a-button
                  v-else-if="githubConfig?.enabled"
                  size="small"
                  type="outline"
                  :loading="githubBinding"
                  @click="startBindGitHub"
                >
                  {{ $t('settings.bind_github') }}
                </a-button>
              </a-space>
            </div>
          </div>
        </div>
      </a-tab-pane>

      <a-tab-pane key="security" :title="$t('settings.tab_security')">
        <a-alert v-if="auth.user && !auth.user.hasPassword" type="info" class="settings__alert">
          {{ $t('settings.set_password_hint') }}
        </a-alert>

        <a-form :model="passwordForm" layout="vertical" class="settings__form" @submit-success="savePassword">
          <a-form-item
            v-if="auth.user?.hasPassword"
            field="oldPassword"
            :label="$t('settings.old_password')"
            required
            :rules="[{ required: true, message: $t('settings.old_password_required') }]"
          >
            <a-input-password v-model="passwordForm.oldPassword" allow-clear />
          </a-form-item>
          <a-form-item
            field="newPassword"
            :label="$t('settings.new_password')"
            required
            :rules="[{ required: true, message: $t('settings.new_password_required') }]"
          >
            <a-input-password v-model="passwordForm.newPassword" allow-clear />
          </a-form-item>
          <a-form-item
            field="confirmPassword"
            :label="$t('settings.confirm_password')"
            required
            :rules="[{ required: true, message: $t('settings.confirm_password_required') }]"
          >
            <a-input-password v-model="passwordForm.confirmPassword" allow-clear />
          </a-form-item>
          <a-form-item>
            <a-button type="primary" html-type="submit" :loading="passwordSaving">
              {{ auth.user?.hasPassword ? $t('settings.change_password') : $t('settings.set_password') }}
            </a-button>
          </a-form-item>
        </a-form>
      </a-tab-pane>
    </a-tabs>

    <a-modal
      v-model:visible="emailModalVisible"
      :title="auth.user?.emailBound ? $t('settings.change_email') : $t('settings.bind_email')"
      :mask-closable="false"
      :on-before-ok="submitBindEmail"
      @cancel="resetEmailModal"
    >
      <a-form :model="emailForm" layout="vertical" @submit.prevent>
        <a-form-item field="email" :label="$t('settings.email_label')" required>
          <a-input v-model="emailForm.email" placeholder="name@example.com" allow-clear />
        </a-form-item>
        <a-form-item field="emailCode" :label="$t('settings.email_code_label')" required>
          <div class="settings__code-row">
            <a-input v-model="emailForm.emailCode" :placeholder="$t('settings.email_code_placeholder')" allow-clear />
            <a-button :loading="sendingEmailCode" :disabled="emailCodeCountdown > 0" @click="sendEmailBindCode">
              {{ emailCodeCountdown > 0 ? $t('settings.resend_code', { seconds: emailCodeCountdown }) : $t('settings.send_code') }}
            </a-button>
          </div>
        </a-form-item>
        <template v-if="!auth.user?.hasPassword">
          <a-form-item
            field="password"
            :label="$t('settings.initial_password')"
            :extra="$t('settings.initial_password_hint')"
            required
          >
            <a-input-password v-model="emailForm.password" :placeholder="$t('settings.new_password')" />
          </a-form-item>
          <a-form-item field="confirmPassword" :label="$t('settings.confirm_password')" required>
            <a-input-password v-model="emailForm.confirmPassword" :placeholder="$t('settings.confirm_password_required')" />
          </a-form-item>
        </template>
      </a-form>
    </a-modal>

    <GitHubDeviceModal v-model:visible="deviceModalVisible" mode="bind" @bind-success="handleDeviceBindSuccess" />
  </div>
</template>

<style scoped lang="scss">
.settings {
  &__form {
    max-width: 480px;
  }

  &__avatar-row {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;

    @media (max-width: 520px) {
      flex-wrap: wrap;
    }
  }

  &__avatar-preview {
    flex-shrink: 0;
    background-color: rgb(var(--primary-6));
  }

  &__divider {
    max-width: 640px;
  }

  &__alert {
    max-width: 480px;
    margin-bottom: 16px;
  }

  &__bindings {
    max-width: 640px;
  }

  &__bindings-title {
    margin: 0 0 4px;
  }

  &__bindings-desc {
    margin: 0 0 14px;
    color: var(--color-text-3);
    font-size: 13px;
  }

  &__binding-list {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  &__binding-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    padding: 12px 16px;
    border-radius: 6px;
    background-color: var(--color-fill-1);
    border: 1px solid var(--color-border-2);
  }

  &__binding-info {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  &__binding-head {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }

  &__binding-name {
    font-weight: 500;
    color: var(--color-text-1);
  }

  &__binding-detail {
    color: var(--color-text-2);
    font-size: 13px;
  }

  &__code-row {
    display: flex;
    gap: 8px;
    width: 100%;
  }
}
</style>
