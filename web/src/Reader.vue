<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Book } from './contracts'
import { labels } from './types'

type FontSize = 'sm' | 'md' | 'lg' | 'xl'
type LineHeight = 'tight' | 'normal' | 'loose'

const STORAGE_KEY = 'shuye.reader.typography'

const FONT_OPTIONS: ReadonlyArray<{ value: FontSize; label: string }> = [
  { value: 'sm', label: '小' },
  { value: 'md', label: '中' },
  { value: 'lg', label: '大' },
  { value: 'xl', label: '特大' },
]

const LEADING_OPTIONS: ReadonlyArray<{ value: LineHeight; label: string }> = [
  { value: 'tight', label: '紧凑' },
  { value: 'normal', label: '标准' },
  { value: 'loose', label: '宽松' },
]

const props = defineProps<{ item: Book }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const dialogRef = ref<HTMLDialogElement | null>(null)
const scrollRef = ref<HTMLElement | null>(null)
const fontSize = ref<FontSize>('md')
const lineHeight = ref<LineHeight>('normal')

let closedEmitted = false

function loadPreferences(): void {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY)
    if (!raw) return
    const parsed = JSON.parse(raw) as { size?: string; leading?: string }
    if (parsed.size && FONT_OPTIONS.some((o) => o.value === parsed.size)) {
      fontSize.value = parsed.size as FontSize
    }
    if (parsed.leading && LEADING_OPTIONS.some((o) => o.value === parsed.leading)) {
      lineHeight.value = parsed.leading as LineHeight
    }
  } catch {
    // Ignore storage errors in restricted contexts
  }
}

function savePreferences(): void {
  try {
    window.localStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({ size: fontSize.value, leading: lineHeight.value }),
    )
  } catch {
    // Ignore storage errors
  }
}

function setFontSize(next: FontSize): void {
  fontSize.value = next
  savePreferences()
}

function setLineHeight(next: LineHeight): void {
  lineHeight.value = next
  savePreferences()
}

function openDialog(): void {
  const el = dialogRef.value
  if (!el || el.open) return
  closedEmitted = false
  if (typeof el.showModal === 'function') {
    el.showModal()
  } else {
    el.setAttribute('open', '')
  }
}

function requestClose(): void {
  if (closedEmitted) return
  closedEmitted = true
  const el = dialogRef.value
  if (el?.open) {
    el.close()
  }
  emit('close')
}

function onDialogClick(e: MouseEvent): void {
  if (e.target === dialogRef.value) {
    requestClose()
  }
}

function scrollToTop(): void {
  scrollRef.value?.scrollTo({ top: 0, behavior: 'smooth' })
}

const paragraphs = computed<string[]>(() => {
  const raw = (props.item.body ?? '').replace(/\r\n?/g, '\n')
  if (!raw.trim()) return []
  return raw
    .split(/\n[ \t]*\n+/)
    .map((part) => part.replace(/^\n+|\n+$/g, ''))
    .filter((part) => part.length > 0)
})

const charCount = computed<number>(() => (props.item.body ?? '').replace(/\s+/g, '').length)

const safeUrl = computed<string>(() => {
  const raw = props.item.url.trim()
  if (!raw) return ''
  try {
    const parsed = new URL(raw)
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return parsed.href
    }
  } catch {
    return ''
  }
  return ''
})

const statusLabel = computed<string>(() => labels[props.item.status] ?? props.item.status)

onMounted(() => {
  loadPreferences()
  openDialog()
})

watch(
  () => props.item.id,
  () => {
    closedEmitted = false
    openDialog()
    scrollRef.value?.scrollTo({ top: 0 })
  },
)

onBeforeUnmount(() => {
  const el = dialogRef.value
  if (el?.open) {
    el.close()
  }
})
</script>

<template>
  <dialog
    ref="dialogRef"
    class="reader-dialog"
    aria-labelledby="reader-title"
    @cancel.prevent="requestClose"
    @click="onDialogClick"
  >
    <div class="reader-shell">
      <header class="reader-header">
        <div class="reader-title-wrap">
          <h2 id="reader-title" class="reader-title">
            {{ item.title || '无标题正文' }}
          </h2>
        </div>
        <button
          type="button"
          class="icon-close"
          aria-label="关闭阅读器"
          @click="requestClose"
        >
          关闭
        </button>
      </header>

      <div class="reader-toolbar" role="toolbar" aria-label="阅读排版设置">
        <div class="control-group" role="group" aria-label="字号设置">
          <span class="control-label">字号</span>
          <div class="seg-group">
            <button
              v-for="opt in FONT_OPTIONS"
              :key="opt.value"
              type="button"
              class="seg-btn"
              :class="{ active: fontSize === opt.value }"
              :aria-pressed="fontSize === opt.value"
              @click="setFontSize(opt.value)"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="control-group" role="group" aria-label="行距设置">
          <span class="control-label">行距</span>
          <div class="seg-group">
            <button
              v-for="opt in LEADING_OPTIONS"
              :key="opt.value"
              type="button"
              class="seg-btn"
              :class="{ active: lineHeight === opt.value }"
              :aria-pressed="lineHeight === opt.value"
              @click="setLineHeight(opt.value)"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="toolbar-meta">
          <span class="meta-count">{{ charCount.toLocaleString('zh-CN') }} 字</span>
          <button
            v-if="paragraphs.length > 0"
            type="button"
            class="ghost-btn"
            @click="scrollToTop"
          >
            回顶部
          </button>
        </div>
      </div>

      <article ref="scrollRef" class="reader-scroll" tabindex="0">
        <div class="reader-meta">
          <span v-if="item.category" class="meta-pill">{{ item.category }}</span>
          <span v-if="item.local" class="meta-pill meta-accent">本地正文</span>
          <span class="meta-pill">{{ statusLabel }}</span>
          <a
            v-if="safeUrl"
            :href="safeUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="meta-link"
          >
            查看原文
          </a>
        </div>

        <div v-if="item.tags.length > 0" class="reader-tags">
          <span v-for="t in item.tags" :key="t" class="tag-chip">#{{ t }}</span>
        </div>

        <div
          v-if="paragraphs.length > 0"
          class="reader-content"
          :class="[`size-${fontSize}`, `lead-${lineHeight}`]"
        >
          <p v-for="(para, idx) in paragraphs" :key="idx" class="reader-para">
            {{ para }}
          </p>
        </div>

        <div v-else class="reader-empty">
          <p class="empty-title">暂无纯文本正文</p>
          <p v-if="item.summary" class="empty-summary">{{ item.summary }}</p>
          <p v-else class="empty-hint">可先获取正文或打开原文查看。</p>
        </div>
      </article>
    </div>
  </dialog>
</template>

<style scoped>
.reader-dialog {
  width: min(760px, calc(100vw - 24px));
  max-width: calc(100vw - 16px);
  height: min(88dvh, 820px);
  max-height: calc(100dvh - 16px);
  margin: auto;
  padding: 0;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 14px;
  background: var(--panel, #ffffff);
  color: var(--ink, #1f2328);
  box-shadow: 0 20px 54px rgba(0, 0, 0, 0.22);
  overflow: hidden;
}

.reader-dialog::backdrop {
  background: rgba(12, 16, 20, 0.52);
  backdrop-filter: blur(2px);
}

.reader-shell {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  background: var(--panel, #ffffff);
}

.reader-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--line, #e2e0d8);
  background: var(--panel, #ffffff);
}

.reader-title-wrap {
  min-width: 0;
  flex: 1;
}

.reader-title {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  line-height: 1.35;
  color: var(--ink, #1f2328);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.icon-close {
  flex-shrink: 0;
  height: 30px;
  padding: 0 11px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 8px;
  background: var(--bg, #f7f6f2);
  color: var(--ink, #1f2328);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.icon-close:hover {
  background: var(--soft, #eef3ef);
  border-color: var(--accent, #2f6f4e);
}

.reader-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--line, #e2e0d8);
  background: var(--bg, #f7f6f2);
}

.control-group {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.control-label {
  font-size: 12px;
  color: var(--muted, #656d76);
  white-space: nowrap;
}

.seg-group {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 8px;
  background: var(--panel, #ffffff);
  gap: 2px;
}

.seg-btn {
  height: 26px;
  padding: 0 8px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--muted, #656d76);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.seg-btn:hover {
  color: var(--ink, #1f2328);
  background: var(--bg, #f7f6f2);
}

.seg-btn.active {
  background: var(--soft, #eef3ef);
  color: var(--accent, #2f6f4e);
  font-weight: 600;
}

.toolbar-meta {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}

.meta-count {
  font-size: 12px;
  color: var(--muted, #656d76);
  white-space: nowrap;
}

.ghost-btn {
  height: 26px;
  padding: 0 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 6px;
  background: var(--panel, #ffffff);
  color: var(--muted, #656d76);
  font-size: 12px;
  cursor: pointer;
  white-space: nowrap;
}

.ghost-btn:hover {
  color: var(--ink, #1f2328);
  border-color: var(--accent, #2f6f4e);
}

.reader-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 18px 24px 36px;
  background: var(--panel, #ffffff);
}

.reader-scroll:focus-visible {
  outline: 2px solid var(--accent, #2f6f4e);
  outline-offset: -2px;
}

.reader-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-bottom: 10px;
}

.meta-pill {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border: 1px solid var(--line, #e2e0d8);
  border-radius: 999px;
  background: var(--bg, #f7f6f2);
  color: var(--muted, #656d76);
  font-size: 11.5px;
}

.meta-accent {
  border-color: transparent;
  background: var(--soft, #eef3ef);
  color: var(--accent, #2f6f4e);
  font-weight: 500;
}

.meta-link {
  margin-left: auto;
  font-size: 12px;
  color: var(--accent, #2f6f4e);
  text-decoration: none;
}

.meta-link:hover {
  text-decoration: underline;
}

.reader-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 14px;
}

.tag-chip {
  max-width: 100%;
  overflow-wrap: anywhere;
  font-size: 11.5px;
  color: var(--muted, #656d76);
  background: var(--bg, #f7f6f2);
  padding: 2px 7px;
  border-radius: 6px;
}

.reader-content {
  max-width: 66ch;
  margin: 0 auto;
  color: var(--ink, #1f2328);
  letter-spacing: 0.01em;
}

.reader-para {
  margin: 0 0 0.95em;
  white-space: pre-wrap;
  word-break: break-word;
  overflow-wrap: anywhere;
}

.reader-para:last-child {
  margin-bottom: 0;
}

.size-sm {
  font-size: 14px;
}

.size-md {
  font-size: 16px;
}

.size-lg {
  font-size: 18px;
}

.size-xl {
  font-size: 21px;
}

.lead-tight {
  line-height: 1.55;
}

.lead-normal {
  line-height: 1.85;
}

.lead-loose {
  line-height: 2.18;
}

.reader-empty {
  max-width: 44ch;
  margin: 36px auto;
  padding: 20px;
  border: 1px dashed var(--line, #e2e0d8);
  border-radius: 10px;
  background: var(--bg, #f7f6f2);
  text-align: center;
}

.empty-title {
  margin: 0 0 8px;
  font-size: 14px;
  font-weight: 600;
  color: var(--ink, #1f2328);
}

.empty-summary {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.7;
  color: var(--ink, #1f2328);
  text-align: left;
  white-space: pre-wrap;
}

.empty-hint {
  margin: 0;
  font-size: 12.5px;
  color: var(--muted, #656d76);
}

button:focus-visible,
a:focus-visible {
  outline: 2px solid var(--accent, #2f6f4e);
  outline-offset: 1px;
}

@media (max-width: 480px) {
  .reader-dialog {
    width: calc(100vw - 12px);
    height: calc(100dvh - 16px);
    border-radius: 12px;
  }

  .reader-header {
    padding: 10px 12px;
  }

  .reader-title {
    font-size: 15px;
  }

  .reader-toolbar {
    padding: 8px 12px;
    gap: 6px 10px;
  }

  .seg-btn {
    padding: 0 7px;
  }

  .toolbar-meta {
    width: 100%;
    margin-left: 0;
    justify-content: space-between;
  }

  .reader-scroll {
    padding: 14px 14px 28px;
  }
}
</style>
