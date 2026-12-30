<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { Action, Folder } from './contracts'
import { canDropFolder } from './libraryActions'
import { flattenFolders, type FolderOption } from './batch'

type DropKind = 'book' | 'folder'
type FolderPanelMode = 'menu' | 'rename' | 'createChild' | 'move'
type TagPanelMode = 'menu' | 'rename'

const BOOK_MIME = 'application/book'
const FOLDER_MIME = 'application/folder'

const props = defineProps<{
  folders: Folder[]
  tags: string[]
  folder: number | null
  tag: string
  busy: boolean
}>()

const emit = defineEmits<{
  (e: 'folder', id: number | null): void
  (e: 'tag', name: string): void
  (e: 'action', a: Action): void
}>()

const collapsed = ref<Set<number>>(new Set())
const creatingRoot = ref(false)
const rootNameInput = ref('')
const rootInputRef = ref<HTMLInputElement | null>(null)

const activeFolderId = ref<number | null>(null)
const activeFolderMode = ref<FolderPanelMode>('menu')
const folderTextInput = ref('')
const folderInputRef = ref<HTMLInputElement | null>(null)

const activeTag = ref<string | null>(null)
const activeTagMode = ref<TagPanelMode>('menu')
const tagTextInput = ref('')
const tagInputRef = ref<HTMLInputElement | null>(null)

const draggingFolderId = ref<number | null>(null)
const dropTarget = ref<{ target: number | null; kind: DropKind } | null>(null)

const parentMap = computed<ReadonlyMap<number, number | null>>(() => {
  const map = new Map<number, number | null>()
  for (const f of props.folders) {
    map.set(f.id, f.parent)
  }
  return map
})

const allFolderNodes = computed<FolderOption[]>(() => flattenFolders(props.folders))

const visibleFolderNodes = computed<FolderOption[]>(() => {
  const out: FolderOption[] = []
  let skipAboveDepth: number | null = null

  for (const node of allFolderNodes.value) {
    if (skipAboveDepth !== null) {
      if (node.depth > skipAboveDepth) continue
      skipAboveDepth = null
    }
    out.push(node)
    if (node.hasChildren && collapsed.value.has(node.folder.id)) {
      skipAboveDepth = node.depth
    }
  }
  return out
})

const moveTargetsForActive = computed<Array<{ id: number | null; label: string }>>(() => {
  const sourceId = activeFolderId.value
  if (sourceId === null) return []
  const options: Array<{ id: number | null; label: string }> = []
  if (canDropFolder(sourceId, null, parentMap.value)) {
    options.push({ id: null, label: '根目录（顶层）' })
  }
  for (const opt of allFolderNodes.value) {
    if (canDropFolder(sourceId, opt.folder.id, parentMap.value)) {
      options.push({ id: opt.folder.id, label: opt.path })
    }
  }
  return options
})

watch(
  () => props.folders,
  (nextFolders) => {
    const ids = new Set(nextFolders.map((f) => f.id))
    if (activeFolderId.value !== null && !ids.has(activeFolderId.value)) {
      closeFolderPanel()
    }
    const nextCollapsed = new Set<number>()
    for (const id of collapsed.value) {
      if (ids.has(id)) nextCollapsed.add(id)
    }
    if (nextCollapsed.size !== collapsed.value.size) {
      collapsed.value = nextCollapsed
    }
  },
)

watch(
  () => props.tags,
  (nextTags) => {
    if (activeTag.value !== null && !nextTags.includes(activeTag.value)) {
      closeTagPanel()
    }
  },
)

function clampedDepth(depth: number): number {
  return Math.max(0, Math.min(depth, 6))
}

function toggleCollapse(id: number): void {
  const next = new Set(collapsed.value)
  if (next.has(id)) {
    next.delete(id)
  } else {
    next.add(id)
  }
  collapsed.value = next
}

function selectFolder(id: number | null): void {
  emit('folder', id)
}

function toggleTag(name: string): void {
  emit('tag', props.tag === name ? '' : name)
}

function clearTagFilter(): void {
  if (props.tag) emit('tag', '')
}

async function openCreateRoot(): Promise<void> {
  if (props.busy) return
  closeFolderPanel()
  creatingRoot.value = true
  rootNameInput.value = ''
  await nextTick()
  rootInputRef.value?.focus()
}

function cancelCreateRoot(): void {
  creatingRoot.value = false
  rootNameInput.value = ''
}

function submitCreateRoot(): void {
  if (props.busy) return
  const name = rootNameInput.value.trim()
  if (!name) return
  emit('action', { action: 'createFolder', name, parent: null })
  cancelCreateRoot()
}

function closeFolderPanel(): void {
  activeFolderId.value = null
  activeFolderMode.value = 'menu'
  folderTextInput.value = ''
}

function toggleFolderMenu(id: number): void {
  if (props.busy) return
  creatingRoot.value = false
  if (activeFolderId.value === id && activeFolderMode.value === 'menu') {
    closeFolderPanel()
    return
  }
  activeFolderId.value = id
  activeFolderMode.value = 'menu'
  folderTextInput.value = ''
}

function setFolderInputRef(el: unknown): void {
  folderInputRef.value = el instanceof HTMLInputElement ? el : null
}

function setTagInputRef(el: unknown): void {
  tagInputRef.value = el instanceof HTMLInputElement ? el : null
}

async function openFolderSubMode(
  folder: Folder,
  mode: Exclude<FolderPanelMode, 'menu'>,
): Promise<void> {
  if (props.busy) return
  activeFolderId.value = folder.id
  activeFolderMode.value = mode
  folderTextInput.value = mode === 'rename' ? folder.name : ''
  if (mode === 'rename' || mode === 'createChild') {
    await nextTick()
    folderInputRef.value?.focus()
    if (mode === 'rename') folderInputRef.value?.select()
  }
}

function submitFolderRename(folder: Folder): void {
  if (props.busy) return
  const name = folderTextInput.value.trim()
  if (!name || name === folder.name) {
    closeFolderPanel()
    return
  }
  emit('action', { action: 'renameFolder', id: folder.id, name })
  closeFolderPanel()
}

function submitFolderCreateChild(parent: Folder): void {
  if (props.busy) return
  const name = folderTextInput.value.trim()
  if (!name) return
  if (collapsed.value.has(parent.id)) {
    toggleCollapse(parent.id)
  }
  emit('action', { action: 'createFolder', name, parent: parent.id })
  closeFolderPanel()
}

function submitFolderMove(sourceId: number, targetId: number | null): void {
  if (props.busy) return
  if (!canDropFolder(sourceId, targetId, parentMap.value)) return
  emit('action', { action: 'moveFolder', id: sourceId, parent: targetId })
  closeFolderPanel()
}

function submitFolderDelete(folder: Folder): void {
  if (props.busy) return
  emit('action', { action: 'deleteFolder', id: folder.id })
  closeFolderPanel()
}

function closeTagPanel(): void {
  activeTag.value = null
  activeTagMode.value = 'menu'
  tagTextInput.value = ''
}

function toggleTagMenu(tagName: string): void {
  if (props.busy) return
  if (activeTag.value === tagName && activeTagMode.value === 'menu') {
    closeTagPanel()
    return
  }
  activeTag.value = tagName
  activeTagMode.value = 'menu'
  tagTextInput.value = tagName
}

async function openTagRename(tagName: string): Promise<void> {
  if (props.busy) return
  activeTag.value = tagName
  activeTagMode.value = 'rename'
  tagTextInput.value = tagName
  await nextTick()
  tagInputRef.value?.focus()
  tagInputRef.value?.select()
}

function submitTagRename(oldTag: string): void {
  if (props.busy) return
  const nextName = tagTextInput.value.trim()
  if (!nextName || nextName === oldTag) {
    closeTagPanel()
    return
  }
  emit('action', { action: 'renameTag', tag: oldTag, name: nextName })
  closeTagPanel()
}

function submitTagDelete(tagName: string): void {
  if (props.busy) return
  emit('action', { action: 'deleteTag', tag: tagName })
  closeTagPanel()
}

function hasDataType(dt: DataTransfer | null, mime: string): boolean {
  if (!dt) return false
  return Array.from(dt.types).includes(mime)
}

function parseSingleId(raw: string): number | null {
  const trimmed = raw.trim()
  if (!/^\d+$/.test(trimmed)) return null
  const id = Number(trimmed)
  return Number.isSafeInteger(id) ? id : null
}

function onFolderDragStart(e: DragEvent, folderId: number): void {
  if (props.busy || !e.dataTransfer) {
    e.preventDefault()
    return
  }
  closeFolderPanel()
  draggingFolderId.value = folderId
  e.dataTransfer.effectAllowed = 'move'
  e.dataTransfer.setData(FOLDER_MIME, String(folderId))
}

function onFolderDragEnd(): void {
  draggingFolderId.value = null
  dropTarget.value = null
}

function onTargetDragOver(e: DragEvent, targetId: number | null): void {
  if (props.busy || !e.dataTransfer) return

  if (draggingFolderId.value !== null) {
    if (canDropFolder(draggingFolderId.value, targetId, parentMap.value)) {
      e.preventDefault()
      e.dataTransfer.dropEffect = 'move'
      dropTarget.value = { target: targetId, kind: 'folder' }
    } else if (dropTarget.value?.target === targetId) {
      dropTarget.value = null
    }
    return
  }

  if (hasDataType(e.dataTransfer, BOOK_MIME)) {
    e.preventDefault()
    e.dataTransfer.dropEffect = 'move'
    dropTarget.value = { target: targetId, kind: 'book' }
  }
}

function onTargetDragLeave(e: DragEvent, targetId: number | null): void {
  const current = e.currentTarget as HTMLElement | null
  const related = e.relatedTarget as Node | null
  if (current && related && current.contains(related)) return
  if (dropTarget.value?.target === targetId) {
    dropTarget.value = null
  }
}

function onTargetDrop(e: DragEvent, targetId: number | null): void {
  e.preventDefault()
  const dt = e.dataTransfer
  const activeDragFolder = draggingFolderId.value
  draggingFolderId.value = null
  dropTarget.value = null

  if (props.busy || !dt) return

  const bookId = parseSingleId(dt.getData(BOOK_MIME))
  if (bookId !== null) {
    emit('action', { action: 'move', ids: [bookId], parent: targetId })
    return
  }

  const droppedFolderId = parseSingleId(dt.getData(FOLDER_MIME)) ?? activeDragFolder
  if (
    droppedFolderId !== null &&
    canDropFolder(droppedFolderId, targetId, parentMap.value)
  ) {
    emit('action', { action: 'moveFolder', id: droppedFolderId, parent: targetId })
  }
}

function isDropHighlighted(targetId: number | null): boolean {
  return dropTarget.value !== null && dropTarget.value.target === targetId
}
</script>

<template>
  <aside class="organizer" :aria-busy="busy">
    <section class="org-section" aria-label="文件夹目录">
      <header class="section-head">
        <div class="head-left">
          <h2 class="section-title">文件夹</h2>
          <span class="section-count">{{ folders.length }}</span>
          <span v-if="busy" class="busy-badge">处理中</span>
        </div>
        <button
          type="button"
          class="mini-btn"
          :disabled="busy"
          @click="openCreateRoot"
        >
          + 新建
        </button>
      </header>

      <form
        v-if="creatingRoot"
        class="inline-form"
        @submit.prevent="submitCreateRoot"
        @keydown.escape.stop="cancelCreateRoot"
      >
        <input
          ref="rootInputRef"
          v-model="rootNameInput"
          type="text"
          class="inline-input"
          placeholder="输入目录名称"
          aria-label="新目录名称"
          :disabled="busy"
        />
        <div class="inline-actions">
          <button
            type="submit"
            class="primary-mini"
            :disabled="busy || !rootNameInput.trim()"
          >
            创建
          </button>
          <button type="button" class="mini-btn" @click="cancelCreateRoot">
            取消
          </button>
        </div>
      </form>

      <div
        class="tree-row root-row"
        :class="{
          selected: folder === null,
          'drop-active': isDropHighlighted(null),
        }"
        @dragover="onTargetDragOver($event, null)"
        @dragleave="onTargetDragLeave($event, null)"
        @drop="onTargetDrop($event, null)"
      >
        <button
          type="button"
          class="row-main"
          :aria-current="folder === null ? 'page' : undefined"
          @click="selectFolder(null)"
        >
          <span class="row-icon" aria-hidden="true">◎</span>
          <span class="row-label">全部 / 根目录</span>
        </button>
        <span v-if="isDropHighlighted(null)" class="drop-hint">
          {{ dropTarget?.kind === 'book' ? '移至根' : '移至顶层' }}
        </span>
      </div>

      <ul v-if="visibleFolderNodes.length > 0" class="folder-list" role="tree">
        <li
          v-for="node in visibleFolderNodes"
          :key="node.folder.id"
          class="folder-item"
          role="treeitem"
          :aria-expanded="node.hasChildren ? !collapsed.has(node.folder.id) : undefined"
          :aria-selected="folder === node.folder.id"
        >
          <div
            class="tree-row"
            :data-depth="clampedDepth(node.depth)"
            :class="{
              selected: folder === node.folder.id,
              dragging: draggingFolderId === node.folder.id,
              'drop-active': isDropHighlighted(node.folder.id),
            }"
            :draggable="!busy"
            @dragstart="onFolderDragStart($event, node.folder.id)"
            @dragend="onFolderDragEnd"
            @dragover="onTargetDragOver($event, node.folder.id)"
            @dragleave="onTargetDragLeave($event, node.folder.id)"
            @drop="onTargetDrop($event, node.folder.id)"
          >
            <button
              v-if="node.hasChildren"
              type="button"
              class="twisty-btn"
              :aria-label="collapsed.has(node.folder.id) ? '展开子目录' : '折叠子目录'"
              :aria-expanded="!collapsed.has(node.folder.id)"
              @click.stop="toggleCollapse(node.folder.id)"
            >
              {{ collapsed.has(node.folder.id) ? '▸' : '▾' }}
            </button>
            <span v-else class="twisty-spacer" aria-hidden="true" />

            <button
              type="button"
              class="row-main"
              :title="node.path"
              :aria-current="folder === node.folder.id ? 'page' : undefined"
              @click="selectFolder(node.folder.id)"
            >
              <span class="row-label">{{ node.folder.name }}</span>
            </button>

            <span v-if="isDropHighlighted(node.folder.id)" class="drop-hint">
              放入
            </span>

            <button
              type="button"
              class="more-btn"
              :class="{ open: activeFolderId === node.folder.id }"
              :disabled="busy"
              :aria-expanded="activeFolderId === node.folder.id"
              :aria-label="`管理目录 ${node.folder.name}`"
              @click.stop="toggleFolderMenu(node.folder.id)"
            >
              ⋯
            </button>
          </div>

          <div
            v-if="activeFolderId === node.folder.id"
            class="action-panel"
            @keydown.escape.stop="closeFolderPanel"
          >
            <div v-if="activeFolderMode === 'menu'" class="panel-btn-row">
              <button
                type="button"
                class="panel-btn"
                :disabled="busy"
                @click="openFolderSubMode(node.folder, 'createChild')"
              >
                子目录
              </button>
              <button
                type="button"
                class="panel-btn"
                :disabled="busy"
                @click="openFolderSubMode(node.folder, 'rename')"
              >
                重命名
              </button>
              <button
                type="button"
                class="panel-btn"
                :disabled="busy"
                @click="openFolderSubMode(node.folder, 'move')"
              >
                移动
              </button>
              <button
                type="button"
                class="panel-btn danger-btn"
                :disabled="busy"
                @click="submitFolderDelete(node.folder)"
              >
                删除
              </button>
            </div>

            <form
              v-else-if="activeFolderMode === 'rename'"
              class="inline-form compact-form"
              @submit.prevent="submitFolderRename(node.folder)"
            >
              <input
                :ref="setFolderInputRef"
                v-model="folderTextInput"
                type="text"
                class="inline-input"
                placeholder="新的目录名"
                aria-label="重命名目录"
                :disabled="busy"
              />
              <div class="inline-actions">
                <button
                  type="submit"
                  class="primary-mini"
                  :disabled="busy || !folderTextInput.trim()"
                >
                  保存
                </button>
                <button type="button" class="mini-btn" @click="closeFolderPanel">
                  取消
                </button>
              </div>
            </form>

            <form
              v-else-if="activeFolderMode === 'createChild'"
              class="inline-form compact-form"
              @submit.prevent="submitFolderCreateChild(node.folder)"
            >
              <input
                :ref="setFolderInputRef"
                v-model="folderTextInput"
                type="text"
                class="inline-input"
                placeholder="输入子目录名称"
                aria-label="新建子目录名称"
                :disabled="busy"
              />
              <div class="inline-actions">
                <button
                  type="submit"
                  class="primary-mini"
                  :disabled="busy || !folderTextInput.trim()"
                >
                  创建
                </button>
                <button type="button" class="mini-btn" @click="closeFolderPanel">
                  取消
                </button>
              </div>
            </form>

            <div v-else-if="activeFolderMode === 'move'" class="move-menu">
              <div class="move-head">
                <span class="move-title">移动到目标目录</span>
                <button type="button" class="mini-btn" @click="closeFolderPanel">
                  关闭
                </button>
              </div>
              <div v-if="moveTargetsForActive.length > 0" class="move-list">
                <button
                  v-for="target in moveTargetsForActive"
                  :key="target.id === null ? 'root' : target.id"
                  type="button"
                  class="move-item"
                  :disabled="busy"
                  @click="submitFolderMove(node.folder.id, target.id)"
                >
                  {{ target.label }}
                </button>
              </div>
              <p v-else class="empty-note">暂无可移动的目标目录</p>
            </div>
          </div>
        </li>
      </ul>

      <p v-else class="empty-note">暂无文件夹，点击「新建」创建目录</p>
    </section>

    <section class="org-section" aria-label="标签管理">
      <header class="section-head">
        <div class="head-left">
          <h2 class="section-title">标签</h2>
          <span class="section-count">{{ tags.length }}</span>
        </div>
        <button
          v-if="tag"
          type="button"
          class="mini-btn"
          @click="clearTagFilter"
        >
          清除筛选
        </button>
      </header>

      <ul v-if="tags.length > 0" class="tag-list">
        <li v-for="t in tags" :key="t" class="tag-item">
          <div class="tag-row" :class="{ selected: tag === t }">
            <button
              type="button"
              class="tag-main"
              :aria-pressed="tag === t"
              @click="toggleTag(t)"
            >
              <span class="tag-hash" aria-hidden="true">#</span>
              <span class="row-label">{{ t }}</span>
            </button>
            <button
              type="button"
              class="more-btn"
              :class="{ open: activeTag === t }"
              :disabled="busy"
              :aria-expanded="activeTag === t"
              :aria-label="`管理标签 ${t}`"
              @click.stop="toggleTagMenu(t)"
            >
              ⋯
            </button>
          </div>

          <div
            v-if="activeTag === t"
            class="action-panel"
            @keydown.escape.stop="closeTagPanel"
          >
            <div v-if="activeTagMode === 'menu'" class="panel-btn-row">
              <button
                type="button"
                class="panel-btn"
                :disabled="busy"
                @click="openTagRename(t)"
              >
                改名
              </button>
              <button
                type="button"
                class="panel-btn danger-btn"
                :disabled="busy"
                @click="submitTagDelete(t)"
              >
                删除
              </button>
            </div>

            <form
              v-else
              class="inline-form compact-form"
              @submit.prevent="submitTagRename(t)"
            >
              <input
                :ref="setTagInputRef"
                v-model="tagTextInput"
                type="text"
                class="inline-input"
                placeholder="新的标签名"
                aria-label="重命名标签"
                :disabled="busy"
              />
              <div class="inline-actions">
                <button
                  type="submit"
                  class="primary-mini"
                  :disabled="busy || !tagTextInput.trim()"
                >
                  保存
                </button>
                <button type="button" class="mini-btn" @click="closeTagPanel">
                  取消
                </button>
              </div>
            </form>
          </div>
        </li>
      </ul>

      <p v-else class="empty-note">暂无标签</p>
    </section>
  </aside>
</template>

<style scoped>
.organizer {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 12px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 12px;
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
  box-sizing: border-box;
  min-width: 0;
}

.org-section {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.org-section + .org-section {
  padding-top: 12px;
  border-top: 1px solid var(--line, #e2e0d8);
}

.section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.head-left {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.section-title {
  margin: 0;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--muted, #656d76);
  letter-spacing: 0.02em;
}

.section-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--bg, #f7f6f2);
  color: var(--muted, #656d76);
  font-size: 11px;
}

.busy-badge {
  font-size: 11px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--soft, #eef3ef);
  color: var(--accent, #2f6f4e);
}

.mini-btn,
.primary-mini {
  height: 26px;
  padding: 0 8px;
  border-radius: 7px;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease, opacity 0.15s ease;
}

.mini-btn {
  border: 1px solid var(--line, #e2e0d8);
  background: var(--bg, #f7f6f2);
  color: var(--ink, #1f2328);
}

.mini-btn:hover:not(:disabled) {
  border-color: var(--accent, #2f6f4e);
  background: var(--soft, #eef3ef);
}

.primary-mini {
  border: 1px solid var(--accent, #2f6f4e);
  background: var(--accent, #2f6f4e);
  color: var(--on-accent, #ffffff);
}

.primary-mini:hover:not(:disabled) {
  opacity: 0.9;
}

.mini-btn:disabled,
.primary-mini:disabled,
.panel-btn:disabled,
.more-btn:disabled,
.move-item:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.folder-list,
.tag-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.folder-item,
.tag-item {
  min-width: 0;
}

.tree-row,
.tag-row {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 32px;
  padding: 2px 6px;
  border: 1px solid transparent;
  border-radius: 8px;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.tree-row:hover,
.tag-row:hover {
  background: var(--bg, #f7f6f2);
}

.tree-row.selected,
.tag-row.selected {
  background: var(--soft, #eef3ef);
  border-color: color-mix(in srgb, var(--accent, #2f6f4e) 35%, transparent);
}

.tree-row.selected .row-label,
.tag-row.selected .row-label {
  color: var(--accent, #2f6f4e);
  font-weight: 600;
}

.tree-row.dragging {
  opacity: 0.45;
}

.tree-row.drop-active {
  background: var(--soft, #eef3ef);
  border-color: var(--accent, #2f6f4e);
  border-style: dashed;
}

.tree-row[data-depth='0'] {
  padding-left: 6px;
}
.tree-row[data-depth='1'] {
  padding-left: 18px;
}
.tree-row[data-depth='2'] {
  padding-left: 30px;
}
.tree-row[data-depth='3'] {
  padding-left: 42px;
}
.tree-row[data-depth='4'] {
  padding-left: 54px;
}
.tree-row[data-depth='5'] {
  padding-left: 66px;
}
.tree-row[data-depth='6'] {
  padding-left: 78px;
}

.twisty-btn,
.twisty-spacer {
  flex-shrink: 0;
  width: 20px;
  height: 24px;
}

.twisty-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: none;
  border-radius: 5px;
  background: transparent;
  color: var(--muted, #656d76);
  font-size: 11px;
  cursor: pointer;
}

.twisty-btn:hover {
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
}

.row-main,
.tag-main {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 28px;
  padding: 2px 4px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--ink, #1f2328);
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.row-icon,
.tag-hash {
  flex-shrink: 0;
  font-size: 12px;
  color: var(--muted, #656d76);
}

.row-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.drop-hint {
  flex-shrink: 0;
  font-size: 11px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 6px;
  background: var(--accent, #2f6f4e);
  color: var(--on-accent, #ffffff);
}

.more-btn {
  flex-shrink: 0;
  width: 26px;
  height: 26px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: var(--muted, #656d76);
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
  opacity: 0.72;
}

.tree-row:hover .more-btn,
.tag-row:hover .more-btn,
.more-btn:focus-visible,
.more-btn.open {
  opacity: 1;
  color: var(--ink, #1f2328);
}

.more-btn.open {
  background: var(--panel, #ffffff);
  border-color: var(--line, #e2e0d8);
}

.action-panel {
  margin: 4px 0 6px 12px;
  padding: 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 9px;
  background: var(--bg, #f7f6f2);
}

.panel-btn-row {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.panel-btn {
  height: 26px;
  padding: 0 9px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 6px;
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
  font-size: 12px;
  cursor: pointer;
}

.panel-btn:hover:not(:disabled) {
  border-color: var(--accent, #2f6f4e);
  background: var(--soft, #eef3ef);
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

.inline-form {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 9px;
  background: var(--bg, #f7f6f2);
}

.compact-form {
  padding: 0;
  border: none;
  background: transparent;
}

.inline-input {
  width: 100%;
  height: 30px;
  padding: 0 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 7px;
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
  font-size: 12.5px;
  box-sizing: border-box;
}

.inline-input:focus {
  outline: none;
  border-color: var(--accent, #2f6f4e);
}

.inline-actions {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
}

.move-menu {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.move-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.move-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--muted, #656d76);
}

.move-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 180px;
  overflow-y: auto;
}

.move-item {
  width: 100%;
  padding: 6px 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 6px;
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
  font-size: 12px;
  text-align: left;
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.move-item:hover:not(:disabled) {
  border-color: var(--accent, #2f6f4e);
  background: var(--soft, #eef3ef);
  color: var(--accent, #2f6f4e);
}

.empty-note {
  margin: 4px 2px;
  font-size: 12px;
  color: var(--muted, #656d76);
}

button:focus-visible,
input:focus-visible {
  outline: 2px solid var(--accent, #2f6f4e);
  outline-offset: 1px;
}

@media (max-width: 480px) {
  .organizer {
    padding: 10px;
  }

  .tree-row,
  .tag-row {
    min-height: 36px;
  }

  .tree-row[data-depth='4'] {
    padding-left: 44px;
  }
  .tree-row[data-depth='5'] {
    padding-left: 52px;
  }
  .tree-row[data-depth='6'] {
    padding-left: 60px;
  }

  .action-panel {
    margin-left: 4px;
  }
}
</style>
