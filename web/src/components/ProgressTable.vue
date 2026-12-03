<script setup lang="ts">
// 仪表盘与项目详情共用的翻译进度表：名称列 + 八项统计 + 行内进度条
import { useLocaleStore } from '@/i18n'
import { formatNumber } from '../format'
import type { ProgressRow } from '../api/types'

defineProps<{
  rows: ProgressRow[]
  // 名称列的表头文案，如"项目"或"部件"
  nameLabel: string
  clickableMetrics?: boolean
}>()

const emit = defineEmits<{
  rowClick: [row: ProgressRow]
  metricClick: [row: ProgressRow, filter: 'untranslated']
}>()

const localeStore = useLocaleStore()
</script>

<template>
  <div class="progress-table-wrap">
    <div class="progress-table">
      <div class="progress-table__row progress-table__row--head">
        <span class="progress-table__cell progress-table__cell--name" :title="nameLabel">{{ nameLabel }}</span>
        <span class="progress-table__cell" :title="$t('table.translated')">{{ $t('table.translated') }}</span>
        <span class="progress-table__cell" :title="$t('table.incompleted')">{{ $t('table.incompleted') }}</span>
        <span class="progress-table__cell" :title="$t('table.incompleted_words')">{{ $t('table.incompleted_words') }}</span>
        <span class="progress-table__cell" :title="$t('table.incompleted_char')">{{ $t('table.incompleted_char') }}</span>
        <span class="progress-table__cell" :title="$t('table.untranslated')">{{ $t('table.untranslated') }}</span>
        <span class="progress-table__cell" :title="$t('table.check')">{{ $t('table.check') }}</span>
        <span class="progress-table__cell" :title="$t('table.suggestions')">{{ $t('table.suggestions') }}</span>
        <span class="progress-table__cell" :title="$t('table.comments')">{{ $t('table.comments') }}</span>
      </div>

      <div
        v-for="row in rows"
        :key="row.id"
        class="progress-table__item"
        @click="emit('rowClick', row)"
      >
        <div class="progress-table__row">
          <span class="progress-table__cell progress-table__cell--name">
            <slot name="name" :row="row">
              <icon-folder class="progress-table__icon" />
              {{ row.name }}
            </slot>
          </span>
          <span class="progress-table__cell progress-table__cell--percent">
            <icon-check-circle-fill v-if="row.translatedPercent >= 100" class="progress-table__done" />
            <template v-else>{{ row.translatedPercent }}%</template>
          </span>
          <span class="progress-table__cell progress-table__cell--number">{{ formatNumber(row.incompleteStrings, localeStore.current.bcp47) }}</span>
          <span class="progress-table__cell progress-table__cell--number">{{ formatNumber(row.incompleteWords, localeStore.current.bcp47) }}</span>
          <span class="progress-table__cell progress-table__cell--number">{{ formatNumber(row.incompleteChars, localeStore.current.bcp47) }}</span>
          <span
            class="progress-table__cell progress-table__cell--number"
            :class="{ 'progress-table__cell--metric-link': clickableMetrics }"
            @click="clickableMetrics && ($event.stopPropagation(), emit('metricClick', row, 'untranslated'))"
          >
            {{ formatNumber(row.untranslatedStrings, localeStore.current.bcp47) }}
          </span>
          <span class="progress-table__cell progress-table__cell--number">{{ formatNumber(row.failingChecks, localeStore.current.bcp47) }}</span>
          <span class="progress-table__cell progress-table__cell--number">{{ formatNumber(row.suggestions, localeStore.current.bcp47) }}</span>
          <span class="progress-table__cell progress-table__cell--number">{{ formatNumber(row.comments, localeStore.current.bcp47) }}</span>
        </div>
        <a-progress
          :percent="row.translatedPercent / 100"
          :show-text="false"
          color="rgb(var(--primary-6))"
          track-color="var(--color-fill-2)"
        />
      </div>
    </div>
  </div>
</template>

<style scoped lang="scss">
.progress-table-wrap {
  width: 100%;
  overflow-x: auto;
}

.progress-table {
  width: 100%;
  min-width: 920px;

  &__row {
    display: grid;
    // 名称列占宽自适应，其余统计列在 1200px 内容区内可完整展示
    grid-template-columns: minmax(180px, 1.8fr) repeat(8, minmax(76px, 1fr));
    gap: 0 10px;
    align-items: center;
    padding: 8px 0;

    &--head {
      color: var(--color-text-2);
      font-size: 13px;
      border-bottom: 1px solid var(--color-border);
    }
  }

  &__item {
    cursor: pointer;
    padding: 4px 0;

    &:hover {
      background-color: var(--color-fill-1);
    }
  }

  &__cell {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;

    &--name {
      display: flex;
      align-items: center;
      gap: 8px;
      color: var(--color-text-1);
    }

    &--number {
      color: var(--color-text-1);
    }

    &--percent {
      color: rgb(var(--success-6));
    }

    &--metric-link {
      color: rgb(var(--primary-6));

      &:hover {
        text-decoration: underline;
      }
    }
  }

  &__icon {
    color: rgb(var(--primary-6));
    flex-shrink: 0;
  }

  &__done {
    color: rgb(var(--success-6));
    font-size: 18px;
  }
}
</style>
