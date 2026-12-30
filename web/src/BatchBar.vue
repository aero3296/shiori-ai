<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Action, Folder } from './contracts'
import {
  buildMoveAction,
  buildSimpleBatchAction,
  buildTagAction,
  canRunBatch,
  flattenFolders,
  formatBatchStatus,
  formatFolderOptionLabel,
  normalizeTag,
  parseFolderTarget,
  summarizeSelection,
} from './batch'

const props = defineProps<{
  selected: number[]
  visible: number[]
  folders: Folder[]
  busy: boolean
}>()

const emit = defineEmits<{
  (e: 'page'): void
  (e: 'clear'): void
  (e: 'action', a: Action): void
  (e: 'export'): void
}>()

const moveTarget = ref('')
const tagInput = ref('')
const pendingLabel = ref('')

const summary = computed(() => summarizeSelection(props.selected, props.visible))
const folderOptions = computed(() => flattenFolders(props.folders))
const canAct = computed(() => canRunBatch(props.busy, summary.value.total))
const parsedMoveTarget = computed(() => parseFolderTarget(moveTarget.value))
const canMove = computed(() => canAct.value && parsedMoveTarget.value !== undefined)
const canTag = computed(() => canAct.value && normalizeTag(tagInput.value).length > 0)
const statusText = computed(() =>
  formatBatchStatus(summary.value, props.busy, pendingLabel.value),
)

watch(
  () => props.busy,
  (isBusy) => {
    if (!isBusy) {
      pendingLabel.value = ''
    }
  },
)

watch(
  () => props.selected,
  () => {
    if (!props.busy) {
      pendingLabel.value = ''
    }
  },
)

function triggerMove(): void {
  const target = parsedMoveTarget.value
  if (!canAct.value || target === undefined) return
  const act = buildMoveAction(summary.value.ids, target)
  if (!act) return
  pendingLabel.value = '移动'
  emit('action', act)
  moveTarget.value = ''
}

function triggerTag(kind: 'tag' | 'untag'): void {
  if (!canAct.value) return
  const act = buildTagAction(kind, summary.value.ids, tagInput.value)
  if (!act) return
  pendingLabel.value = kind === 'tag' ? '添加标签' : '移除标签'
  emit('action', act)
  tagInput.value = ''
}

function triggerSimple(kind: 'analyze' | 'delete'): void {
  if (!canAct.value) return
  const act = buildSimpleBatchAction(kind, summary.value.ids)
  if (!act) return
  pendingLabel.value = kind === 'analyze' ? '分析' : '删除'
  emit('action', act)
}

function triggerExport(): void {
  if (!canAct.value) return
  pendingLabel.value = '导出'
  emit('export')
}
</script>

<template>
  <section
    class="batch-bar"
    :class="{ 'is-busy': busy }"
    aria-label="批量操作栏"
    :aria-busy="busy"
  >
    <div class="batch-row batch-summary">
      <div class="status-group" role="status" aria-live="polite">
        <span v-if="busy" class="spinner" aria-hidden="true" />
        <span class="status-text">{{ statusText }}</span>
        <span
          v-if="!busy && summary.hiddenSelected > 0"
          class="hidden-badge"
          :title="`另有 ${summary.hiddenSelected} 项已选但不在当前列表页`"
        >
          隐藏 {{ summary.hiddenSelected }}
        </span>
      </div>

      <div class="selection-controls">
        <button
          type="button"
          class="bar-btn"
          :disabled="busy || summary.visibleTotal === 0"
          :aria-pressed="summary.allVisibleSelected"
          @click="emit('page')"
        >
          {{ summary.allVisibleSelected ? '取消本页' : '全选本页' }}
        </button>
        <button
          type="button"
          class="bar-btn"
          :disabled="busy || summary.total === 0"
          @click="emit('clear')"
        >
          清空
        </button>
      </div>
    </div>

    <div class="batch-row batch-actions">
      <div class="action-cluster">
        <select
          v-model="moveTarget"
          class="bar-select"
          aria-label="选择目标文件夹"
          :disabled="!canAct"
        >
          <option value="">移动到…</option>
          <option value="root">根目录（未归类）</option>
          <option
            v-for="opt in folderOptions"
            :key="opt.folder.id"
            :value="String(opt.folder.id)"
          >
            {{ formatFolderOptionLabel(opt.folder, opt.depth) }}
          </option>
        </select>
        <button
          type="button"
          class="bar-btn"
          :disabled="!canMove"
          @click="triggerMove"
        >
          移动
        </button>
      </div>

      <form class="action-cluster" @submit.prevent="triggerTag('tag')">
        <input
          v-model="tagInput"
          type="text"
          class="bar-input"
          placeholder="标签名…"
          aria-label="批量标签名称"
          :disabled="!canAct"
        />
        <button
          type="submit"
          class="bar-btn"
          :disabled="!canTag"
        >
          + 标签
        </button>
        <button
          type="button"
          class="bar-btn"
          :disabled="!canTag"
          @click="triggerTag('untag')"
        >
          - 标签
        </button>
      </form>

      <div class="action-cluster action-end">
        <button
          type="button"
          class="bar-btn"
          :disabled="!canAct"
          @click="triggerExport"
        >
          {{ busy && pendingLabel === '导出' ? '导出中…' : '导出 MD' }}
        </button>
        <button
          type="button"
          class="bar-btn accent-btn"
          :disabled="!canAct"
          @click="triggerSimple('analyze')"
        >
          {{ busy && pendingLabel === '分析' ? '分析中…' : '分析' }}
        </button>
        <button
          type="button"
          class="bar-btn danger-btn"
          :disabled="!canAct"
          @click="triggerSimple('delete')"
        >
          {{ busy && pendingLabel === '删除' ? '删除中…' : '删除' }}
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.batch-bar {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 12px;
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
  box-sizing: border-box;
  min-width: 0;
  max-width: 100%;
}

.batch-bar.is-busy {
  border-color: var(--accent, #2f6f4e);
}

.batch-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.batch-summary {
  justify-content: space-between;
}

.status-group {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.status-text {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink, #1f2328);
}

.hidden-badge {
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  background: var(--soft, #eef3ef);
  color: var(--accent, #2f6f4e);
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
}

.spinner {
  flex-shrink: 0;
  width: 13px;
  height: 13px;
  border: 2px solid var(--line, #e2e0d8);
  border-top-color: var(--accent, #2f6f4e);
  border-radius: 50%;
  animation: spin 0.75s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

.selection-controls {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.batch-actions {
  padding-top: 8px;
  border-top: 1px solid var(--line, #e2e0d8);
}

.action-cluster {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.action-end {
  margin-left: auto;
}

.bar-select,
.bar-input {
  height: 30px;
  padding: 0 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 7px;
  background: var(--bg, #f7f6f2);
  color: var(--ink, #1f2328);
  font-size: 12.5px;
  box-sizing: border-box;
  min-width: 0;
}

.bar-select {
  max-width: 170px;
}

.bar-input {
  width: 116px;
}

.bar-select:focus,
.bar-input:focus {
  outline: none;
  border-color: var(--accent, #2f6f4e);
  background: var(--panel, #ffffff);
}

.bar-btn {
  height: 30px;
  padding: 0 10px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 7px;
  background: var(--bg, #f7f6f2);
  color: var(--ink, #1f2328);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease, opacity 0.15s ease;
}

.bar-btn:hover:not(:disabled) {
  border-color: var(--accent, #2f6f4e);
  background: var(--soft, #eef3ef);
}

.accent-btn {
  border-color: var(--accent, #2f6f4e);
  background: var(--soft, #eef3ef);
  color: var(--accent, #2f6f4e);
  font-weight: 600;
}

.danger-btn {
  color: #c23934;
}

.danger-btn:hover:not(:disabled) {
  border-color: #c23934;
  background: color-mix(in srgb, #c23934 10%, var(--panel, #ffffff));
}

:global(html[data-theme='dark']) .danger-btn {
  color: #f07b75;
}

.bar-btn:disabled,
.bar-select:disabled,
.bar-input:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

button:focus-visible,
select:focus-visible,
input:focus-visible {
  outline: 2px solid var(--accent, #2f6f4e);
  outline-offset: 1px;
}

@media (prefers-reduced-motion: reduce) {
  .spinner {
    animation: none;
  }
}

@media (max-width: 480px) {
  .batch-bar {
    padding: 10px;
  }

  .action-cluster {
    width: 100%;
  }

  .action-end {
    margin-left: 0;
    justify-content: flex-end;
  }

  .bar-select,
  .bar-input {
    flex: 1;
    max-width: none;
    width: auto;
    height: 34px;
  }

  .bar-btn {
    height: 34px;
  }
}
</style>
