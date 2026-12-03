<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import {
  addMember,
  deleteProject,
  followProject,
  projectDetail,
  projectLanguageProgress,
  projectMembers,
  projectProgress,
  removeMember,
  unfollowProject,
  updateMemberRole,
  updateProject,
} from '../api/project'
import { useUserPicker } from '../composables/useUserPicker'
import { toLangSegment } from '../langSegment'
import { useSiteStore } from '../stores/site'
import { supportedLanguages } from '../api/language'
import {
  createProjectGroup,
  deleteProjectGroup,
  projectGroups,
  updateProjectGroup,
} from '../api/group'
import { validSlug } from '../slug'
import type {
  LanguageInfo,
  LanguageProgress as LanguageProgressRow,
  PartProgress,
  ProgressRow,
  ProjectDetail,
  ProjectGroup,
  ProjectInput,
  ProjectMember,
  ProjectRole,
} from '../api/types'
import ProgressTable from '../components/ProgressTable.vue'
import LanguageProgress from '../components/LanguageProgress.vue'
import PartEditModal from '../components/PartEditModal.vue'
import { useUiStore } from '../stores/ui'

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const ui = useUiStore()
const site = useSiteStore()

// 项目以地址中的 slug 定位，内部接口再按解析出的 id 调用；slug 可被设置页修改，始终从地址实时取
const projectSlug = computed(() => String(route.params.slug))
const projectId = ref(0)

const detail = ref<ProjectDetail | null>(null)
const partRows = ref<PartProgress[]>([])
const memberList = ref<ProjectMember[]>([])
const groupList = ref<ProjectGroup[]>([])
const languageList = ref<LanguageInfo[]>([])
const languageRows = ref<LanguageProgressRow[]>([])
const activeTab = ref('parts')
const loading = ref(true)
const loadError = ref('')

// 当前用户在项目内的管理权限：站点管理员/所有者或项目所有者/维护者
const canManage = computed(
  () => Boolean(detail.value?.canManage ?? (detail.value?.role === 'owner' || detail.value?.role === 'maintainer')),
)

function roleLabel(role: ProjectRole): string {
  return t(`member.role.${role}`)
}

// 路由组件复用（关注列表连续打开两个项目、设置页改 slug）时旧请求不得覆盖新数据
let loadSeq = 0

async function load() {
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  projectId.value = 0
  detail.value = null
  partRows.value = []
  memberList.value = []
  groupList.value = []
  languageRows.value = []
  addVisible.value = false
  groupVisible.value = false
  partEditing.value = null
  try {
    const project = await projectDetail(projectSlug.value)
    if (seq !== loadSeq) return
    projectId.value = project.id
    const [progressRows, members, groups, langs, langRows] = await Promise.all([
      projectProgress(project.id, ui.currentLanguage),
      projectMembers(project.id),
      projectGroups(project.id),
      supportedLanguages(),
      projectLanguageProgress(project.id),
    ])
    if (seq !== loadSeq) return
    detail.value = project
    partRows.value = progressRows
    memberList.value = members
    groupList.value = groups
    languageList.value = langs
    languageRows.value = langRows
    syncSettingsForm(project)
  } catch (error) {
    if (seq !== loadSeq) return
    console.error('加载项目详情失败:', error)
    loadError.value = error instanceof Error ? error.message : t('project_detail.load_failed')
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

// 部件进度跟随当前工作语言变化；快速切换时旧请求不得覆盖新数据
let partsSeq = 0
watch(() => ui.currentLanguage, async () => {
  if (!projectId.value) return
  const seq = ++partsSeq
  try {
    const rows = await projectProgress(projectId.value, ui.currentLanguage)
    if (seq !== partsSeq) return
    partRows.value = rows
  } catch (error) {
    if (seq !== partsSeq) return
    console.error('加载部件进度失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.parts_load_failed'))
  }
})

onMounted(load)

// slug 变化（切换到另一项目或设置页改名）后重置页签并重取
watch(() => route.params.slug, () => {
  if (route.name === 'project-detail') {
    activeTab.value = 'parts'
    void load()
  }
})

// 添加成员
const addVisible = ref(false)
const addForm = reactive<{ username: string; role: ProjectRole }>({ username: '', role: 'translator' })
const addSubmitting = ref(false)
const {
  searching: userSearching,
  options: availableMemberOptions,
  loadCandidates: loadUserCandidates,
} = useUserPicker(memberList)

const groupMemberOptions = computed(() => {
  const map = new Map<string, string>()
  for (const m of memberList.value) {
    map.set(m.username, `${m.displayName} (@${m.username})`)
  }
  for (const username of groupForm.members) {
    if (!map.has(username)) {
      map.set(username, username)
    }
  }
  return [...map.entries()].map(([value, label]) => ({ label, value }))
})

function openAddMemberModal() {
  addForm.username = ''
  addForm.role = 'translator'
  addVisible.value = true
  void loadUserCandidates()
}

async function changeMemberRole(member: ProjectMember, role: ProjectRole) {
  const previous = member.role
  member.role = role
  try {
    await updateMemberRole(projectId.value, member.username, role)
    Message.success(t('member.role_updated', { name: member.displayName, role: roleLabel(role) }))
  } catch (error) {
    member.role = previous
    console.error('修改成员角色失败:', error)
    Message.error(error instanceof Error ? error.message : t('member.role_update_failed'))
  }
}

// 返回是否允许关闭弹窗，校验失败或提交失败时保持弹窗打开
async function submitAddMember(): Promise<boolean> {
  if (!addForm.username) {
    Message.error(t('member.username_required'))
    return false
  }
  addSubmitting.value = true
  try {
    memberList.value = await addMember(projectId.value, addForm.username, addForm.role)
    Message.success(t('member.added'))
    addForm.username = ''
    addForm.role = 'translator'
    return true
  } catch (error) {
    console.error('添加成员失败:', error)
    Message.error(error instanceof Error ? error.message : t('member.add_failed'))
    return false
  } finally {
    addSubmitting.value = false
  }
}

async function confirmRemove(member: ProjectMember) {
  try {
    await removeMember(projectId.value, member.username)
    memberList.value = memberList.value.filter((m) => m.username !== member.username)
    Message.success(t('member.removed', { name: member.displayName }))
  } catch (error) {
    console.error('移除成员失败:', error)
    Message.error(error instanceof Error ? error.message : t('member.remove_failed'))
  }
}

// 用户组编辑弹窗：editing 为 null 表示新建；批准权限单独用布尔承载，提交时展开为权限列表
const groupVisible = ref(false)
const groupEditing = ref<ProjectGroup | null>(null)
const groupForm = reactive<{ name: string; approve: boolean; members: string[] }>({
  name: '',
  approve: false,
  members: [],
})
const groupSubmitting = ref(false)

function openCreateGroup() {
  groupEditing.value = null
  groupForm.name = ''
  groupForm.approve = false
  groupForm.members = []
  groupVisible.value = true
}

function openEditGroup(group: ProjectGroup) {
  groupEditing.value = group
  groupForm.name = group.name
  groupForm.approve = group.permissions.includes('approve')
  groupForm.members = [...group.members]
  groupVisible.value = true
}

// 返回是否允许关闭弹窗，校验失败或提交失败时保持弹窗打开
async function submitGroup(): Promise<boolean> {
  const name = groupForm.name.trim()
  if (!name) {
    Message.error(t('project_detail.group.name_required'))
    return false
  }
  groupSubmitting.value = true
  const input = {
    name,
    permissions: groupForm.approve ? ['approve'] : [],
    members: groupForm.members,
  }
  try {
    const editing = groupEditing.value
    groupList.value = editing
      ? await updateProjectGroup(projectId.value, editing.id, input)
      : await createProjectGroup(projectId.value, input)
    Message.success(editing ? t('project_detail.group.updated') : t('project_detail.group.created'))
    return true
  } catch (error) {
    console.error('保存用户组失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.save_failed'))
    return false
  } finally {
    groupSubmitting.value = false
  }
}

async function confirmDeleteGroup(group: ProjectGroup) {
  try {
    await deleteProjectGroup(projectId.value, group.id)
    groupList.value = groupList.value.filter((item) => item.id !== group.id)
    Message.success(t('project_detail.group.deleted', { name: group.name }))
  } catch (error) {
    console.error('删除用户组失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.delete_failed'))
  }
}

// 设置表单，随项目详情同步；VCS 与部件文件配置在部件级管理，不在项目设置中
const settingsForm = reactive<ProjectInput>({
  name: '',
  slug: '',
  namespace: '',
  description: '',
  fileMask: '',
  templatePath: '',
  referenceLanguage: 'en_us',
})
const settingsSaving = ref(false)

function syncSettingsForm(project: ProjectDetail) {
  settingsForm.name = project.name
  settingsForm.slug = project.slug
  settingsForm.namespace = project.namespace
  settingsForm.description = project.description
  settingsForm.fileMask = project.fileMask
  settingsForm.templatePath = project.templatePath
  settingsForm.referenceLanguage = project.referenceLanguage
}

async function saveSettings() {
  const name = settingsForm.name.trim()
  const namespace = settingsForm.namespace.trim()
  const slug = settingsForm.slug.trim()
  if (!name) {
    Message.error(t('project.name_required'))
    return
  }
  if (!namespace) {
    Message.error(t('project.namespace_required'))
    return
  }
  if (!validSlug(slug)) {
    Message.error(t('slug.invalid'))
    return
  }
  settingsSaving.value = true
  try {
    detail.value = await updateProject(projectId.value, {
      ...settingsForm,
      name,
      namespace,
      slug,
      description: settingsForm.description.trim(),
      fileMask: settingsForm.fileMask.trim(),
      templatePath: settingsForm.templatePath.trim(),
    })
    Message.success(t('project_detail.settings_saved'))
    // slug 改变后地址需要跟上新标识，历史记录里不留下旧地址
    if (slug !== projectSlug.value) {
      router.replace({ name: 'project-detail', params: { slug } })
    }
  } catch (error) {
    console.error('保存项目设置失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.save_failed'))
  } finally {
    settingsSaving.value = false
  }
}

// 经 store 的 setter 切换以写入本地记录，刷新后不丢语言；切换会触发 watch 重新加载
// Arco change 事件的值类型含多选数组形态，此处统一按单值取字符串
function changeLanguage(value: string | number | boolean | Record<string, unknown> | (string | number | boolean | Record<string, unknown>)[]) {
  ui.setCurrentLanguage(String(value))
}

// 部件配置弹窗由 PartEditModal 承载，这里只保存编辑目标
// 表格插槽只暴露 ProgressRow，部件的 VCS 等完整字段从 partRows 里按 id 取回
const partEditing = ref<PartProgress | null>(null)

function openEditPart(row: ProgressRow) {
  const part = partRows.value.find((p) => p.id === row.id)
  if (!part) return
  partEditing.value = part
}

async function onPartSaved() {
  // 进度行包含部件名称与地址标识等基础信息，保存后整体重取
  try {
    partRows.value = await projectProgress(projectId.value, ui.currentLanguage)
  } catch (error) {
    console.error('刷新部件进度失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.parts_refresh_failed'))
  }
}

function onPartModalClosed() {
  partEditing.value = null
}

const followBusy = ref(false)
const deletingProject = ref(false)

const isFollowed = computed(() => {
  if (!detail.value) return false
  if (typeof detail.value.followed === 'boolean') return detail.value.followed
  return site.followed.some((p) => p.id === detail.value?.id)
})

async function toggleFollow() {
  if (!detail.value) return
  followBusy.value = true
  const nextState = !isFollowed.value
  try {
    if (nextState) {
      await followProject(detail.value.id)
    } else {
      await unfollowProject(detail.value.id)
    }
    detail.value.followed = nextState
    await site.loadFollowed()
    Message.success(nextState ? t('projects.followed_success') : t('projects.unfollowed_success'))
  } catch (error) {
    console.error('切换关注状态失败:', error)
    Message.error(error instanceof Error ? error.message : t('projects.follow_failed'))
  } finally {
    followBusy.value = false
  }
}

async function confirmDeleteProject() {
  if (!detail.value) return
  deletingProject.value = true
  try {
    await deleteProject(detail.value.id)
    await site.loadFollowed()
    Message.success(t('project_detail.project_deleted'))
    await router.replace({ name: 'projects' })
  } catch (error) {
    console.error('删除项目失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.delete_failed'))
  } finally {
    deletingProject.value = false
  }
}

function translatePart(row: ProgressRow, filter?: 'untranslated') {
  const part = partRows.value.find((p) => p.id === row.id)
  if (!part) return
  const lang = ui.currentLanguage || detail.value?.referenceLanguage || 'zh_cn'
  void router.push({
    name: 'part-translate',
    params: { slug: projectSlug.value, partSlug: part.slug, lang: toLangSegment(lang) },
    query: filter ? { filter } : undefined,
  })
}

function openLanguageRow(row: LanguageProgressRow) {
  if (partRows.value.length === 1) {
    void router.push({
      name: 'part-translate',
      params: {
        slug: projectSlug.value,
        partSlug: partRows.value[0].slug,
        lang: toLangSegment(row.code),
      },
    })
    return
  }
  ui.setCurrentLanguage(row.code)
  Message.info(t('project_detail.switched_to_language', { name: row.name }))
}

// 表格插槽只暴露 ProgressRow，部件的地址标识从 partRows 里按 id 取回
function openPart(row: ProgressRow) {
  const part = partRows.value.find((p) => p.id === row.id)
  if (!part) return
  router.push({
    name: 'part-detail',
    params: { slug: projectSlug.value, partSlug: part.slug },
  })
}
</script>

<template>
  <div class="project-detail">
    <a-spin :loading="loading" class="project-detail__spin">
      <a-result v-if="loadError" status="error" :title="loadError">
        <template #extra>
          <a-button type="primary" @click="load">{{ $t('common.retry') }}</a-button>
        </template>
      </a-result>

      <template v-else-if="detail">
        <div class="project-detail__header">
          <div>
            <a-typography-title :heading="5" style="margin: 0">
              {{ detail.name }}
              <a-tag class="project-detail__namespace">{{ detail.namespace }}</a-tag>
            </a-typography-title>
            <a-typography-text type="secondary">{{ detail.description }}</a-typography-text>
          </div>
          <a-space>
            <a-button
              size="small"
              :type="isFollowed ? 'secondary' : 'outline'"
              :loading="followBusy"
              @click="toggleFollow"
            >
              {{ isFollowed ? $t('projects.unfollow') : $t('projects.follow') }}
            </a-button>
            <a-tag color="arcoblue">{{ roleLabel(detail.role) }}</a-tag>
          </a-space>
        </div>

        <a-tabs v-model:active-key="activeTab">
          <a-tab-pane key="parts" :title="$t('project_detail.tab_parts')">
            <div class="project-detail__tab-actions">
              <a-select
                :model-value="ui.currentLanguage"
                class="project-detail__lang-select"
                @change="changeLanguage"
              >
                <a-option v-for="lang in languageList" :key="lang.code" :value="lang.code">
                  {{ lang.name }}
                </a-option>
              </a-select>
              <a-button
                v-if="canManage"
                type="primary"
                @click="router.push({ name: 'component-new', query: { project: String(projectId) } })"
              >
                <template #icon><icon-plus /></template>
                {{ $t('project_detail.add_part') }}
              </a-button>
            </div>
            <a-empty v-if="partRows.length === 0" :description="$t('project_detail.no_parts')" />
            <template v-else>
              <ProgressTable
                :rows="partRows"
                :name-label="$t('project_detail.part_label')"
                clickable-metrics
                @row-click="openPart"
                @metric-click="translatePart"
              >
                <template #name="{ row }">
                  <span class="project-detail__part-name">{{ row.name }}</span>
                  <a-button
                    type="text"
                    size="mini"
                    @click.stop="translatePart(row)"
                  >
                    {{ $t('project_detail.translate') }}
                  </a-button>
                  <a-button
                    v-if="canManage"
                    type="text"
                    size="mini"
                    @click.stop="openEditPart(row)"
                  >
                    {{ $t('project_detail.edit') }}
                  </a-button>
                </template>
              </ProgressTable>

              <a-typography-title :heading="6" class="project-detail__group-title">
                {{ $t('project_detail.language_progress_title') }}
              </a-typography-title>
              <LanguageProgress :rows="languageRows" link @row-click="openLanguageRow" />
            </template>
          </a-tab-pane>

          <a-tab-pane key="members" :title="$t('project_detail.tab_members')">
            <div v-if="canManage" class="project-detail__tab-actions">
              <a-button type="primary" @click="openAddMemberModal">
                <template #icon><icon-plus /></template>
                {{ $t('member.add') }}
              </a-button>
            </div>
            <a-table :data="memberList" :pagination="{ pageSize: 20, hideOnSinglePage: true }">
              <template #columns>
                <a-table-column :title="$t('member.col_username')" data-index="username" />
                <a-table-column :title="$t('member.col_display_name')" data-index="displayName" />
                <a-table-column :title="$t('member.col_role')" :width="160">
                  <template #cell="{ record }">
                    <a-select
                      v-if="canManage"
                      :model-value="(record as ProjectMember).role"
                      size="small"
                      @change="(role) => changeMemberRole(record as ProjectMember, role as ProjectRole)"
                    >
                      <a-option value="translator">{{ $t('member.role.translator') }}</a-option>
                      <a-option value="maintainer">{{ $t('member.role.maintainer') }}</a-option>
                      <a-option value="owner">{{ $t('member.role.owner') }}</a-option>
                    </a-select>
                    <template v-else>{{ roleLabel((record as ProjectMember).role) }}</template>
                  </template>
                </a-table-column>
                <a-table-column v-if="canManage" :title="$t('member.col_action')" :width="120">
                  <template #cell="{ record }">
                    <a-popconfirm
                      :content="$t('member.remove_confirm')"
                      @ok="confirmRemove(record as ProjectMember)"
                    >
                      <a-button type="text" status="danger" size="small">{{ $t('member.remove') }}</a-button>
                    </a-popconfirm>
                  </template>
                </a-table-column>
              </template>
            </a-table>
          </a-tab-pane>

          <a-tab-pane v-if="canManage" key="groups" :title="$t('project_detail.tab_groups')">
            <div class="project-detail__tab-actions">
              <a-button type="primary" @click="openCreateGroup">
                <template #icon><icon-plus /></template>
                {{ $t('project_detail.group.new') }}
              </a-button>
            </div>
            <a-table :data="groupList" :pagination="false">
              <template #columns>
                <a-table-column :title="$t('project_detail.group.name')" data-index="name" />
                <a-table-column :title="$t('project_detail.group.permissions')" :width="120">
                  <template #cell="{ record }">
                    <a-tag v-if="(record as ProjectGroup).permissions.includes('approve')" color="green">
                      {{ $t('project_detail.group.approve') }}
                    </a-tag>
                    <a-typography-text v-else type="secondary">{{ $t('project_detail.group.none') }}</a-typography-text>
                  </template>
                </a-table-column>
                <a-table-column :title="$t('project_detail.group.members')">
                  <template #cell="{ record }">
                    <a-space v-if="(record as ProjectGroup).members.length > 0" wrap>
                      <a-tag v-for="member in (record as ProjectGroup).members" :key="member">{{ member }}</a-tag>
                    </a-space>
                    <a-typography-text v-else type="secondary">{{ $t('project_detail.group.no_members') }}</a-typography-text>
                  </template>
                </a-table-column>
                <a-table-column :title="$t('project_detail.group.action')" :width="160">
                  <template #cell="{ record }">
                    <a-space>
                      <a-button type="text" size="small" @click="openEditGroup(record as ProjectGroup)">{{ $t('project_detail.edit') }}</a-button>
                      <a-popconfirm
                        :content="$t('project_detail.group.delete_confirm')"
                        @ok="confirmDeleteGroup(record as ProjectGroup)"
                      >
                        <a-button type="text" status="danger" size="small">{{ $t('project_detail.delete') }}</a-button>
                      </a-popconfirm>
                    </a-space>
                  </template>
                </a-table-column>
              </template>
            </a-table>
          </a-tab-pane>

          <a-tab-pane v-if="canManage" key="settings" :title="$t('project_detail.tab_settings')">
            <a-form :model="settingsForm" layout="vertical" class="project-detail__settings" @submit-success="saveSettings">
              <a-typography-title :heading="6" class="project-detail__group-title">{{ $t('project_detail.basic') }}</a-typography-title>
              <a-form-item field="name" :label="$t('project.name')" required :rules="[{ required: true, message: $t('project.name_required') }]">
                <a-input v-model="settingsForm.name" allow-clear />
              </a-form-item>
              <a-form-item field="slug" :label="$t('slug.label')" required :extra="$t('slug.hint')">
                <a-input v-model="settingsForm.slug" allow-clear />
              </a-form-item>
              <a-form-item field="namespace" :label="$t('project.namespace')" required :rules="[{ required: true, message: $t('project.namespace_required') }]">
                <a-input v-model="settingsForm.namespace" allow-clear />
              </a-form-item>
              <a-form-item field="description" :label="$t('project.description')">
                <a-textarea v-model="settingsForm.description" :auto-size="{ minRows: 2 }" allow-clear />
              </a-form-item>

              <a-typography-title :heading="6" class="project-detail__group-title">{{ $t('project_detail.files') }}</a-typography-title>
              <a-form-item field="fileMask" :label="$t('project.file_mask')">
                <a-input v-model="settingsForm.fileMask" allow-clear />
              </a-form-item>
              <a-form-item field="templatePath" :label="$t('project.template_path')">
                <a-input v-model="settingsForm.templatePath" allow-clear />
              </a-form-item>
              <a-form-item field="referenceLanguage" :label="$t('project.reference_language')">
                <a-select
                  v-model="settingsForm.referenceLanguage"
                  :options="languageList.map((l) => ({ label: l.name, value: l.code }))"
                />
              </a-form-item>

              <a-form-item>
                <a-space>
                  <a-button type="primary" html-type="submit" :loading="settingsSaving">{{ $t('project_detail.save_settings') }}</a-button>
                  <a-popconfirm
                    :content="$t('project_detail.delete_project_confirm')"
                    @ok="confirmDeleteProject"
                  >
                    <a-button status="danger" :loading="deletingProject">{{ $t('project_detail.delete_project') }}</a-button>
                  </a-popconfirm>
                </a-space>
              </a-form-item>
            </a-form>
          </a-tab-pane>
        </a-tabs>

        <a-modal v-model:visible="groupVisible" :title="groupEditing ? $t('project_detail.group.edit_title') : $t('project_detail.group.new')" :ok-loading="groupSubmitting" :on-before-ok="submitGroup">
          <a-form :model="groupForm" layout="vertical">
            <a-form-item :label="$t('project_detail.group.name')" required>
              <a-input v-model="groupForm.name" :placeholder="$t('project_detail.group.name_placeholder')" allow-clear />
            </a-form-item>
            <a-form-item :label="$t('project_detail.group.permissions')">
              <a-checkbox v-model="groupForm.approve">{{ $t('project_detail.group.approve') }}</a-checkbox>
            </a-form-item>
            <a-form-item :label="$t('project_detail.group.members')">
              <a-select
                v-model="groupForm.members"
                multiple
                allow-search
                :options="groupMemberOptions"
                :placeholder="$t('project_detail.group.select_members_placeholder')"
              />
            </a-form-item>
          </a-form>
        </a-modal>

        <PartEditModal
          :part="partEditing"
          :project-file-mask="detail.fileMask"
          :project-template-path="detail.templatePath"
          @saved="onPartSaved"
          @closed="onPartModalClosed"
        />

        <a-modal v-model:visible="addVisible" :title="$t('member.add')" :ok-loading="addSubmitting" :on-before-ok="submitAddMember">
          <a-form :model="addForm" layout="vertical">
            <a-form-item :label="$t('member.col_username')" required>
              <a-select
                v-model="addForm.username"
                allow-search
                :loading="userSearching"
                :options="availableMemberOptions"
                :placeholder="$t('member.select_user_placeholder')"
                @search="loadUserCandidates"
              />
            </a-form-item>
            <a-form-item :label="$t('member.col_role')">
              <a-select v-model="addForm.role">
                <a-option value="translator">{{ $t('member.role.translator') }}</a-option>
                <a-option value="maintainer">{{ $t('member.role.maintainer') }}</a-option>
                <a-option value="owner">{{ $t('member.role.owner') }}</a-option>
              </a-select>
            </a-form-item>
          </a-form>
        </a-modal>
      </template>
    </a-spin>
  </div>
</template>

<style scoped lang="scss">
.project-detail {
  &__spin {
    width: 100%;
  }

  &__header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 8px;
  }

  &__namespace {
    margin-left: 8px;
  }

  &__tab-actions {
    display: flex;
    justify-content: flex-end;
    gap: 12px;
    margin-bottom: 12px;
  }

  &__lang-select {
    width: 200px;
  }

  &__settings {
    max-width: 640px;
  }

  &__group-title {
    margin: 8px 0 12px;
  }
}
</style>
