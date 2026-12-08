<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { userProfile } from '../api/user'
import { useSiteStore } from '../stores/site'
import type { UserPublicProfile } from '../api/types'

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const site = useSiteStore()

const username = computed(() => String(route.params.name))

const profile = ref<UserPublicProfile | null>(null)
const loading = ref(true)
const loadError = ref('')
let loadSeq = 0

async function load() {
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  profile.value = null
  try {
    const data = await userProfile(username.value)
    if (seq !== loadSeq) return
    profile.value = data
  } catch (error) {
    if (seq !== loadSeq) return
    console.error('加载用户主页失败:', error)
    loadError.value = error instanceof Error ? error.message : t('user_home.load_failed')
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

onMounted(load)

watch(username, () => {
  if (route.name === 'user-home') load()
})
</script>

<template>
  <div class="user-home">
    <a-spin :loading="loading" class="user-home__spin">
      <a-result v-if="loadError" status="error" :title="loadError">
        <template #extra>
          <a-button type="primary" @click="load">{{ $t('common.retry') }}</a-button>
        </template>
      </a-result>

      <template v-else-if="profile">
        <div class="user-home__card">
          <a-avatar
            :key="profile.avatarUrl || 'initial'"
            :size="64"
            :image-url="profile.avatarUrl || undefined"
            object-fit="cover"
          >
            {{ profile.displayName.slice(0, 1) }}
            <template #error>{{ profile.displayName.slice(0, 1) }}</template>
          </a-avatar>
          <div>
            <a-typography-title :heading="5" style="margin: 0">
              {{ profile.displayName }}
              <a-typography-text type="secondary">@{{ profile.username }}</a-typography-text>
            </a-typography-title>
            <a-typography-text type="secondary">
              {{ $t('user_home.primary_language', { language: site.languageName(profile.primaryLanguage) }) }}
              <template v-if="profile.secondaryLanguages.length > 0">
                · {{ $t('user_home.secondary_languages', { languages: profile.secondaryLanguages.map(site.languageName).join($t('common.list_separator')) }) }}
              </template>
            </a-typography-text>
          </div>
        </div>

        <a-typography-title :heading="6">{{ $t('user_home.followed_projects') }}</a-typography-title>
        <a-empty v-if="profile.followed.length === 0" :description="$t('common.no_followed_projects')" />
        <a-list v-else :data="profile.followed" :bordered="false">
          <template #item="{ item }">
            <a-list-item class="user-home__project" @click="router.push({ name: 'project-detail', params: { slug: item.slug } })">
              <a-list-item-meta :title="item.name" :description="item.description">
                <template #avatar>
                  <icon-folder class="user-home__folder" />
                </template>
              </a-list-item-meta>
            </a-list-item>
          </template>
        </a-list>
      </template>
    </a-spin>
  </div>
</template>

<style scoped lang="scss">
.user-home {
  max-width: 720px;

  &__spin {
    width: 100%;
  }

  &__card {
    display: flex;
    align-items: center;
    gap: 16px;
    margin-bottom: 24px;
  }

  &__project {
    cursor: pointer;

    &:hover {
      background-color: var(--color-fill-1);
    }
  }

  &__folder {
    color: rgb(var(--primary-6));
    font-size: 24px;
  }
}
</style>
