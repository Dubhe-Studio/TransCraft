<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import {
  adminRegisterConfig,
  adminUsers,
  createInvite,
  createSiteGroup,
  deleteInvite,
  deleteSiteGroup,
  invites,
  siteGroups,
  updateRegisterConfig,
  updateSiteGroup,
  updateUserArchived,
  updateUserDisabled,
  updateUserRole,
} from '../api/admin'
import { siteAnnouncements, siteLinks, updateSiteAnnouncements, updateSiteLinks } from '../api/site'
import { formatDate } from '../format'
import { useLocaleStore } from '@/i18n'
import { useAuthStore } from '../stores/auth'
import { useSiteStore } from '../stores/site'
import WeblateMigrationPanel from '../components/WeblateMigrationPanel.vue'
import GitHubAuthPanel from '../components/GitHubAuthPanel.vue'
import SmtpConfigPanel from '../components/SmtpConfigPanel.vue'
import GitConfigPanel from '../components/GitConfigPanel.vue'
import type {
  AdminUser,
  AdminUserStatusFilter,
  InviteCode,
  SiteAnnouncements,
  SiteGroup,
  SiteGroupInput,
  SiteLinks,
  UserRole,
} from '../api/types'

const { t } = useI18n()

const localeStore = useLocaleStore()
const auth = useAuthStore()
const site = useSiteStore()

const userList = ref<AdminUser[]>([])
const userKeyword = ref('')
const userStatusFilter = ref<AdminUserStatusFilter>('unarchived')
const userActionBusy = ref<Record<string, boolean>>({})
const inviteList = ref<InviteCode[]>([])
const inviteRequired = ref(false)
const inviteConfigSaving = ref(false)
const groupList = ref<SiteGroup[]>([])
const linksForm = reactive<SiteLinks>({ contact: '', docs: '', contribute: '', support: '' })
const announcementsForm = reactive<SiteAnnouncements>({ login: '' })

const loading = ref(true)
const loadError = ref('')
const inviteCreating = ref(false)
const linksSaving = ref(false)
const announcementsSaving = ref(false)

const userStatusCounts = computed(() => {
  let unarchived = 0
  let disabled = 0
  let archived = 0
  for (const u of userList.value) {
    if (u.archived) {
      archived += 1
    } else {
      unarchived += 1
      if (u.disabled) {
        disabled += 1
      }
    }
  }
  return { unarchived, disabled, archived, all: userList.value.length }
})

const filteredUsers = computed(() => {
  const byStatus = userList.value.filter((u) => {
    switch (userStatusFilter.value) {
      case 'unarchived':
        return !u.archived
      case 'disabled':
        return !u.archived && u.disabled
      case 'archived':
        return u.archived
      default:
        return true
    }
  })
  const q = userKeyword.value.trim().toLowerCase()
  if (!q) return byStatus
  return byStatus.filter(
    (u) =>
      u.username.toLowerCase().includes(q)
      || u.displayName.toLowerCase().includes(q)
      || u.email.toLowerCase().includes(q),
  )
})

const groupMemberOptions = computed(() => {
  const map = new Map<string, string>()
  for (const u of userList.value) {
    if (u.archived || u.disabled) continue
    map.set(u.username, `${u.displayName} (@${u.username})`)
  }
  for (const username of groupForm.members) {
    if (!map.has(username)) {
      map.set(username, username)
    }
  }
  return [...map.entries()].map(([value, label]) => ({ label, value }))
})

function roleLabel(role: UserRole): string {
  return t(`admin.role.${role}`)
}

function canOperateUser(user: AdminUser): boolean {
  if (user.username === auth.user?.username) {
    return false
  }
  if (user.role === 'owner' && auth.user?.role !== 'owner') {
    return false
  }
  return true
}

function replaceUser(updated: AdminUser) {
  userList.value = userList.value.map((item) => (item.username === updated.username ? updated : item))
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [users, codes, regConfig, groups, links, announcements] = await Promise.all([
      adminUsers('all'),
      invites(),
      adminRegisterConfig(),
      siteGroups(),
      siteLinks(),
      siteAnnouncements(),
    ])
    userList.value = users
    inviteList.value = codes
    inviteRequired.value = regConfig.inviteRequired
    groupList.value = groups
    linksForm.contact = links.contact
    linksForm.docs = links.docs
    linksForm.contribute = links.contribute
    linksForm.support = links.support
    announcementsForm.login = announcements.login
  } catch (error) {
    console.error('加载管理数据失败:', error)
    loadError.value = error instanceof Error ? error.message : t('admin.load_failed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

async function toggleInviteRequired(value: string | number | boolean) {
  const next = Boolean(value)
  const prev = inviteRequired.value
  inviteRequired.value = next
  inviteConfigSaving.value = true
  try {
    const saved = await updateRegisterConfig({ inviteRequired: next })
    inviteRequired.value = saved.inviteRequired
    Message.success(saved.inviteRequired ? t('admin.invite_required_on') : t('admin.invite_required_off'))
  } catch (error) {
    inviteRequired.value = prev
    console.error('更新注册配置失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.save_failed'))
  } finally {
    inviteConfigSaving.value = false
  }
}

async function copyInvite(code: string) {
  try {
    await navigator.clipboard.writeText(code)
    Message.success(t('admin.invite_copied', { code }))
  } catch (error) {
    console.error('复制邀请码失败:', error)
    Message.error(t('admin.copy_failed'))
  }
}

async function changeRole(user: AdminUser, role: UserRole) {
  const previous = user.role
  user.role = role
  try {
    await updateUserRole(user.username, role)
    Message.success(t('admin.role_changed', { name: user.displayName, role: roleLabel(role) }))
  } catch (error) {
    user.role = previous
    console.error('调整用户角色失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.role_change_failed'))
  }
}

async function toggleUserDisabled(user: AdminUser) {
  if (!canOperateUser(user) || userActionBusy.value[user.username]) {
    return
  }
  const nextDisabled = !user.disabled
  userActionBusy.value = { ...userActionBusy.value, [user.username]: true }
  try {
    const updated = await updateUserDisabled(user.username, nextDisabled)
    replaceUser(updated)
    Message.success(
      nextDisabled
        ? t('admin.user_disabled_success', { name: updated.displayName })
        : t('admin.user_enabled_success', { name: updated.displayName }),
    )
  } catch (error) {
    console.error('切换用户禁用状态失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.user_status_failed'))
  } finally {
    const { [user.username]: _, ...rest } = userActionBusy.value
    userActionBusy.value = rest
  }
}

async function toggleUserArchived(user: AdminUser) {
  if (!canOperateUser(user) || userActionBusy.value[user.username]) {
    return
  }
  const nextArchived = !user.archived
  userActionBusy.value = { ...userActionBusy.value, [user.username]: true }
  try {
    const updated = await updateUserArchived(user.username, nextArchived)
    replaceUser(updated)
    Message.success(
      nextArchived
        ? t('admin.user_archived_success', { name: updated.displayName })
        : t('admin.user_unarchived_success', { name: updated.displayName }),
    )
  } catch (error) {
    console.error('切换用户归档状态失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.user_status_failed'))
  } finally {
    const { [user.username]: _, ...rest } = userActionBusy.value
    userActionBusy.value = rest
  }
}

async function generateInvite() {
  inviteCreating.value = true
  try {
    const created = await createInvite()
    inviteList.value = [created, ...inviteList.value]
    Message.success(t('admin.invite_created'))
  } catch (error) {
    console.error('生成邀请码失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.invite_create_failed'))
  } finally {
    inviteCreating.value = false
  }
}

async function revokeInvite(invite: InviteCode) {
  try {
    await deleteInvite(invite.code)
    inviteList.value = inviteList.value.filter((item) => item.code !== invite.code)
    Message.success(t('admin.invite_revoked', { code: invite.code }))
  } catch (error) {
    console.error('撤销邀请码失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.invite_revoke_failed'))
  }
}

async function saveLinks() {
  linksSaving.value = true
  try {
    const saved = await updateSiteLinks({ ...linksForm })
    site.setLinks(saved)
    Message.success(t('admin.links_saved'))
  } catch (error) {
    console.error('保存站点链接失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.save_failed'))
  } finally {
    linksSaving.value = false
  }
}

async function saveAnnouncements() {
  if (announcementsSaving.value) {
    return
  }
  announcementsSaving.value = true
  try {
    const saved = await updateSiteAnnouncements({ login: announcementsForm.login.trim() })
    announcementsForm.login = saved.login
    Message.success(t('admin.announcements_saved'))
  } catch (error) {
    console.error('保存站点公告失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.save_failed'))
  } finally {
    announcementsSaving.value = false
  }
}

// 用户组编辑弹窗：editing 为 null 表示新建
const groupVisible = ref(false)
const groupEditing = ref<SiteGroup | null>(null)
const groupForm = reactive<SiteGroupInput>({ name: '', members: [] })
const groupSubmitting = ref(false)

function openCreateGroup() {
  groupEditing.value = null
  groupForm.name = ''
  groupForm.members = []
  groupVisible.value = true
}

function openEditGroup(group: SiteGroup) {
  groupEditing.value = group
  groupForm.name = group.name
  groupForm.members = [...group.members]
  groupVisible.value = true
}

// 返回是否允许关闭弹窗，校验失败或提交失败时保持弹窗打开
async function submitGroup(): Promise<boolean> {
  const name = groupForm.name.trim()
  if (!name) {
    Message.error(t('admin.group_name_required'))
    return false
  }
  groupSubmitting.value = true
  try {
    const editing = groupEditing.value
    groupList.value = editing
      ? await updateSiteGroup(editing.id, { name, members: groupForm.members })
      : await createSiteGroup({ name, members: groupForm.members })
    Message.success(editing ? t('admin.group_updated') : t('admin.group_created'))
    return true
  } catch (error) {
    console.error('保存用户组失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.save_failed'))
    return false
  } finally {
    groupSubmitting.value = false
  }
}

async function confirmDeleteGroup(group: SiteGroup) {
  try {
    await deleteSiteGroup(group.id)
    groupList.value = groupList.value.filter((item) => item.id !== group.id)
    Message.success(t('admin.group_deleted', { name: group.name }))
  } catch (error) {
    console.error('删除用户组失败:', error)
    Message.error(error instanceof Error ? error.message : t('admin.delete_failed'))
  }
}

async function refreshUsersAfterMigration() {
  try {
    userList.value = await adminUsers('all')
  } catch (error) {
    console.error('迁移完成后刷新用户列表失败:', error)
  }
}
</script>

<template>
  <div class="admin">
    <a-typography-title :heading="5">{{ $t('admin.title') }}</a-typography-title>

    <a-spin :loading="loading" class="admin__spin">
      <a-result v-if="loadError" status="error" :title="loadError">
        <template #extra>
          <a-button type="primary" @click="load">{{ $t('common.retry') }}</a-button>
        </template>
      </a-result>

      <a-tabs v-else default-active-key="users">
        <a-tab-pane key="users" :title="$t('admin.tab_users')">
          <div class="admin__users-bar">
            <a-radio-group v-model="userStatusFilter" type="button" size="small">
              <a-radio value="unarchived">
                {{ $t('admin.user_filter_unarchived', { count: userStatusCounts.unarchived }) }}
              </a-radio>
              <a-radio value="disabled">
                {{ $t('admin.user_filter_disabled', { count: userStatusCounts.disabled }) }}
              </a-radio>
              <a-radio value="archived">
                {{ $t('admin.user_filter_archived', { count: userStatusCounts.archived }) }}
              </a-radio>
              <a-radio value="all">
                {{ $t('admin.user_filter_all', { count: userStatusCounts.all }) }}
              </a-radio>
            </a-radio-group>
            <a-input-search
              v-model="userKeyword"
              :placeholder="$t('admin.user_search_placeholder')"
              allow-clear
              class="admin__search"
            />
          </div>
          <a-table :data="filteredUsers" :pagination="{ pageSize: 20, hideOnSinglePage: true }">
            <template #columns>
              <a-table-column :title="$t('admin.col_username')" data-index="username" />
              <a-table-column :title="$t('admin.col_display_name')" data-index="displayName" />
              <a-table-column :title="$t('admin.col_email')" data-index="email" />
              <a-table-column :title="$t('admin.col_user_status')" :width="110">
                <template #cell="{ record }">
                  <a-tag v-if="(record as AdminUser).archived" color="gray">
                    {{ $t('admin.user_status_archived') }}
                  </a-tag>
                  <a-tag v-else-if="(record as AdminUser).disabled" color="orange">
                    {{ $t('admin.user_status_disabled') }}
                  </a-tag>
                  <a-tag v-else color="green">
                    {{ $t('admin.user_status_active') }}
                  </a-tag>
                </template>
              </a-table-column>
              <a-table-column :title="$t('admin.col_role')" :width="150">
                <template #cell="{ record }">
                  <a-select
                    :model-value="(record as AdminUser).role"
                    :disabled="(record as AdminUser).archived || ((record as AdminUser).role === 'owner' && auth.user?.role !== 'owner')"
                    size="small"
                    @change="(role) => changeRole(record as AdminUser, role as UserRole)"
                  >
                    <a-option value="user">{{ $t('admin.role.user') }}</a-option>
                    <a-option value="admin">{{ $t('admin.role.admin') }}</a-option>
                    <a-option value="owner">{{ $t('admin.role.owner') }}</a-option>
                  </a-select>
                </template>
              </a-table-column>
              <a-table-column :title="$t('admin.col_registered_at')" :width="120">
                <template #cell="{ record }">
                  {{ formatDate((record as AdminUser).createdAt, localeStore.current.bcp47) }}
                </template>
              </a-table-column>
              <a-table-column :title="$t('admin.col_action')" :width="180">
                <template #cell="{ record }">
                  <a-space size="small">
                    <template v-if="!(record as AdminUser).archived">
                      <a-popconfirm
                        v-if="canOperateUser(record as AdminUser)"
                        :content="(record as AdminUser).disabled ? $t('admin.enable_user_confirm') : $t('admin.disable_user_confirm')"
                        @ok="toggleUserDisabled(record as AdminUser)"
                      >
                        <a-button
                          type="text"
                          size="small"
                          :status="(record as AdminUser).disabled ? 'normal' : 'warning'"
                          :loading="Boolean(userActionBusy[(record as AdminUser).username])"
                        >
                          {{ (record as AdminUser).disabled ? $t('admin.enable_user') : $t('admin.disable_user') }}
                        </a-button>
                      </a-popconfirm>
                      <a-button v-else type="text" size="small" disabled>
                        {{ (record as AdminUser).disabled ? $t('admin.enable_user') : $t('admin.disable_user') }}
                      </a-button>

                      <a-popconfirm
                        v-if="canOperateUser(record as AdminUser)"
                        :content="$t('admin.archive_user_confirm')"
                        @ok="toggleUserArchived(record as AdminUser)"
                      >
                        <a-button
                          type="text"
                          status="danger"
                          size="small"
                          :loading="Boolean(userActionBusy[(record as AdminUser).username])"
                        >
                          {{ $t('admin.delete_archive') }}
                        </a-button>
                      </a-popconfirm>
                      <a-button v-else type="text" status="danger" size="small" disabled>
                        {{ $t('admin.delete_archive') }}
                      </a-button>
                    </template>

                    <template v-else>
                      <a-popconfirm
                        v-if="canOperateUser(record as AdminUser)"
                        :content="$t('admin.unarchive_user_confirm')"
                        @ok="toggleUserArchived(record as AdminUser)"
                      >
                        <a-button
                          type="text"
                          size="small"
                          :loading="Boolean(userActionBusy[(record as AdminUser).username])"
                        >
                          {{ $t('admin.unarchive') }}
                        </a-button>
                      </a-popconfirm>
                      <a-button v-else type="text" size="small" disabled>
                        {{ $t('admin.unarchive') }}
                      </a-button>
                    </template>
                  </a-space>
                </template>
              </a-table-column>
            </template>
          </a-table>
        </a-tab-pane>

        <a-tab-pane key="invites" :title="$t('admin.tab_invites')">
          <div class="admin__invite-bar">
            <a-space>
              <a-switch
                :model-value="inviteRequired"
                :loading="inviteConfigSaving"
                @change="toggleInviteRequired"
              />
              <span>{{ $t('admin.require_invite_label') }}</span>
            </a-space>
            <a-button type="primary" :loading="inviteCreating" @click="generateInvite">
              <template #icon><icon-plus /></template>
              {{ $t('admin.generate_invite') }}
            </a-button>
          </div>
          <a-table :data="inviteList" :pagination="{ pageSize: 20, hideOnSinglePage: true }">
            <template #columns>
              <a-table-column :title="$t('admin.invite_code')" data-index="code" />
              <a-table-column :title="$t('admin.col_created_at')" :width="120">
                <template #cell="{ record }">
                  {{ formatDate((record as InviteCode).createdAt, localeStore.current.bcp47) }}
                </template>
              </a-table-column>
              <a-table-column :title="$t('admin.col_status')">
                <template #cell="{ record }">
                  <a-tag v-if="(record as InviteCode).usedBy" color="gray">
                    {{ $t('admin.invite_used_by', { name: (record as InviteCode).usedBy }) }}
                  </a-tag>
                  <a-tag v-else color="green">{{ $t('admin.invite_unused') }}</a-tag>
                </template>
              </a-table-column>
              <a-table-column :title="$t('admin.col_action')" :width="160">
                <template #cell="{ record }">
                  <a-space v-if="!(record as InviteCode).usedBy">
                    <a-button type="text" size="small" @click="copyInvite((record as InviteCode).code)">
                      {{ $t('admin.copy') }}
                    </a-button>
                    <a-popconfirm
                      :content="$t('admin.invite_revoke_confirm')"
                      @ok="revokeInvite(record as InviteCode)"
                    >
                      <a-button type="text" status="danger" size="small">{{ $t('admin.revoke') }}</a-button>
                    </a-popconfirm>
                  </a-space>
                  <a-typography-text v-else type="secondary">—</a-typography-text>
                </template>
              </a-table-column>
            </template>
          </a-table>
        </a-tab-pane>

        <a-tab-pane key="groups" :title="$t('admin.tab_groups')">
          <div class="admin__tab-actions">
            <a-button type="primary" @click="openCreateGroup">
              <template #icon><icon-plus /></template>
              {{ $t('admin.create_group') }}
            </a-button>
          </div>
          <a-table :data="groupList" :pagination="false">
            <template #columns>
              <a-table-column :title="$t('admin.name')" data-index="name" />
              <a-table-column :title="$t('admin.members')">
                <template #cell="{ record }">
                  <a-space v-if="(record as SiteGroup).members.length > 0" wrap>
                    <a-tag v-for="member in (record as SiteGroup).members" :key="member">{{ member }}</a-tag>
                  </a-space>
                  <a-typography-text v-else type="secondary">{{ $t('admin.no_members') }}</a-typography-text>
                </template>
              </a-table-column>
              <a-table-column :title="$t('admin.col_action')" :width="160">
                <template #cell="{ record }">
                  <a-space>
                    <a-button type="text" size="small" @click="openEditGroup(record as SiteGroup)">
                      {{ $t('admin.edit') }}
                    </a-button>
                    <a-popconfirm
                      :content="$t('admin.group_delete_confirm')"
                      @ok="confirmDeleteGroup(record as SiteGroup)"
                    >
                      <a-button type="text" status="danger" size="small">{{ $t('admin.delete') }}</a-button>
                    </a-popconfirm>
                  </a-space>
                </template>
              </a-table-column>
            </template>
          </a-table>
        </a-tab-pane>

        <a-tab-pane key="site-links" :title="$t('admin.tab_site_links')">
          <a-form :model="linksForm" layout="vertical" class="admin__links" @submit-success="saveLinks">
            <a-form-item :label="$t('admin.contact')" :extra="$t('admin.contact_hint')">
              <a-input v-model="linksForm.contact" placeholder="mailto:admin@example.com" allow-clear />
            </a-form-item>
            <a-form-item :label="$t('admin.docs')">
              <a-input v-model="linksForm.docs" placeholder="https://…" allow-clear />
            </a-form-item>
            <a-form-item :label="$t('admin.contribute')">
              <a-input v-model="linksForm.contribute" placeholder="https://…" allow-clear />
            </a-form-item>
            <a-form-item :label="$t('admin.support')">
              <a-input v-model="linksForm.support" placeholder="https://…" allow-clear />
            </a-form-item>
            <a-form-item>
              <a-button type="primary" html-type="submit" :loading="linksSaving">{{ $t('admin.save_site_links') }}</a-button>
            </a-form-item>
          </a-form>
        </a-tab-pane>

        <a-tab-pane key="announcements" :title="$t('admin.tab_announcements')">
          <a-form :model="announcementsForm" layout="vertical" class="admin__announcements" @submit-success="saveAnnouncements">
            <a-alert type="info" :show-icon="false" class="admin__hint-alert">
              {{ $t('admin.announcements_intro') }}
            </a-alert>
            <a-form-item :label="$t('admin.login_announcement_label')" :extra="$t('admin.login_announcement_hint')">
              <a-textarea
                v-model="announcementsForm.login"
                :auto-size="{ minRows: 4, maxRows: 10 }"
                :max-length="2000"
                show-word-limit
                :placeholder="$t('admin.login_announcement_placeholder')"
                allow-clear
              />
            </a-form-item>
            <a-form-item>
              <a-button type="primary" html-type="submit" :loading="announcementsSaving">
                {{ $t('admin.save_announcements') }}
              </a-button>
            </a-form-item>
          </a-form>
        </a-tab-pane>

        <a-tab-pane key="github-auth" :title="$t('admin.tab_github_auth')">
          <GitHubAuthPanel />
        </a-tab-pane>

        <a-tab-pane key="smtp" :title="$t('admin.tab_smtp')">
          <SmtpConfigPanel />
        </a-tab-pane>

        <a-tab-pane key="git" :title="$t('admin.tab_git')">
          <GitConfigPanel />
        </a-tab-pane>

        <a-tab-pane key="migration" :title="$t('admin.tab_migration')">
          <WeblateMigrationPanel @completed="refreshUsersAfterMigration" />
        </a-tab-pane>
      </a-tabs>
    </a-spin>

    <a-modal
      v-model:visible="groupVisible"
      :title="groupEditing ? $t('admin.edit_group') : $t('admin.new_group')"
      :ok-loading="groupSubmitting"
      :on-before-ok="submitGroup"
    >
      <a-form :model="groupForm" layout="vertical">
        <a-form-item :label="$t('admin.name')" required>
          <a-input v-model="groupForm.name" :placeholder="$t('admin.group_name_placeholder')" allow-clear />
        </a-form-item>
        <a-form-item :label="$t('admin.members')">
          <a-select
            v-model="groupForm.members"
            multiple
            allow-search
            :options="groupMemberOptions"
            :placeholder="$t('admin.select_members_placeholder')"
          />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped lang="scss">
.admin {
  &__spin {
    width: 100%;
  }

  &__users-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 12px;
  }

  &__tab-actions {
    display: flex;
    justify-content: flex-end;
    margin-bottom: 12px;
  }

  &__invite-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 12px;
  }

  &__search {
    width: 260px;
  }

  &__links {
    max-width: 640px;
  }

  &__announcements {
    max-width: 680px;
  }

  &__hint-alert {
    margin-bottom: 16px;
  }
}
</style>
