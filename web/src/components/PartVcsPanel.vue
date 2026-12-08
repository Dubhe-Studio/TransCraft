<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Message } from '@arco-design/web-vue'
import { useLocaleStore } from '@/i18n'
import { partVcsStatus, pullPartVcs, pushPartVcs, updatePartVcsToken } from '../api/vcs'
import type { PartVcsStatus } from '../api/types'
import { formatDate } from '../format'

const props = defineProps<{
  partId: number
  canManage: boolean
}>()

const emit = defineEmits<{
  synced: []
}>()

const { t } = useI18n()
const locale = useLocaleStore()

const loading = ref(false)
const pulling = ref(false)
const pushing = ref(false)
const savingToken = ref(false)
const status = ref<PartVcsStatus | null>(null)
const tokenForm = reactive({
  token: '',
})

const webhookUrl = computed(() => `${window.location.origin}/api/webhooks/git/${props.partId}`)

async function loadStatus() {
  loading.value = true
  try {
    status.value = await partVcsStatus(props.partId)
  } catch (error) {
    console.error('加载部件版本控制状态失败:', error)
    Message.error(error instanceof Error ? error.message : t('vcs.load_failed'))
  } finally {
    loading.value = false
  }
}

async function handlePull() {
  if (pulling.value || pushing.value) return
  pulling.value = true
  try {
    const res = await pullPartVcs(props.partId)
    status.value = res.status
    Message.success(t('vcs.pull_success', { entries: res.entries, languages: res.languages }))
    emit('synced')
  } catch (error) {
    console.error('从仓库拉取同步失败:', error)
    Message.error(error instanceof Error ? error.message : t('vcs.pull_failed'))
    void loadStatus()
  } finally {
    pulling.value = false
  }
}

async function handlePush() {
  if (pulling.value || pushing.value) return
  pushing.value = true
  try {
    const res = await pushPartVcs(props.partId)
    status.value = res.status
    if (res.pullRequestUrl) {
      Message.success(t('vcs.push_pr_success', { count: res.pushedFiles }))
    } else {
      Message.success(t('vcs.push_success', { count: res.pushedFiles }))
    }
    emit('synced')
  } catch (error) {
    console.error('推送译文到仓库失败:', error)
    Message.error(error instanceof Error ? error.message : t('vcs.push_failed'))
    void loadStatus()
  } finally {
    pushing.value = false
  }
}

async function saveToken() {
  const trimmed = tokenForm.token.trim()
  if (!trimmed) {
    Message.warning(t('vcs.token_required'))
    return
  }
  savingToken.value = true
  try {
    status.value = await updatePartVcsToken(props.partId, trimmed, false)
    tokenForm.token = ''
    Message.success(t('vcs.token_saved'))
  } catch (error) {
    console.error('保存部件访问令牌失败:', error)
    Message.error(error instanceof Error ? error.message : t('vcs.token_save_failed'))
  } finally {
    savingToken.value = false
  }
}

async function clearToken() {
  savingToken.value = true
  try {
    status.value = await updatePartVcsToken(props.partId, '', true)
    tokenForm.token = ''
    Message.success(t('vcs.token_cleared'))
  } catch (error) {
    console.error('清除部件访问令牌失败:', error)
    Message.error(error instanceof Error ? error.message : t('vcs.token_save_failed'))
  } finally {
    savingToken.value = false
  }
}

async function copyWebhookUrl() {
  try {
    await navigator.clipboard.writeText(webhookUrl.value)
    Message.success(t('vcs.webhook_copied'))
  } catch (error) {
    console.error('复制 Webhook 地址失败:', error)
    Message.error(t('vcs.copy_failed'))
  }
}

onMounted(() => {
  void loadStatus()
})

watch(() => props.partId, () => {
  void loadStatus()
})
</script>

<template>
  <a-spin :loading="loading" class="vcs-panel-spin">
    <div v-if="status" class="vcs-panel">
      <div v-if="canManage" class="vcs-panel__actions">
        <a-button :loading="pulling" :disabled="pushing" @click="handlePull">
          {{ $t('vcs.pull_now') }}
        </a-button>
        <a-button type="primary" :loading="pushing" :disabled="pulling" @click="handlePush">
          {{ $t('vcs.push_now', { count: status.pendingTranslations }) }}
        </a-button>
        <a-button @click="loadStatus">{{ $t('vcs.refresh') }}</a-button>
      </div>

      <a-alert v-if="status.lastSyncStatus === 'error' && status.lastSyncError" type="error" :title="$t('vcs.last_error')">
        {{ status.lastSyncError }}
      </a-alert>

      <a-descriptions :column="2" bordered size="medium">
        <a-descriptions-item :label="$t('part.repo_url')">
          {{ status.repoUrl }}
        </a-descriptions-item>
        <a-descriptions-item :label="$t('part.branch')">
          {{ status.branch }}
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.sync_state')">
          <a-tag :color="status.lastSyncStatus === 'synced' ? 'green' : status.lastSyncStatus === 'error' ? 'red' : 'gray'">
            {{ status.lastSyncStatus === 'synced' ? $t('vcs.state_synced') : status.lastSyncStatus === 'error' ? $t('vcs.state_error') : $t('vcs.state_never') }}
          </a-tag>
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.pending_count')">
          <a-tag :color="status.pendingTranslations > 0 ? 'orange' : 'green'">
            {{ status.pendingTranslations }}
          </a-tag>
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.last_commit')">
          <code>{{ status.lastSyncedCommit ? status.lastSyncedCommit.slice(0, 12) : '—' }}</code>
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.last_synced_at')">
          {{ status.lastSyncedAt ? formatDate(status.lastSyncedAt, locale.current.bcp47) : '—' }}
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.token_source')">
          <a-tag :color="status.hasToken ? 'arcoblue' : 'gray'">
            {{ $t(`vcs.source_${status.tokenSource}`) }}
          </a-tag>
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.effective_push_behavior')">
          <a-space size="mini" wrap>
            <a-tag :color="status.effectivePushMode === 'direct' ? 'green' : 'arcoblue'">
              {{
                status.effectivePushMode === 'direct'
                  ? $t('vcs.mode_direct')
                  : status.effectivePrUseFork
                    ? $t('vcs.mode_pr_fork')
                    : $t('vcs.mode_pr_same_repo')
              }}
            </a-tag>
            <a-tag
              size="small"
              :color="(status.pushModeSource === 'part' || (status.effectivePushMode === 'pr' && status.prForkModeSource === 'part')) ? 'orange' : 'gray'"
            >
              {{
                (status.pushModeSource === 'part' || (status.effectivePushMode === 'pr' && status.prForkModeSource === 'part'))
                  ? $t('vcs.override_part')
                  : $t('vcs.override_site')
              }}
            </a-tag>
          </a-space>
        </a-descriptions-item>
        <a-descriptions-item v-if="status.effectivePushMode === 'pr'" :label="$t('vcs.effective_pr_target')">
          <a-space size="mini" wrap>
            <code>{{ status.effectivePrBranch }}</code>
            <span v-if="status.effectivePrUseFork" class="vcs-panel__muted">
              · {{ $t('part.fork_owner') }}: {{ status.effectiveForkOwner || $t('vcs.fork_owner_auto') }}
            </span>
          </a-space>
        </a-descriptions-item>
        <a-descriptions-item :label="$t('vcs.pull_request')">
          <a-link v-if="status.pullRequestUrl" :href="status.pullRequestUrl" target="_blank" rel="noopener noreferrer">
            #{{ status.pullRequestNumber }} · {{ status.pullRequestUrl }}
          </a-link>
          <span v-else class="vcs-panel__muted">—</span>
        </a-descriptions-item>
      </a-descriptions>

      <div v-if="canManage" class="vcs-panel__token-card">
        <div class="vcs-panel__section-title">{{ $t('vcs.token_override_title') }}</div>
        <div class="vcs-panel__hint">{{ $t('vcs.token_override_hint') }}</div>
        <a-form :model="tokenForm" layout="inline" @submit-success="saveToken">
          <a-form-item field="token" hide-label>
            <a-input-password
              v-model="tokenForm.token"
              :placeholder="$t('vcs.token_placeholder')"
              allow-clear
              style="width: 320px"
            />
          </a-form-item>
          <a-form-item hide-label>
            <a-space>
              <a-button type="primary" html-type="submit" :loading="savingToken">{{ $t('vcs.save_token') }}</a-button>
              <a-button v-if="status.tokenSource === 'part'" status="warning" :loading="savingToken" @click="clearToken">
                {{ $t('vcs.clear_token') }}
              </a-button>
            </a-space>
          </a-form-item>
        </a-form>

        <div class="vcs-panel__section-title" style="margin-top: 16px">{{ $t('vcs.webhook_title') }}</div>
        <div class="vcs-panel__webhook-row">
          <a-input :model-value="webhookUrl" readonly />
          <a-button @click="copyWebhookUrl">{{ $t('vcs.copy_webhook') }}</a-button>
        </div>
      </div>
    </div>
  </a-spin>
</template>

<style scoped lang="scss">
.vcs-panel-spin {
  display: block;
}

.vcs-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.vcs-panel__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.vcs-panel__muted {
  color: var(--color-text-3);
}

.vcs-panel__token-card {
  padding: 16px;
  background: var(--color-fill-2);
  border: 1px solid var(--color-border-2);
  border-radius: 6px;
}

.vcs-panel__section-title {
  font-weight: 600;
  color: var(--color-text-1);
  margin-bottom: 6px;
}

.vcs-panel__hint {
  color: var(--color-text-2);
  font-size: 13px;
  margin-bottom: 12px;
}

.vcs-panel__webhook-row {
  display: flex;
  gap: 8px;
  max-width: 600px;
}
</style>
