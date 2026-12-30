<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { Book, DuplicateInfo, Edit, Folder } from './contracts'
import { normalizeTags, parseBookmarkUrl, validateManualBodyClient } from './libraryActions'

const props = defineProps<{
  item: Book | null
  folders: Folder[]
  busy: boolean
  error: string
  errorCode?: number
  duplicate?: DuplicateInfo | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'save', d: Edit): void
  (e: 'locate', id: number): void
}>()

const dialogRef = ref<HTMLDialogElement | null>(null)
const urlInputRef = ref<HTMLInputElement | null>(null)
const titleInputRef = ref<HTMLInputElement | null>(null)
const tagsInputRef = ref<HTMLInputElement | null>(null)
const bodyInputRef = ref<HTMLTextAreaElement | null>(null)

const localError = ref('')
const manualMode = ref(false)
const bodyDirty = ref(false)
const reanalyzeOnSave = ref(false)

const form = reactive<{
  url: string
  title: string
  category: string
  folder: number | null
  tagsRaw: string
  body: string
}>({
  url: '',
  title: '',
  category: '',
  folder: null,
  tagsRaw: '',
  body: '',
})

const isEdit = computed(() => props.item !== null)
const displayError = computed(() => localError.value || props.error)
const show422Fallback = computed(
  () => !isEdit.value && !manualMode.value && props.errorCode === 422 && Boolean(props.error),
)
const bodyBytes = computed(() => new TextEncoder().encode(form.body).length)
const bodyChars = computed(() => form.body.trim().length)

function syncFromItem(item: Book | null) {
  form.url = item ? item.url : ''
  form.title = item ? item.title : ''
  form.category = item ? item.category : ''
  form.folder = item ? item.folder : null
  form.tagsRaw = item ? item.tags.join(', ') : ''
  form.body = item ? (item.body ?? '') : ''
  localError.value = ''
  manualMode.value = false
  bodyDirty.value = false
  reanalyzeOnSave.value = false
}

syncFromItem(props.item)

watch(
  () => props.item,
  (next) => {
    syncFromItem(next)
    void nextTick(() => focusPrimaryField())
  },
)

watch(
  () => props.item?.body,
  (nextBody) => {
    if (isEdit.value && !bodyDirty.value && nextBody !== undefined) {
      form.body = nextBody
    }
  },
)

watch(
  () => props.error,
  (next) => {
    if (next) {
      localError.value = ''
    }
  },
)

interface FolderOption {
  id: number
  label: string
}

const folderOptions = computed<FolderOption[]>(() => {
  const byId = new Map<number, Folder>()
  const childrenMap = new Map<number | null, Folder[]>()

  for (const folder of props.folders) {
    byId.set(folder.id, folder)
  }

  for (const folder of props.folders) {
    const parentKey =
      folder.parent !== null && byId.has(folder.parent) && folder.parent !== folder.id
        ? folder.parent
        : null
    const bucket = childrenMap.get(parentKey)
    if (bucket) {
      bucket.push(folder)
    } else {
      childrenMap.set(parentKey, [folder])
    }
  }

  const options: FolderOption[] = []
  const visited = new Set<number>()

  function walk(parentId: number | null, depth: number) {
    const list = childrenMap.get(parentId)
    if (!list) return
    for (const folder of list) {
      if (visited.has(folder.id)) continue
      visited.add(folder.id)
      const prefix = depth > 0 ? `${'\u00A0\u00A0'.repeat(depth)}└ ` : ''
      options.push({ id: folder.id, label: `${prefix}${folder.name}` })
      walk(folder.id, depth + 1)
    }
  }

  walk(null, 0)

  for (const folder of props.folders) {
    if (!visited.has(folder.id)) {
      visited.add(folder.id)
      options.push({ id: folder.id, label: folder.name })
    }
  }

  if (form.folder !== null && !visited.has(form.folder)) {
    options.push({ id: form.folder, label: `文件夹 #${form.folder}` })
  }

  return options
})

const previewTags = computed<string[]>(() => {
  try {
    return normalizeTags(form.tagsRaw)
  } catch {
    return []
  }
})

function clearLocalError() {
  if (localError.value) localError.value = ''
}

function removeTag(tagToRemove: string) {
  if (props.busy) return
  const next = previewTags.value.filter((t) => t !== tagToRemove)
  form.tagsRaw = next.join(', ')
  clearLocalError()
}

function focusPrimaryField() {
  if (isEdit.value) {
    titleInputRef.value?.focus()
  } else {
    urlInputRef.value?.focus()
  }
}

function handleClose() {
  if (props.busy) return
  emit('close')
}

function handleBackdropClick(event: MouseEvent) {
  if (event.target === dialogRef.value) {
    handleClose()
  }
}

function enableManualMode() {
  if (props.busy) return
  manualMode.value = true
  localError.value = ''
  void nextTick(() => {
    if (!form.title.trim()) {
      titleInputRef.value?.focus()
    } else {
      bodyInputRef.value?.focus()
    }
  })
}

function onBodyInput() {
  bodyDirty.value = true
  clearLocalError()
  if (isEdit.value && form.body.trim() && props.item?.status === 'waiting_content') {
    reanalyzeOnSave.value = true
  }
}

function handleSubmit(forceReanalyze = false) {
  if (props.busy) return
  clearLocalError()

  let finalUrl: string
  if (props.item) {
    finalUrl = props.item.url
    if (!form.title.trim()) {
      localError.value = '编辑模式下标题不能为空'
      titleInputRef.value?.focus()
      return
    }
  } else {
    try {
      finalUrl = parseBookmarkUrl(form.url)
    } catch (err) {
      localError.value = err instanceof Error && err.message ? err.message : '请输入有效的公开网址'
      urlInputRef.value?.focus()
      return
    }
  }

  let tags: string[]
  try {
    tags = normalizeTags(form.tagsRaw)
  } catch (err) {
    localError.value = err instanceof Error && err.message ? err.message : '标签格式无效'
    tagsInputRef.value?.focus()
    return
  }

  let cleanBody: string | undefined
  if (!isEdit.value && manualMode.value) {
    try {
      cleanBody = validateManualBodyClient(form.body)
    } catch (err) {
      localError.value = err instanceof Error && err.message ? err.message : '正文内容无效'
      bodyInputRef.value?.focus()
      return
    }
  } else if (isEdit.value && bodyDirty.value) {
    try {
      cleanBody = validateManualBodyClient(form.body)
    } catch (err) {
      localError.value = err instanceof Error && err.message ? err.message : '正文内容无效'
      bodyInputRef.value?.focus()
      return
    }
  }

  emit('save', {
    url: finalUrl,
    title: form.title.trim(),
    category: form.category.trim(),
    folder: form.folder,
    tags,
    manual: !isEdit.value && manualMode.value ? true : undefined,
    body: cleanBody,
    reanalyze: isEdit.value ? Boolean(forceReanalyze || reanalyzeOnSave.value) : undefined,
  })
}

onMounted(() => {
  const el = dialogRef.value
  if (el && typeof el.showModal === 'function' && !el.open) {
    el.showModal()
  }
  void nextTick(() => {
    focusPrimaryField()
  })
})

onBeforeUnmount(() => {
  const el = dialogRef.value
  if (el && typeof el.close === 'function' && el.open) {
    el.close()
  }
})
</script>

<template>
  <dialog
    ref="dialogRef"
    class="dialog"
    aria-labelledby="book-editor-title"
    @cancel.prevent="handleClose"
    @click="handleBackdropClick"
  >
    <form class="panel" novalidate @submit.prevent="handleSubmit(false)">
      <header class="header">
        <div class="title-group">
          <h2 id="book-editor-title" class="title">
            {{ isEdit ? '编辑书签' : manualMode ? '手动保存书签' : '新增书签' }}
          </h2>
          <span v-if="item" class="badge">
            {{ item.local ? '本地书签' : 'Shiori 同步' }}
          </span>
          <span v-else-if="manualMode" class="badge">手动模式</span>
        </div>
        <button
          type="button"
          class="icon-btn"
          aria-label="关闭弹窗"
          :disabled="busy"
          @click="handleClose"
        >
          ×
        </button>
      </header>

      <div class="body">
        <div v-if="displayError" class="alert" role="alert">
          <p class="alert-text">{{ displayError }}</p>
          <div v-if="duplicate && !isEdit" class="alert-extra">
            <span class="dup-name">已有条目：{{ duplicate.title || duplicate.url }}</span>
            <button
              type="button"
              class="inline-cta"
              :disabled="busy"
              @click="emit('locate', duplicate.id)"
            >
              查看已有收藏
            </button>
          </div>
          <div v-else-if="show422Fallback" class="alert-extra">
            <span class="dup-name">可改为手动保存并按需粘贴正文，不会丢失这条链接。</span>
            <button
              type="button"
              class="inline-cta"
              :disabled="busy"
              @click="enableManualMode"
            >
              改为手动保存 / 粘贴正文
            </button>
          </div>
        </div>

        <div class="field">
          <div class="label-row">
            <label for="be-url" class="label">
              公开网址<span v-if="!isEdit" class="req">*</span>
            </label>
            <span v-if="isEdit" class="pill pill-lock">已锁定 · 不可修改</span>
            <button
              v-else-if="!manualMode"
              type="button"
              class="mode-link"
              :disabled="busy"
              @click="enableManualMode"
            >
              直接手动保存 / 粘贴正文
            </button>
            <button
              v-else
              type="button"
              class="mode-link"
              :disabled="busy"
              @click="manualMode = false"
            >
              切回自动抓取
            </button>
          </div>
          <input
            id="be-url"
            ref="urlInputRef"
            v-model="form.url"
            type="url"
            class="input"
            inputmode="url"
            autocomplete="url"
            placeholder="https://example.com/article"
            :required="!isEdit"
            :readonly="isEdit"
            :disabled="busy || isEdit"
            @input="clearLocalError"
          />
          <p v-if="isEdit" class="hint">
            编辑模式下书签网址保持锁定，可更新标题、分类、文件夹、标签以及补录正文。
          </p>
          <p v-else-if="manualMode" class="hint">
            手动模式仍会校验公开 http(s) 协议与非私网安全边界，不发起外网抓取。
          </p>
          <p v-else class="hint">
            请输入可公开访问的 http(s) 网址；其余信息可留空自动补充。
          </p>
        </div>

        <div class="field">
          <label for="be-title" class="label">标题</label>
          <input
            id="be-title"
            ref="titleInputRef"
            v-model="form.title"
            type="text"
            class="input"
            autocomplete="off"
            :placeholder="manualMode ? '建议填写标题（留空将使用域名）' : '可选，留空时将尝试自动提取标题'"
            :disabled="busy"
            @input="clearLocalError"
          />
        </div>

        <div v-if="manualMode || isEdit" class="field">
          <div class="label-row">
            <label for="be-body" class="label">
              {{ isEdit ? '正文补录 / 编辑' : '正文内容（可选）' }}
            </label>
            <span class="pill">
              {{ bodyChars.toLocaleString('zh-CN') }} 字 · {{ Math.ceil(bodyBytes / 1024) }} KiB / 1024 KiB
            </span>
          </div>
          <textarea
            id="be-body"
            ref="bodyInputRef"
            v-model="form.body"
            class="textarea"
            rows="6"
            :placeholder="
              isEdit
                ? '可粘贴或修改文章正文；补录后可一键重新分析'
                : '可选粘贴纯文本正文：留空将保存为「等待正文」，填写正文后自动进入分析队列'
            "
            :disabled="busy"
            @input="onBodyInput"
          />
          <label v-if="isEdit" class="reanalyze-row">
            <input
              v-model="reanalyzeOnSave"
              type="checkbox"
              :disabled="busy || !form.body.trim()"
            />
            <span>保存后立即触发重新分析</span>
          </label>
          <p v-if="bodyChars > 12000" class="hint">
            当前正文超过 12,000 字，启用外部/本地模型时将自动分段提取并汇总（多次模型调用，可在详情页查看进度或随时取消）。
          </p>
          <p v-else-if="!isEdit" class="hint">
            支持纯文本（上限 1 MiB，自动过滤控制字符）；无正文保存为「等待正文」，后续可随时在编辑中补录。
          </p>
        </div>

        <div class="grid-2">
          <div class="field">
            <label for="be-category" class="label">分类</label>
            <input
              id="be-category"
              v-model="form.category"
              type="text"
              class="input"
              autocomplete="off"
              placeholder="如：技术、设计、阅读"
              :disabled="busy"
              @input="clearLocalError"
            />
          </div>

          <div class="field">
            <label for="be-folder" class="label">文件夹</label>
            <select
              id="be-folder"
              v-model="form.folder"
              class="input select"
              :disabled="busy"
              @change="clearLocalError"
            >
              <option :value="null">未归类（根目录）</option>
              <option v-for="opt in folderOptions" :key="opt.id" :value="opt.id">
                {{ opt.label }}
              </option>
            </select>
          </div>
        </div>

        <div class="field">
          <div class="label-row">
            <label for="be-tags" class="label">标签</label>
            <span v-if="previewTags.length > 0" class="pill">
              已识别 {{ previewTags.length }} 项
            </span>
          </div>
          <input
            id="be-tags"
            ref="tagsInputRef"
            v-model="form.tagsRaw"
            type="text"
            class="input"
            autocomplete="off"
            placeholder="逗号分隔，如：前端, Vue3, 工具"
            :disabled="busy"
            @input="clearLocalError"
          />
          <div v-if="previewTags.length > 0" class="tag-list" aria-label="标准化标签预览">
            <span v-for="tag in previewTags" :key="tag" class="tag-chip">
              <span class="tag-text">{{ tag }}</span>
              <button
                type="button"
                class="tag-remove"
                :aria-label="`移除标签 ${tag}`"
                :disabled="busy"
                @click="removeTag(tag)"
              >
                ×
              </button>
            </span>
          </div>
          <p v-else class="hint">
            支持用逗号分隔多个标签，保存时将自动去重与标准化。
          </p>
        </div>
      </div>

      <footer class="footer">
        <button
          type="button"
          class="btn btn-ghost"
          :disabled="busy"
          @click="handleClose"
        >
          取消
        </button>
        <button
          v-if="isEdit && form.body.trim()"
          type="button"
          class="btn btn-ghost"
          :disabled="busy"
          @click="handleSubmit(true)"
        >
          保存并重新分析
        </button>
        <button
          type="submit"
          class="btn btn-primary"
          :disabled="busy"
        >
          {{
            busy
              ? '保存中…'
              : isEdit
                ? '保存更改'
                : manualMode
                  ? form.body.trim()
                    ? '手动保存并分析'
                    : '手动保存'
                  : '添加书签'
          }}
        </button>
      </footer>
    </form>
  </dialog>
</template>

<style scoped>
.dialog {
  --d-bg: var(--panel, #ffffff);
  --d-surface: var(--bg, #f6f4ef);
  --d-ink: var(--ink, #1f2421);
  --d-muted: var(--muted, #5e6862);
  --d-line: var(--line, #dfdad0);
  --d-accent: var(--accent, #2d6a5b);
  --d-soft: var(--soft, #edf4f1);
  --d-err-bg: #fdf0ee;
  --d-err-ink: #9d2b22;
  --d-err-line: #f0c2bc;
  --d-shadow: 0 20px 48px rgba(15, 23, 20, 0.22);

  box-sizing: border-box;
  margin: auto;
  padding: 0;
  width: min(480px, calc(100vw - 24px));
  max-height: min(88dvh, 680px);
  border: 1px solid var(--d-line);
  border-radius: 14px;
  background: var(--d-bg);
  color: var(--d-ink);
  box-shadow: var(--d-shadow);
  overflow: hidden;
}

.dialog::backdrop {
  background: rgba(15, 20, 18, 0.48);
  backdrop-filter: blur(3px);
}

:global(html[data-theme='dark']) .dialog {
  --d-err-bg: rgba(190, 56, 46, 0.18);
  --d-err-ink: #ffb4ad;
  --d-err-line: rgba(235, 110, 99, 0.42);
  --d-shadow: 0 22px 54px rgba(0, 0, 0, 0.56);
}

.panel {
  display: flex;
  flex-direction: column;
  max-height: min(88dvh, 680px);
}

.header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--d-line);
  background: var(--d-bg);
  flex-shrink: 0;
}

.title-group {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.title {
  margin: 0;
  font-size: 16px;
  font-weight: 650;
  line-height: 1.3;
}

.badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--d-soft);
  color: var(--d-accent);
  white-space: nowrap;
}

.icon-btn {
  width: 32px;
  height: 32px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: var(--d-muted);
  font-size: 20px;
  line-height: 1;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.icon-btn:hover:not(:disabled) {
  background: var(--d-soft);
  color: var(--d-ink);
}

.body {
  padding: 14px 18px;
  overflow-y: auto;
  overscroll-behavior: contain;
  display: flex;
  flex-direction: column;
  gap: 13px;
}

.alert {
  margin: 0;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--d-err-bg);
  color: var(--d-err-ink);
  border: 1px solid var(--d-err-line);
  font-size: 12.5px;
  line-height: 1.5;
  font-weight: 500;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.alert-text {
  margin: 0;
  word-break: break-word;
}

.alert-extra {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 6px;
  border-top: 1px solid var(--d-err-line);
}

.dup-name {
  font-size: 12px;
  font-weight: 400;
  word-break: break-word;
  flex: 1 1 180px;
}

.inline-cta {
  height: 28px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--d-accent);
  background: var(--d-bg);
  color: var(--d-accent);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.inline-cta:hover:not(:disabled) {
  background: var(--d-soft);
}

.mode-link {
  border: none;
  background: transparent;
  box-shadow: none;
  min-height: 22px;
  padding: 0 4px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--d-accent);
  cursor: pointer;
}

.mode-link:hover:not(:disabled) {
  text-decoration: underline;
  background: transparent;
}

.textarea {
  width: 100%;
  box-sizing: border-box;
  min-height: 112px;
  max-height: 240px;
  padding: 8px 11px;
  border: 1px solid var(--d-line);
  border-radius: 9px;
  background: var(--d-bg);
  color: var(--d-ink);
  font: inherit;
  font-size: 13px;
  line-height: 1.55;
  resize: vertical;
}

.reanalyze-row {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  color: var(--d-ink);
  cursor: pointer;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.label-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--d-ink);
}

.req {
  color: var(--d-err-ink);
  margin-left: 2px;
}

.pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
  background: var(--d-surface);
  color: var(--d-muted);
  border: 1px solid var(--d-line);
}

.pill-lock {
  background: var(--d-soft);
  color: var(--d-accent);
  border-color: transparent;
}

.pill-req {
  background: var(--d-soft);
  color: var(--d-accent);
  border-color: transparent;
}

.input {
  width: 100%;
  box-sizing: border-box;
  height: 36px;
  padding: 0 11px;
  border: 1px solid var(--d-line);
  border-radius: 9px;
  background: var(--d-bg);
  color: var(--d-ink);
  font: inherit;
  font-size: 13px;
  transition: border-color 0.15s ease;
}

.input::placeholder {
  color: var(--d-muted);
  opacity: 0.78;
}

.input:disabled,
.input:read-only {
  background: var(--d-surface);
  opacity: 0.8;
  cursor: not-allowed;
}

.select {
  padding-right: 28px;
}

.grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.hint {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--d-muted);
}

.tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding-top: 2px;
}

.tag-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  padding: 2px 6px 2px 9px;
  border-radius: 999px;
  background: var(--d-soft);
  color: var(--d-accent);
  font-size: 12px;
  font-weight: 500;
}

.tag-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-remove {
  width: 18px;
  height: 18px;
  padding: 0;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: inherit;
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.tag-remove:hover:not(:disabled) {
  background: rgba(0, 0, 0, 0.08);
}

.footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  padding: 12px 18px;
  border-top: 1px solid var(--d-line);
  background: var(--d-bg);
  flex-shrink: 0;
}

.btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 36px;
  padding: 0 14px;
  border-radius: 9px;
  border: 1px solid transparent;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: opacity 0.15s ease, background-color 0.15s ease;
}

.btn-primary {
  background: var(--d-accent);
  color: var(--on-accent, #ffffff);
}

.btn-primary:hover:not(:disabled) {
  opacity: 0.92;
}

.btn-ghost {
  background: var(--d-bg);
  color: var(--d-ink);
  border-color: var(--d-line);
}

.btn-ghost:hover:not(:disabled) {
  background: var(--d-soft);
}

.btn:disabled,
.icon-btn:disabled,
.tag-remove:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.input:focus-visible,
.btn:focus-visible,
.icon-btn:focus-visible,
.tag-remove:focus-visible {
  outline: 2px solid var(--d-accent);
  outline-offset: 2px;
}

@media (max-width: 480px) {
  .dialog {
    width: calc(100vw - 16px);
    max-height: 92dvh;
    border-radius: 12px;
  }

  .panel {
    max-height: 92dvh;
  }

  .header {
    padding: 12px 14px;
  }

  .body {
    padding: 12px 14px;
    gap: 11px;
  }

  .grid-2 {
    grid-template-columns: 1fr;
  }

  .footer {
    padding: 10px 14px;
  }

  .footer .btn {
    flex: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .icon-btn,
  .input,
  .btn {
    transition: none;
  }
}
</style>
