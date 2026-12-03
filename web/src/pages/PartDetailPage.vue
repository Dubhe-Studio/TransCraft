<script setup lang="ts">
// 部件页：以 项目 slug + 部件 slug 寻址，列出各语言完成情况并管理部件级成员角色
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { projectDetail } from '../api/project'
import {
  addPartLanguage,
  addPartMember,
  deletePart,
  partDetailBySlug,
  partLanguageProgressBySlug,
  partMembers,
  removePartMember,
  updatePartMemberRole,
} from '../api/part'
import { useUserPicker } from '../composables/useUserPicker'
import { useSiteStore } from '../stores/site'
import { toLangSegment } from '../langSegment'
import type {
  LanguageProgress as LanguageProgressRow,
  Part,
  PartDetail,
  PartMember,
  PartRole,
  ProjectDetail,
} from '../api/types'
import LanguageProgress from '../components/LanguageProgress.vue'
import PartEditModal from '../components/PartEditModal.vue'
import PartVcsPanel from '../components/PartVcsPanel.vue'

const { t } = useI18n()

const route = useRoute()
const router = useRouter()
const site = useSiteStore()

// slug 可被配置弹窗修改，始终从地址实时取
const projectSlug = computed(() => String(route.params.slug))
const partSlug = computed(() => String(route.params.partSlug))

const project = ref<ProjectDetail | null>(null)
const part = ref<PartDetail | null>(null)
const languageRows = ref<LanguageProgressRow[]>([])
const memberList = ref<PartMember[]>([])
const activeTab = ref('languages')
const loading = ref(true)
const loadError = ref('')

// 综合判定部件管理权限：站点管理员、项目所有者/维护者或部件级维护者
const canManage = computed(() => Boolean(part.value?.canManage))

function roleLabel(role: PartRole): string {
  return t(`member.role.${role}`)
}

// 地址变化触发重取（路由组件复用）时旧请求不得覆盖新数据
let loadSeq = 0

async function load() {
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  project.value = null
  part.value = null
  languageRows.value = []
  memberList.value = []
  editingPart.value = null
  addVisible.value = false
  addLangVisible.value = false
  try {
    // 成员接口按部件 id 调用，从详情解析出 id 后链入同一批请求
    const partPromise = partDetailBySlug(projectSlug.value, partSlug.value)
    const [projectData, partData, langRows, members] = await Promise.all([
      projectDetail(projectSlug.value),
      partPromise,
      partLanguageProgressBySlug(projectSlug.value, partSlug.value),
      partPromise.then((p) => partMembers(p.id)),
    ])
    if (seq !== loadSeq) return
    project.value = projectData
    part.value = partData
    languageRows.value = langRows
    memberList.value = members
  } catch (error) {
    if (seq !== loadSeq) return
    console.error('加载部件详情失败:', error)
    loadError.value = error instanceof Error ? error.message : t('part_detail.load_failed')
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

onMounted(load)

// slug 在配置弹窗中可被修改，地址变化后重置页签并按新标识重取
watch(() => [route.params.slug, route.params.partSlug], () => {
  if (route.name === 'part-detail') {
    activeTab.value = 'languages'
    void load()
  }
})

function openLanguage(row: LanguageProgressRow) {
  router.push({
    name: 'part-language',
    params: { slug: projectSlug.value, partSlug: partSlug.value, lang: toLangSegment(row.code) },
  })
}

// 部件配置弹窗由 PartEditModal 承载，这里只保存编辑目标
const editingPart = ref<Part | null>(null)

function openEdit() {
  editingPart.value = part.value
}

function onPartSaved(saved: Part) {
  // slug 可能被改，地址需跟上新标识；地址变化会触发上面的 watch 重取数据
  if (saved.slug !== partSlug.value) {
    router.replace({
      name: 'part-detail',
      params: { slug: projectSlug.value, partSlug: saved.slug },
    })
    return
  }
  load()
}

function onModalClosed() {
  editingPart.value = null
}

const deletingPart = ref(false)

async function confirmDeletePart() {
  if (!part.value) return
  deletingPart.value = true
  try {
    await deletePart(part.value.id)
    Message.success(t('part_detail.part_deleted'))
    await router.replace({ name: 'project-detail', params: { slug: projectSlug.value } })
  } catch (error) {
    console.error('删除部件失败:', error)
    Message.error(error instanceof Error ? error.message : t('project_detail.delete_failed'))
  } finally {
    deletingPart.value = false
  }
}

// 添加语言
const addLangVisible = ref(false)
const addLangCode = ref('')
const addLangSubmitting = ref(false)

const availableLanguages = computed(() => {
  const existing = new Set(languageRows.value.map((r) => r.code))
  return site.languages.filter((l) => !existing.has(l.code))
})

function openAddLanguage() {
  addLangCode.value = ''
  addLangVisible.value = true
}

async function submitAddLanguage(): Promise<boolean> {
  if (!part.value) return false
  if (!addLangCode.value) {
    Message.error(t('part_detail.language_required'))
    return false
  }
  addLangSubmitting.value = true
  try {
    languageRows.value = await addPartLanguage(part.value.id, addLangCode.value)
    Message.success(t('part_detail.language_added'))
    return true
  } catch (error) {
    console.error('添加语言失败:', error)
    Message.error(error instanceof Error ? error.message : t('part_detail.language_add_failed'))
    return false
  } finally {
    addLangSubmitting.value = false
  }
}

// 添加成员
const addVisible = ref(false)
const addForm = reactive<{ username: string; role: PartRole }>({ username: '', role: 'translator' })
const addSubmitting = ref(false)
const {
  searching: userSearching,
  options: availableMemberOptions,
  loadCandidates: loadUserCandidates,
} = useUserPicker(memberList)

function openAddMemberModal() {
  addForm.username = ''
  addForm.role = 'translator'
  addVisible.value = true
  void loadUserCandidates()
}

async function changeMemberRole(member: PartMember, role: PartRole) {
  if (!part.value) return
  const previous = member.role
  member.role = role
  try {
    await updatePartMemberRole(part.value.id, member.username, role)
    Message.success(t('member.role_updated', { name: member.displayName, role: roleLabel(role) }))
  } catch (error) {
    member.role = previous
    console.error('修改部件成员角色失败:', error)
    Message.error(error instanceof Error ? error.message : t('member.role_update_failed'))
  }
}

// 返回是否允许关闭弹窗，校验失败或提交失败时保持弹窗打开
async function submitAddMember(): Promise<boolean> {
  if (!part.value) return false
  if (!addForm.username) {
    Message.error(t('member.username_required'))
    return false
  }
  addSubmitting.value = true
  try {
    memberList.value = await addPartMember(part.value.id, { username: addForm.username, role: addForm.role })
    Message.success(t('member.added'))
    addForm.username = ''
    addForm.role = 'translator'
    return true
  } catch (error) {
    console.error('添加部件成员失败:', error)
    Message.error(error instanceof Error ? error.message : t('member.add_failed'))
    return false
  } finally {
    addSubmitting.value = false
  }
}

async function confirmRemove(member: PartMember) {
  if (!part.value) return
  try {
    await removePartMember(part.value.id, member.username)
    memberList.value = memberList.value.filter((m) => m.username !== member.username)
    Message.success(t('member.removed', { name: member.displayName }))
  } catch (error) {
    console.error('移除部件成员失败:', error)
    Message.error(error instanceof Error ? error.message : t('member.remove_failed'))
  }
}
</script>

<template>
  <div class="part-detail">
    <a-spin :loading="loading" class="part-detail__spin">
      <a-result v-if="loadError" status="error" :title="loadError">
        <template #extra>
          <a-button type="primary" @click="load">{{ $t('common.retry') }}</a-button>
        </template>
      </a-result>

      <template v-else-if="part && project">
        <div class="part-detail__header">
          <div>
            <a-typography-title :heading="5" style="margin: 0">
              <router-link
                :to="{ name: 'project-detail', params: { slug: projectSlug } }"
                class="part-detail__project-link"
                >{{ project.name }}</router-link
              >
              <span class="part-detail__divider">/</span>
              {{ part.name }}
              <a-tag class="part-detail__namespace">{{ part.namespace }}</a-tag>
            </a-typography-title>
            <a-typography-text type="secondary">
              {{ part.repoUrl }}@{{ part.branch }}
            </a-typography-text>
          </div>
          <a-space>
            <a-button v-if="canManage" @click="openEdit">{{ $t('part_detail.edit_config') }}</a-button>
            <a-popconfirm
              v-if="canManage"
              :content="$t('part_detail.delete_part_confirm')"
              @ok="confirmDeletePart"
            >
              <a-button status="danger" :loading="deletingPart">{{ $t('part_detail.delete_part') }}</a-button>
            </a-popconfirm>
          </a-space>
        </div>

        <a-tabs v-model:active-key="activeTab">
          <a-tab-pane key="languages" :title="$t('part_detail.tab_languages')">
            <div v-if="canManage" class="part-detail__tab-actions">
              <a-button type="primary" :disabled="availableLanguages.length === 0" @click="openAddLanguage">
                <template #icon><icon-plus /></template>
                {{ $t('part_detail.add_language') }}
              </a-button>
            </div>
            <a-empty v-if="languageRows.length === 0" :description="$t('part_detail.no_languages')" />
            <LanguageProgress v-else :rows="languageRows" link @row-click="openLanguage" />
          </a-tab-pane>

          <a-tab-pane key="members" :title="$t('part_detail.tab_members')">
            <div v-if="canManage" class="part-detail__tab-actions">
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
                      :model-value="(record as PartMember).role"
                      size="small"
                      @change="(role) => changeMemberRole(record as PartMember, role as PartRole)"
                    >
                      <a-option value="translator">{{ $t('member.role.translator') }}</a-option>
                      <a-option value="maintainer">{{ $t('member.role.maintainer') }}</a-option>
                    </a-select>
                    <template v-else>{{ roleLabel((record as PartMember).role) }}</template>
                  </template>
                </a-table-column>
                <a-table-column v-if="canManage" :title="$t('member.col_action')" :width="120">
                  <template #cell="{ record }">
                    <a-popconfirm
                      :content="$t('member.remove_confirm')"
                      @ok="confirmRemove(record as PartMember)"
                    >
                      <a-button type="text" status="danger" size="small">{{ $t('member.remove') }}</a-button>
                    </a-popconfirm>
                  </template>
                </a-table-column>
              </template>
            </a-table>
          </a-tab-pane>

          <a-tab-pane key="vcs" :title="$t('part_detail.tab_vcs')">
            <PartVcsPanel :part-id="part.id" :can-manage="canManage" @synced="load" />
          </a-tab-pane>
        </a-tabs>

        <PartEditModal
          :part="editingPart"
          :project-file-mask="project.fileMask"
          :project-template-path="project.templatePath"
          @saved="onPartSaved"
          @closed="onModalClosed"
        />

        <a-modal v-model:visible="addLangVisible" :title="$t('part_detail.add_language')" :ok-loading="addLangSubmitting" :on-before-ok="submitAddLanguage">
          <a-form :model="{ code: addLangCode }" layout="vertical">
            <a-form-item :label="$t('menubar.work_language')" required>
              <a-select
                v-model="addLangCode"
                allow-search
                :placeholder="$t('part_detail.select_language_placeholder')"
                :options="availableLanguages.map((l) => ({ label: `${l.name} (${l.code})`, value: l.code }))"
              />
            </a-form-item>
          </a-form>
        </a-modal>

        <a-modal v-model:visible="addVisible" :title="$t('member.add_part_title')" :ok-loading="addSubmitting" :on-before-ok="submitAddMember">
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
              </a-select>
            </a-form-item>
          </a-form>
        </a-modal>
      </template>
    </a-spin>
  </div>
</template>

<style scoped lang="scss">
.part-detail {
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

  &__project-link {
    color: rgb(var(--primary-6));
    text-decoration: none;

    &:hover {
      text-decoration: underline;
    }
  }

  &__divider {
    margin: 0 8px;
    color: var(--color-text-3);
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
}
</style>
