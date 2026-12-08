<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { ApiError } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { useSiteStore } from '../stores/site'
import { useUiStore } from '../stores/ui'
import { useLocaleStore } from '@/i18n'

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const site = useSiteStore()
const ui = useUiStore()
const localeStore = useLocaleStore()

const mobileMenuOpen = ref(false)

function openLink(url: string) {
  window.open(url, '_blank', 'noopener')
}

const primaryLanguage = computed(() => auth.user?.primaryLanguage ?? '')
const secondaryLanguages = computed(() => auth.user?.secondaryLanguages ?? [])
const otherLanguages = computed(() => {
  const used = new Set([primaryLanguage.value, ...secondaryLanguages.value])
  return site.languages.filter((lang) => !used.has(lang.code))
})
const currentLanguageLabel = computed(() =>
  ui.currentLanguage ? site.languageName(ui.currentLanguage) : t('menubar.work_language'),
)

function chooseLanguage(code: string) {
  ui.setCurrentLanguage(code)
}

function navigateTo(target: Parameters<typeof router.push>[0]) {
  mobileMenuOpen.value = false
  void router.push(target)
}

async function logout() {
  mobileMenuOpen.value = false
  auth.logout()
  site.clearSessionData()
  await router.replace({ name: 'login' })
}

onMounted(async () => {
  try {
    await auth.fetchMe()
    if (!ui.currentLanguage && auth.user?.primaryLanguage) {
      ui.setCurrentLanguage(auth.user.primaryLanguage)
    }
  } catch (error) {
    // 401 由全局处理器统一跳转登录页，这里只处理其余失败
    if (error instanceof ApiError && error.status === 401) {
      return
    }
    console.error('加载用户信息失败:', error)
    Message.error(t('menubar.load_user_info_failed'))
  }

  await Promise.all([site.loadFollowed(), site.loadLanguages(), site.loadLinks()])
})
</script>

<template>
  <a-layout class="shell">
    <a-layout-header class="shell__header">
      <div class="shell__left">
        <router-link to="/dashboard" class="shell__brand">
          <img src="/favicon.svg" alt="TransCraft" class="shell__logo" />
          <span class="shell__name">TransCraft</span>
        </router-link>

        <nav class="shell__nav shell__desktop-only">
          <router-link
            to="/dashboard"
            class="shell__nav-item"
            :class="{ 'shell__nav-item--active': route.name === 'dashboard' }"
          >
            {{ $t('menubar.dashboard') }}
          </router-link>

          <a-dropdown trigger="hover">
            <span class="shell__nav-item">{{ $t('common.project') }} <icon-down /></span>
            <template #content>
              <a-doption v-if="site.followedFailed" @click="site.loadFollowed">{{ $t('menubar.load_failed_and_retry') }}</a-doption>
              <a-doption v-else-if="site.followed.length === 0" disabled>{{ $t('common.no_followed_projects') }}</a-doption>
              <a-doption
                v-for="project in site.followed"
                :key="project.id"
                @click="router.push({ name: 'project-detail', params: { slug: project.slug } })"
              >
                {{ project.name }}
              </a-doption>
              <a-divider class="shell__dropdown-divider" />
              <a-doption @click="router.push({ name: 'projects' })">{{ $t('menubar.all_projects') }}</a-doption>
            </template>
          </a-dropdown>

          <a-dropdown trigger="hover">
            <span class="shell__nav-item">{{ currentLanguageLabel }} <icon-down /></span>
            <template #content>
              <a-dgroup v-if="primaryLanguage" :title="$t('menubar.primary_language')">
                <a-doption @click="chooseLanguage(primaryLanguage)">
                  {{ site.languageName(primaryLanguage) }}
                </a-doption>
              </a-dgroup>
              <a-dgroup v-if="secondaryLanguages.length > 0" :title="$t('menubar.secondary_language')">
                <a-doption
                  v-for="code in secondaryLanguages"
                  :key="code"
                  @click="chooseLanguage(code)"
                >
                  {{ site.languageName(code) }}
                </a-doption>
              </a-dgroup>
              <a-dgroup v-if="otherLanguages.length > 0" :title="$t('menubar.additional_languages')">
                <a-doption v-for="lang in otherLanguages" :key="lang.code" @click="chooseLanguage(lang.code)">
                  {{ lang.name }}
                </a-doption>
              </a-dgroup>
              <a-doption v-if="site.languagesFailed" @click="site.loadLanguages">{{ $t('menubar.load_failed_and_retry') }}</a-doption>
              <a-doption v-else-if="site.languages.length === 0 && !primaryLanguage" disabled>
                {{ $t('menubar.loading_language_list') }}
              </a-doption>
            </template>
          </a-dropdown>
        </nav>
      </div>

      <div class="shell__right">
        <router-link v-if="auth.canManage" to="/admin" class="shell__nav-item shell__desktop-only">
          {{ $t('menubar.management') }}
        </router-link>

        <a-tooltip :content="ui.theme === 'dark' ? $t('menubar.switch_light_theme') : $t('menubar.switch_dark_theme')">
          <a-button
            type="text"
            shape="circle"
            class="shell__icon-btn"
            :aria-label="$t('menubar.switch_theme')"
            @click="ui.toggleTheme()"
          >
            <template #icon>
              <icon-sun v-if="ui.theme === 'dark'" />
              <icon-moon v-else />
            </template>
          </a-button>
        </a-tooltip>

        <a-dropdown trigger="hover" class="shell__desktop-only">
          <span class="shell__nav-item shell__desktop-only">
            <icon-language /> {{ localeStore.current.label }} <icon-down />
          </span>
          <template #content>
            <a-doption
              v-for="item in localeStore.locales"
              :key="item.code"
              :disabled="item.code === localeStore.locale"
              @click="localeStore.setLocale(item.code)"
            >
              {{ item.label }}
            </a-doption>
          </template>
        </a-dropdown>

        <a-dropdown trigger="hover" class="shell__desktop-only">
          <span class="shell__nav-item shell__desktop-only"><icon-plus /> {{ $t('menubar.add') }}</span>
          <template #content>
            <a-doption @click="router.push({ name: 'project-new' })">{{ $t('common.add_project') }}</a-doption>
            <a-doption @click="router.push({ name: 'component-new' })">{{ $t('menubar.add_component') }}</a-doption>
          </template>
        </a-dropdown>

        <a-dropdown trigger="hover">
          <a-avatar
            :key="auth.user?.avatarUrl || 'initial'"
            :size="28"
            :image-url="auth.user?.avatarUrl || undefined"
            object-fit="cover"
            class="shell__avatar"
          >
            {{ auth.user?.displayName?.charAt(0) ?? '?' }}
            <template #error>{{ auth.user?.displayName?.charAt(0) ?? '?' }}</template>
          </a-avatar>
          <template #content>
            <a-doption
              :disabled="!auth.user"
              @click="router.push({ name: 'user-home', params: { name: auth.user?.username } })"
            >
              {{ $t('menubar.user_home') }}
            </a-doption>
            <a-doption @click="router.push({ name: 'settings' })">{{ $t('menubar.settings') }}</a-doption>
            <a-doption @click="logout">{{ $t('menubar.sign_out') }}</a-doption>
          </template>
        </a-dropdown>

        <a-dropdown trigger="hover" class="shell__desktop-only">
          <span class="shell__nav-item shell__desktop-only"><icon-more /> {{ $t('menubar.more') }}</span>
          <template #content>
            <a-doption v-if="site.links.contact" @click="openLink(site.links.contact)">{{ $t('menubar.contact_admin') }}</a-doption>
            <a-doption v-if="site.links.docs" @click="openLink(site.links.docs)">{{ $t('menubar.docs') }}</a-doption>
            <a-doption v-if="site.links.contribute" @click="openLink(site.links.contribute)">{{ $t('menubar.contribute') }}</a-doption>
            <a-doption v-if="site.links.support" @click="openLink(site.links.support)">{{ $t('menubar.support') }}</a-doption>
            <a-doption @click="router.push({ name: 'about' })">{{ $t('menubar.about') }}</a-doption>
          </template>
        </a-dropdown>

        <a-button
          type="text"
          shape="circle"
          class="shell__mobile-only shell__icon-btn"
          :aria-label="$t('menubar.menu')"
          @click="mobileMenuOpen = true"
        >
          <template #icon><icon-menu /></template>
        </a-button>
      </div>
    </a-layout-header>

    <a-drawer v-model:visible="mobileMenuOpen" :title="$t('menubar.menu')" :footer="false" width="280px">
      <div class="shell__drawer">
        <a-button type="text" long class="shell__drawer-link" @click="navigateTo({ name: 'dashboard' })">
          {{ $t('menubar.dashboard') }}
        </a-button>
        <a-button type="text" long class="shell__drawer-link" @click="navigateTo({ name: 'projects' })">
          {{ $t('menubar.all_projects') }}
        </a-button>
        <a-button type="text" long class="shell__drawer-link" @click="navigateTo({ name: 'project-new' })">
          {{ $t('common.add_project') }}
        </a-button>
        <a-button type="text" long class="shell__drawer-link" @click="navigateTo({ name: 'component-new' })">
          {{ $t('menubar.add_component') }}
        </a-button>
        <a-button
          v-if="auth.canManage"
          type="text"
          long
          class="shell__drawer-link"
          @click="navigateTo({ name: 'admin' })"
        >
          {{ $t('menubar.management') }}
        </a-button>
        <a-divider class="shell__dropdown-divider" />
        <div class="shell__drawer-label">{{ $t('menubar.work_language') }}</div>
        <a-select
          :model-value="ui.currentLanguage"
          size="small"
          @change="(val) => chooseLanguage(String(val))"
        >
          <a-option v-for="lang in site.languages" :key="lang.code" :value="lang.code">{{ lang.name }}</a-option>
        </a-select>
        <div class="shell__drawer-label">{{ localeStore.current.label }}</div>
        <a-radio-group
          :model-value="localeStore.locale"
          type="button"
          size="small"
          @change="(val) => localeStore.setLocale(val as typeof localeStore.locale)"
        >
          <a-radio v-for="item in localeStore.locales" :key="item.code" :value="item.code">{{ item.label }}</a-radio>
        </a-radio-group>
        <a-divider class="shell__dropdown-divider" />
        <a-button
          v-if="site.links.contact"
          type="text"
          long
          class="shell__drawer-link"
          @click="openLink(site.links.contact)"
        >
          {{ $t('menubar.contact_admin') }}
        </a-button>
        <a-button
          v-if="site.links.docs"
          type="text"
          long
          class="shell__drawer-link"
          @click="openLink(site.links.docs)"
        >
          {{ $t('menubar.docs') }}
        </a-button>
        <a-button
          v-if="site.links.contribute"
          type="text"
          long
          class="shell__drawer-link"
          @click="openLink(site.links.contribute)"
        >
          {{ $t('menubar.contribute') }}
        </a-button>
        <a-button
          v-if="site.links.support"
          type="text"
          long
          class="shell__drawer-link"
          @click="openLink(site.links.support)"
        >
          {{ $t('menubar.support') }}
        </a-button>
        <a-button type="text" long class="shell__drawer-link" @click="navigateTo({ name: 'about' })">
          {{ $t('menubar.about') }}
        </a-button>
      </div>
    </a-drawer>

    <a-layout-content class="shell__content">
      <router-view />
    </a-layout-content>
  </a-layout>
</template>

<style scoped lang="scss">
.shell {
  min-height: 100%;

  &__header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    // 站点顶栏按 50px 设计
    height: 50px;
    padding: 0 24px;
    background-color: var(--color-bg-2);
    border-bottom: 1px solid var(--color-border-2);
  }

  &__left,
  &__right,
  &__nav {
    display: flex;
    align-items: center;
    gap: 16px;
    min-width: 0;
  }

  &__brand {
    display: flex;
    align-items: center;
    gap: 8px;
    text-decoration: none;
    color: var(--color-text-1);
    white-space: nowrap;
    flex-shrink: 0;
  }

  &__logo {
    width: 24px;
    height: 24px;
  }

  &__name {
    font-size: 16px;
    font-weight: 600;
  }

  &__nav-item {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--color-text-2);
    text-decoration: none;
    cursor: pointer;
    font-size: 14px;
    white-space: nowrap;
    flex-shrink: 0;

    &:hover,
    &--active {
      color: rgb(var(--primary-6));
    }
  }

  &__icon-btn {
    flex-shrink: 0;
  }

  &__avatar {
    cursor: pointer;
    flex-shrink: 0;
    background-color: rgb(var(--primary-6));
  }

  // 下拉内的分割线紧凑化，避免默认间距把短菜单撑得过高
  &__dropdown-divider {
    margin: 4px 0;
  }

  &__mobile-only {
    display: none;
  }

  &__drawer {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  &__drawer-link {
    justify-content: flex-start;
  }

  &__drawer-label {
    font-size: 12px;
    color: var(--color-text-3);
    margin-top: 4px;
  }

  &__content {
    padding: 24px;
    max-width: 1200px;
    width: 100%;
    margin: 0 auto;
  }

  @media (max-width: 900px) {
    &__header {
      padding: 0 12px;
    }

    &__left,
    &__right {
      gap: 8px;
    }

    &__desktop-only {
      display: none;
    }

    &__mobile-only {
      display: inline-flex;
    }

    &__content {
      padding: 16px 12px;
    }
  }
}
</style>
