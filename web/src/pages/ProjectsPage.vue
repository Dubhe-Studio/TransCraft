<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { followProject, siteProjects, unfollowProject, type ProjectSort } from '../api/project'
import type { ProjectSummary } from '../api/types'
import { formatDate } from '../format'
import { useLocaleStore } from '@/i18n'
import { useSiteStore } from '../stores/site'

const PAGE_SIZE = 20

const { t } = useI18n()

const router = useRouter()
const localeStore = useLocaleStore()
const site = useSiteStore()

const projects = ref<ProjectSummary[]>([])
const sort = ref<ProjectSort>('name')
const keyword = ref('')
const currentPage = ref(1)
const followBusyIds = ref(new Set<number>())
const loading = ref(true)
const loadError = ref('')
let loadSeq = 0

const filteredProjects = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  if (!q) return projects.value
  return projects.value.filter(
    (p) =>
      p.name.toLowerCase().includes(q)
      || p.namespace.toLowerCase().includes(q)
      || p.description.toLowerCase().includes(q),
  )
})

const pagedProjects = computed(() => {
  const start = (currentPage.value - 1) * PAGE_SIZE
  return filteredProjects.value.slice(start, start + PAGE_SIZE)
})

async function load() {
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  try {
    const list = await siteProjects(sort.value)
    if (seq !== loadSeq) return
    projects.value = list
    currentPage.value = 1
  } catch (error) {
    if (seq !== loadSeq) return
    console.error('加载全部项目失败:', error)
    loadError.value = error instanceof Error ? error.message : t('projects.load_failed')
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

onMounted(load)

function changeSort(value: ProjectSort) {
  sort.value = value
  void load()
}

function isFollowed(project: ProjectSummary): boolean {
  if (typeof project.followed === 'boolean') return project.followed
  return site.followed.some((f) => f.id === project.id)
}

async function toggleFollow(project: ProjectSummary) {
  if (followBusyIds.value.has(project.id)) return
  followBusyIds.value = new Set(followBusyIds.value).add(project.id)
  const nextState = !isFollowed(project)
  try {
    if (nextState) {
      await followProject(project.id)
    } else {
      await unfollowProject(project.id)
    }
    project.followed = nextState
    await site.loadFollowed()
    Message.success(nextState ? t('projects.followed_success') : t('projects.unfollowed_success'))
  } catch (error) {
    console.error('切换关注状态失败:', error)
    Message.error(error instanceof Error ? error.message : t('projects.follow_failed'))
  } finally {
    const next = new Set(followBusyIds.value)
    next.delete(project.id)
    followBusyIds.value = next
  }
}

function openProject(project: ProjectSummary) {
  void router.push({ name: 'project-detail', params: { slug: project.slug } })
}
</script>

<template>
  <div class="projects">
    <div class="projects__header">
      <a-typography-title :heading="5" style="margin: 0">{{ $t('projects.title') }}</a-typography-title>
      <a-space wrap>
        <a-input-search
          v-model="keyword"
          :placeholder="$t('projects.search_placeholder')"
          allow-clear
          class="projects__search"
          @input="currentPage = 1"
          @clear="currentPage = 1"
        />
        <a-radio-group
          :model-value="sort"
          type="button"
          @change="changeSort($event as ProjectSort)"
        >
          <a-radio value="name">{{ $t('projects.sort_by_name') }}</a-radio>
          <a-radio value="creator">{{ $t('projects.sort_by_creator') }}</a-radio>
          <a-radio value="activity">{{ $t('projects.sort_by_activity') }}</a-radio>
        </a-radio-group>
        <a-button type="primary" @click="router.push({ name: 'project-new' })">
          <template #icon><icon-plus /></template>
          {{ $t('common.add_project') }}
        </a-button>
      </a-space>
    </div>

    <a-spin :loading="loading" class="projects__spin">
      <a-result v-if="loadError" status="error" :title="loadError">
        <template #extra>
          <a-button type="primary" @click="load">{{ $t('common.retry') }}</a-button>
        </template>
      </a-result>
      <a-empty v-else-if="filteredProjects.length === 0" :description="$t('projects.empty')" />
      <template v-else>
        <a-list :bordered="true">
          <a-list-item v-for="project in pagedProjects" :key="project.id">
            <div class="projects__row" @click="openProject(project)">
              <div class="projects__main">
                <span class="projects__name">{{ project.name }}</span>
                <a-tag size="small" class="projects__namespace">{{ project.namespace }}</a-tag>
                <span class="projects__description">{{ project.description }}</span>
              </div>
              <div class="projects__meta">
                <span>{{ $t('projects.created_by', { name: project.createdBy }) }}</span>
                <span>{{ project.lastContributionAt ? $t('projects.last_contribution', { date: formatDate(project.lastContributionAt, localeStore.current.bcp47) }) : $t('projects.no_contribution') }}</span>
                <a-button
                  size="mini"
                  :type="isFollowed(project) ? 'secondary' : 'outline'"
                  :loading="followBusyIds.has(project.id)"
                  @click.stop="toggleFollow(project)"
                >
                  {{ isFollowed(project) ? $t('projects.unfollow') : $t('projects.follow') }}
                </a-button>
              </div>
            </div>
          </a-list-item>
        </a-list>
        <div v-if="filteredProjects.length > PAGE_SIZE" class="projects__pagination">
          <a-pagination
            v-model:current="currentPage"
            :total="filteredProjects.length"
            :page-size="PAGE_SIZE"
            hide-on-single-page
          />
        </div>
      </template>
    </a-spin>
  </div>
</template>

<style scoped lang="scss">
.projects {
  &__header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 16px;
  }

  &__search {
    width: 220px;
  }

  &__spin {
    width: 100%;
  }

  &__row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px 16px;
    width: 100%;
    cursor: pointer;
  }

  &__main {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1;
  }

  &__name {
    font-weight: 500;
    color: var(--color-text-1);
    flex-shrink: 0;
  }

  &__namespace {
    flex-shrink: 0;
  }

  &__description {
    color: var(--color-text-3);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  &__meta {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-shrink: 0;
    color: var(--color-text-3);
    font-size: 13px;
  }

  &__pagination {
    display: flex;
    justify-content: flex-end;
    margin-top: 16px;
  }
}
</style>
