<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Book } from './contracts'
import { labels } from './types'

const props = defineProps<{
  items: Book[]
  grid: boolean
  selected: number[]
  busy: boolean
  hasFilters?: boolean
  canAdd?: boolean
}>()

const emit = defineEmits<{
  (e: 'open', book: Book): void
  (e: 'toggle', id: number): void
  (e: 'tag', name: string): void
  (e: 'edit', book: Book): void
  (e: 'clearFilters'): void
  (e: 'create'): void
}>()

const draggingId = ref<number | null>(null)
const selectedSet = computed<Set<number>>(() => new Set(props.selected))

function isSelected(id: number): boolean {
  return selectedSet.value.has(id)
}

function hashBook(book: Book): number {
  const seed = `${book.id}|${book.title}|${book.category}|${book.url}`
  let h = 2166136261
  for (let i = 0; i < seed.length; i += 1) {
    h ^= seed.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return h >>> 0
}

function coverClasses(book: Book): string[] {
  const h = hashBook(book)
  return [
    `tone-${h % 8}`,
    `pat-${(h >>> 3) % 6}`,
    `frame-${(h >>> 6) % 4}`,
  ]
}

function displayTitle(book: Book): string {
  const title = book.title.trim()
  if (title) return title
  const host = hostOf(book.url)
  return host || `未命名书页 #${book.id}`
}

function monogram(book: Book): string {
  const text = displayTitle(book)
  const chars = Array.from(text)
  const first = chars[0]
  return first ? first.toUpperCase() : '页'
}

function hostOf(url: string): string {
  const raw = url.trim()
  if (!raw) return ''
  try {
    return new URL(raw).hostname.replace(/^www\./, '')
  } catch {
    return ''
  }
}

function sourceLabel(book: Book): string {
  if (book.local) return '本地'
  return hostOf(book.url) || '网页'
}

function statusText(book: Book): string {
  const base = labels[book.status] ?? book.status
  const p = book.progress ?? book.meta
  if (book.status === 'running' && p?.mode === 'chunked' && (p.total_chunks ?? 0) > 1) {
    if (p.stage === 'reducing') {
      return `汇总中 ${p.total_chunks}/${p.total_chunks}`
    }
    return `分析中 ${p.completed_chunks ?? 0}/${p.total_chunks}`
  }
  return base
}

function chunkBadge(book: Book): string {
  const p = book.progress ?? book.meta
  if (book.status === 'completed' && p?.mode === 'chunked' && (p.total_chunks ?? 0) > 1) {
    return `${p.total_chunks}段汇总`
  }
  return ''
}

function cleanTags(book: Book): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const raw of book.tags) {
    const trimmed = raw.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    result.push(raw)
  }
  return result
}

function onOpen(book: Book): void {
  emit('open', book)
}

function onToggle(id: number): void {
  if (props.busy) return
  emit('toggle', id)
}

function onTag(name: string): void {
  emit('tag', name)
}

function onEdit(book: Book): void {
  if (props.busy) return
  emit('edit', book)
}

function onDragStart(event: DragEvent, book: Book): void {
  if (props.busy) {
    event.preventDefault()
    return
  }
  draggingId.value = book.id
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData('application/book', String(book.id))
    event.dataTransfer.setData('text/plain', displayTitle(book))
  }
}

function onDragEnd(): void {
  draggingId.value = null
}
</script>

<template>
  <section
    class="shelf"
    :class="{ 'is-grid': grid, 'is-list': !grid, 'is-busy': busy }"
    :aria-busy="busy ? 'true' : undefined"
    aria-label="书架列表"
  >
    <div v-if="busy && items.length > 0" class="busy-bar" role="status" aria-live="polite">
      <span class="busy-dot" aria-hidden="true" />
      <span>正在同步书架…</span>
    </div>

    <div v-if="items.length === 0 && busy" class="skeleton-wrap" role="status" aria-live="polite">
      <div v-for="n in 6" :key="n" class="skeleton-item">
        <div class="sk-cover" />
        <div class="sk-lines">
          <div class="sk-line wide" />
          <div class="sk-line mid" />
          <div class="sk-line short" />
        </div>
      </div>
    </div>

    <div v-else-if="items.length === 0" class="empty-state">
      <div class="empty-book" aria-hidden="true">
        <span class="empty-spine" />
        <span class="empty-glyph">页</span>
      </div>
      <p class="empty-title">{{ hasFilters ? '没有匹配的收藏' : '暂无藏书' }}</p>
      <p class="empty-desc">
        {{
          hasFilters
            ? '当前筛选条件下没有命中内容，可清空筛选条件或调整关键词。'
            : '书库还没有收藏内容，可点击下方按钮添加公开网页或同步 Shiori。'
        }}
      </p>
      <div v-if="hasFilters || canAdd" class="empty-actions">
        <button
          v-if="hasFilters"
          type="button"
          class="empty-btn"
          @click="emit('clearFilters')"
        >
          清空全部筛选
        </button>
        <button
          v-if="!hasFilters && canAdd"
          type="button"
          class="primary empty-btn"
          @click="emit('create')"
        >
          + 新增公开网页
        </button>
      </div>
    </div>

    <div v-else class="items-flow" role="list">
      <article
        v-for="book in items"
        :key="book.id"
        role="listitem"
        class="book-item"
        :class="{
          selected: isSelected(book.id),
          dragging: draggingId === book.id,
        }"
        :draggable="!busy"
        @dragstart="onDragStart($event, book)"
        @dragend="onDragEnd"
      >
        <div class="check-slot">
          <label class="check-hit" :title="isSelected(book.id) ? '取消选择' : '选择此书'">
            <input
              type="checkbox"
              class="book-check"
              :checked="isSelected(book.id)"
              :disabled="busy"
              :aria-label="`选择 ${displayTitle(book)}`"
              @change="onToggle(book.id)"
            />
          </label>
        </div>

        <div
          class="cover"
          :class="coverClasses(book)"
          aria-hidden="true"
          @click="onOpen(book)"
        >
          <span class="cover-spine" />
          <div class="cover-inner">
            <div class="cover-top">
              <span class="cover-kicker">{{ book.category.trim() || sourceLabel(book) }}</span>
              <span class="cover-seal">{{ monogram(book) }}</span>
            </div>
            <div class="cover-plate">
              <span class="cover-title">{{ displayTitle(book) }}</span>
            </div>
            <div class="cover-foot">
              <span class="cover-origin">{{ sourceLabel(book) }}</span>
            </div>
          </div>
        </div>

        <div class="book-body">
          <div class="meta-bar">
            <span
              class="status-badge"
              :data-status="book.status"
              :title="book.status === 'failed' && book.error ? book.error : (book.progress?.message || statusText(book))"
            >
              <span class="status-dot" aria-hidden="true" />
              <span>{{ statusText(book) }}</span>
            </span>

            <span
              v-if="chunkBadge(book)"
              class="meta-cat"
              :title="`长文分段分析：共 ${book.progress?.total_chunks ?? book.meta?.total_chunks} 段，${book.progress?.calls_used ?? book.meta?.calls_used ?? ''} 次调用`"
            >
              {{ chunkBadge(book) }}
            </span>

            <span v-if="book.category.trim()" class="meta-cat" :title="book.category">
              {{ book.category }}
            </span>

            <span class="meta-source" :title="book.local ? '本地文档' : book.url">
              {{ sourceLabel(book) }}
            </span>
          </div>

          <h3 class="title-wrap">
            <button
              type="button"
              class="title-btn"
              :title="displayTitle(book)"
              @click="onOpen(book)"
            >
              {{ displayTitle(book) }}
            </button>
          </h3>

          <p
            v-if="book.status === 'failed' && book.error.trim()"
            class="excerpt is-error"
            :title="book.error"
          >
            {{ book.error }}
          </p>
          <p v-else-if="book.summary.trim()" class="excerpt" @click="onOpen(book)">
            {{ book.summary }}
          </p>

          <div class="foot-row">
            <div v-if="cleanTags(book).length > 0" class="tag-list" aria-label="标签">
              <button
                v-for="tagName in cleanTags(book)"
                :key="tagName"
                type="button"
                class="tag-chip"
                :title="`筛选标签：${tagName}`"
                @click.stop="onTag(tagName)"
              >
                {{ tagName }}
              </button>
            </div>
            <span v-else class="tag-placeholder" aria-hidden="true" />

            <button
              type="button"
              class="edit-btn"
              :disabled="busy"
              :aria-label="`编辑 ${displayTitle(book)}`"
              @click.stop="onEdit(book)"
            >
              编辑
            </button>
          </div>
        </div>
      </article>
    </div>
  </section>
</template>

<style scoped>
.shelf {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}

.busy-bar {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: 7px;
  padding: 4px 10px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--panel);
  color: var(--accent);
  font-size: 12px;
  font-weight: 500;
}

.busy-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: var(--accent);
  animation: pulse 1.2s ease-in-out infinite;
}

/* 网格与列表容器 */
.items-flow {
  display: grid;
  min-width: 0;
}

.shelf.is-grid .items-flow {
  grid-template-columns: repeat(auto-fill, minmax(216px, 1fr));
  gap: 14px;
}

.shelf.is-list .items-flow {
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
}

/* 单本书籍容器 */
.book-item {
  position: relative;
  min-width: 0;
  border: 1px solid var(--line);
  border-radius: var(--radius, 12px);
  background: var(--panel);
  box-shadow: var(--shadow-xs, 0 1px 2px rgba(24, 34, 28, 0.05));
  transition:
    border-color 0.18s ease,
    box-shadow 0.18s ease,
    transform 0.16s ease,
    opacity 0.16s ease;
}

.book-item:hover {
  border-color: var(--line-strong, var(--accent));
  box-shadow: var(--shadow-sm, 0 4px 12px rgba(24, 34, 28, 0.08));
}

.book-item.selected {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px var(--focus-ring, rgba(31, 84, 64, 0.22));
}

.book-item.dragging {
  opacity: 0.48;
  transform: scale(0.985);
}

.book-item[draggable="true"] {
  cursor: grab;
}

.book-item[draggable="true"]:active {
  cursor: grabbing;
}

/* 网格视图排布 */
.shelf.is-grid .book-item {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.shelf.is-grid .book-item:hover {
  transform: translateY(-2px);
}

.shelf.is-grid .check-slot {
  position: absolute;
  top: 8px;
  left: 8px;
  z-index: 3;
}

.shelf.is-grid .check-hit {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: var(--panel);
  border: 1px solid var(--line);
  box-shadow: 0 1px 4px rgba(15, 25, 20, 0.18);
  cursor: pointer;
}

.shelf.is-grid .cover {
  aspect-ratio: 16 / 10;
  border-bottom: 1px solid var(--line);
}

.shelf.is-grid .book-body {
  display: flex;
  flex-direction: column;
  gap: 7px;
  padding: 11px 12px 10px;
  flex: 1;
  min-width: 0;
}

/* 列表视图排布 */
.shelf.is-list .book-item {
  display: grid;
  grid-template-columns: auto 50px minmax(0, 1fr);
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
}

.shelf.is-list .check-slot {
  display: flex;
  align-items: center;
}

.shelf.is-list .check-hit {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 7px;
  cursor: pointer;
}

.shelf.is-list .check-hit:hover {
  background: var(--soft);
}

.shelf.is-list .cover {
  width: 50px;
  height: 66px;
  border-radius: 7px;
  border: 1px solid rgba(25, 34, 29, 0.16);
  box-shadow: 0 2px 5px rgba(18, 28, 22, 0.12);
}

.shelf.is-list .cover-inner {
  padding: 6px 5px 6px 8px;
  justify-content: center;
  align-items: center;
}

.shelf.is-list .cover-plate,
.shelf.is-list .cover-foot {
  display: none;
}

.shelf.is-list .cover-top {
  display: flex;
  justify-content: center;
  width: 100%;
  padding-left: 0;
}

.shelf.is-list .cover-kicker {
  display: none;
}

.shelf.is-list .cover-seal {
  width: 24px;
  height: 24px;
  font-size: 13px;
}

.shelf.is-list .book-body {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.book-check {
  width: 15px;
  height: 15px;
  margin: 0;
  cursor: pointer;
}

/* ===== 本地程序化 CSS 多样封面 ===== */
.cover {
  --c-bg-1: #214b3c;
  --c-bg-2: #163329;
  --c-fg: #f4efe4;
  --c-sub: rgba(244, 239, 228, 0.78);
  --c-orn: rgba(158, 197, 178, 0.22);
  --c-plate: rgba(252, 248, 238, 0.12);
  --c-plate-border: rgba(244, 239, 228, 0.28);

  position: relative;
  overflow: hidden;
  cursor: pointer;
  user-select: none;
  background: linear-gradient(145deg, var(--c-bg-1) 0%, var(--c-bg-2) 100%);
  color: var(--c-fg);
}

/* 8 套书衣配色 */
.cover.tone-0 {
  --c-bg-1: #214e3e;
  --c-bg-2: #153429;
  --c-fg: #f4efe4;
  --c-sub: rgba(244, 239, 228, 0.78);
  --c-orn: rgba(164, 206, 184, 0.22);
  --c-plate: rgba(250, 246, 236, 0.11);
  --c-plate-border: rgba(244, 239, 228, 0.28);
}

.cover.tone-1 {
  --c-bg-1: #274256;
  --c-bg-2: #182b3a;
  --c-fg: #f3efe7;
  --c-sub: rgba(243, 239, 231, 0.76);
  --c-orn: rgba(168, 199, 218, 0.22);
  --c-plate: rgba(247, 244, 238, 0.11);
  --c-plate-border: rgba(243, 239, 231, 0.26);
}

.cover.tone-2 {
  --c-bg-1: #744230;
  --c-bg-2: #4e2a1e;
  --c-fg: #f8f1e8;
  --c-sub: rgba(248, 241, 232, 0.8);
  --c-orn: rgba(226, 179, 148, 0.22);
  --c-plate: rgba(252, 245, 237, 0.12);
  --c-plate-border: rgba(248, 241, 232, 0.28);
}

.cover.tone-3 {
  --c-bg-1: #ece4d3;
  --c-bg-2: #ddd1ba;
  --c-fg: #223029;
  --c-sub: rgba(34, 48, 41, 0.7);
  --c-orn: rgba(31, 84, 64, 0.14);
  --c-plate: rgba(255, 253, 248, 0.62);
  --c-plate-border: rgba(31, 84, 64, 0.26);
}

.cover.tone-4 {
  --c-bg-1: #415536;
  --c-bg-2: #2b3a23;
  --c-fg: #f4f1e6;
  --c-sub: rgba(244, 241, 230, 0.78);
  --c-orn: rgba(185, 205, 162, 0.22);
  --c-plate: rgba(250, 248, 238, 0.11);
  --c-plate-border: rgba(244, 241, 230, 0.26);
}

.cover.tone-5 {
  --c-bg-1: #533546;
  --c-bg-2: #36212e;
  --c-fg: #f6eef2;
  --c-sub: rgba(246, 238, 242, 0.78);
  --c-orn: rgba(212, 170, 192, 0.22);
  --c-plate: rgba(252, 246, 249, 0.11);
  --c-plate-border: rgba(246, 238, 242, 0.26);
}

.cover.tone-6 {
  --c-bg-1: #69532e;
  --c-bg-2: #46361d;
  --c-fg: #f7f1e3;
  --c-sub: rgba(247, 241, 227, 0.78);
  --c-orn: rgba(224, 196, 138, 0.23);
  --c-plate: rgba(252, 247, 235, 0.11);
  --c-plate-border: rgba(247, 241, 227, 0.27);
}

.cover.tone-7 {
  --c-bg-1: #303b37;
  --c-bg-2: #1f2623;
  --c-fg: #f0ece3;
  --c-sub: rgba(240, 236, 227, 0.76);
  --c-orn: rgba(146, 184, 168, 0.22);
  --c-plate: rgba(246, 243, 236, 0.1);
  --c-plate-border: rgba(240, 236, 227, 0.25);
}

/* 6 种程序化底纹（纯 CSS 渐变） */
.cover::before {
  content: "";
  position: absolute;
  inset: 0;
  pointer-events: none;
}

.cover.pat-0::before {
  background-image:
    repeating-linear-gradient(0deg, var(--c-orn) 0 1px, transparent 1px 14px),
    repeating-linear-gradient(90deg, var(--c-orn) 0 1px, transparent 1px 14px);
}

.cover.pat-1::before {
  background-image:
    radial-gradient(circle at 86% 20%, transparent 18px, var(--c-orn) 19px 20px, transparent 21px 38px, var(--c-orn) 39px 40px, transparent 41px 60px, var(--c-orn) 61px 62px, transparent 63px);
}

.cover.pat-2::before {
  background-image:
    repeating-linear-gradient(135deg, var(--c-orn) 0 1px, transparent 1px 12px);
}

.cover.pat-3::before {
  inset: 8px 8px 8px 14px;
  border: 1px solid var(--c-plate-border);
  border-radius: 3px;
}

.cover.pat-4::before {
  background-image:
    radial-gradient(ellipse at 18% 108%, var(--c-orn) 0 42%, transparent 43%),
    radial-gradient(ellipse at 85% 112%, var(--c-orn) 0 36%, transparent 37%);
}

.cover.pat-5::before {
  background-image: radial-gradient(var(--c-orn) 1.25px, transparent 1.25px);
  background-size: 12px 12px;
}

/* 左侧书脊压痕 */
.cover-spine {
  position: absolute;
  top: 0;
  bottom: 0;
  left: 0;
  width: 10px;
  background: linear-gradient(
    90deg,
    rgba(0, 0, 0, 0.24) 0%,
    rgba(0, 0, 0, 0.08) 55%,
    rgba(255, 255, 255, 0.18) 72%,
    rgba(0, 0, 0, 0.12) 86%,
    transparent 100%
  );
  pointer-events: none;
}

.cover-inner {
  position: relative;
  z-index: 1;
  height: 100%;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 6px;
  padding: 10px 12px 10px 18px;
}

.cover-top {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
  padding-left: 28px;
}

.cover-kicker {
  font-size: 10.5px;
  letter-spacing: 0.04em;
  color: var(--c-sub);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 120px;
}

.cover-seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  flex: none;
  border-radius: 5px;
  border: 1px solid var(--c-plate-border);
  background: var(--c-plate);
  font-family: var(--font-serif);
  font-size: 13px;
  font-weight: 700;
  color: var(--c-fg);
}

.cover-plate {
  display: flex;
  align-items: center;
  min-width: 0;
}

.cover-title {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 700;
  line-height: 1.32;
  color: var(--c-fg);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

.cover-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 10.5px;
  color: var(--c-sub);
}

.cover-origin {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 4 种题签构图 */
.cover.frame-1 .cover-plate {
  padding: 5px 8px;
  border: 1px solid var(--c-plate-border);
  border-radius: 4px;
  background: var(--c-plate);
}

.cover.frame-2 .cover-plate {
  padding-left: 8px;
  border-left: 2.5px solid var(--c-plate-border);
}

.cover.frame-3 .cover-plate {
  padding: 4px 0;
  border-top: 1px solid var(--c-plate-border);
  border-bottom: 1px solid var(--c-plate-border);
}

/* 元数据行、标题、摘要、标签与操作 */
.meta-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
  font-size: 11.5px;
}

.status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.35;
  background: var(--soft);
  color: var(--muted);
  white-space: nowrap;
}

.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
  flex: none;
}

.status-badge[data-status="completed"] {
  background: var(--ok-soft, #e3f1ea);
  color: var(--ok, #266b4e);
}

.status-badge[data-status="running"] {
  background: var(--soft);
  color: var(--accent);
}

.status-badge[data-status="running"] .status-dot {
  animation: pulse 1.1s ease-in-out infinite;
}

.status-badge[data-status="waiting_content"] {
  background: var(--warn-soft, #f5ebd8);
  color: var(--warn, #8c5a18);
}

.status-badge[data-status="failed"] {
  background: var(--danger-soft, #f7e4e1);
  color: var(--danger, #9e392d);
}

.status-badge[data-status="pending"] {
  background: var(--info-soft, #e4eef2);
  color: var(--info, #2d596b);
}

.status-badge[data-status="cancelled"] {
  background: var(--bg-subtle, var(--soft));
  color: var(--muted);
}

.meta-cat,
.meta-source {
  color: var(--muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 130px;
}

.meta-cat::after {
  content: "·";
  margin-left: 6px;
  opacity: 0.6;
}

.title-wrap {
  margin: 0;
  min-width: 0;
  font-size: 14.5px;
  line-height: 1.38;
}

.title-btn {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  width: 100%;
  min-height: 0;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  box-shadow: none;
  color: var(--ink);
  font-size: inherit;
  font-weight: 650;
  line-height: inherit;
  text-align: left;
  white-space: normal;
  word-break: break-word;
}

.title-btn:hover:not(:disabled) {
  background: transparent;
  color: var(--accent);
}

.title-btn:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.excerpt {
  margin: 0;
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1.5;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
  cursor: pointer;
}

.shelf.is-list .excerpt {
  -webkit-line-clamp: 1;
}

.excerpt.is-error {
  color: var(--danger, #9e392d);
  cursor: default;
}

.foot-row {
  margin-top: auto;
  padding-top: 4px;
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  min-width: 0;
  flex: 1;
}

.tag-placeholder {
  flex: 1;
}

.tag-chip {
  display: inline-block;
  min-height: 22px;
  max-width: 100%;
  padding: 2px 7px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--bg);
  color: var(--muted);
  font-size: 11px;
  font-weight: 500;
  line-height: 1.45;
  box-shadow: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: middle;
}

.tag-chip::before {
  content: "#";
  margin-right: 2px;
  color: var(--accent);
  opacity: 0.7;
}

.tag-chip:hover:not(:disabled) {
  background: var(--soft);
  border-color: var(--accent);
  color: var(--accent);
}

.edit-btn {
  min-height: 26px;
  padding: 3px 9px;
  flex: none;
  border: 1px solid var(--line);
  border-radius: var(--radius-xs, 6px);
  background: transparent;
  color: var(--muted);
  font-size: 12px;
  font-weight: 500;
  box-shadow: none;
}

.edit-btn:hover:not(:disabled) {
  background: var(--soft);
  border-color: var(--accent);
  color: var(--accent);
}

/* 空状态与骨架加载 */
.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: 44px 20px;
  border: 1px dashed var(--line);
  border-radius: var(--radius, 12px);
  background: var(--panel);
}

.empty-book {
  position: relative;
  width: 52px;
  height: 66px;
  margin-bottom: 12px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--soft);
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}

.empty-spine {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 7px;
  background: var(--line);
}

.empty-glyph {
  padding-left: 5px;
  font-family: var(--font-serif);
  font-size: 20px;
  font-weight: 700;
  color: var(--accent);
}

.empty-title {
  margin: 0 0 4px;
  font-size: 15px;
  font-weight: 600;
  color: var(--ink);
}

.empty-desc {
  margin: 0;
  max-width: 300px;
  font-size: 12.5px;
  color: var(--muted);
}

.empty-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 14px;
}

.empty-btn {
  min-height: 32px;
  padding: 6px 14px;
  font-size: 13px;
}

.skeleton-wrap {
  display: grid;
  gap: 12px;
}

.shelf.is-grid .skeleton-wrap {
  grid-template-columns: repeat(auto-fill, minmax(216px, 1fr));
}

.shelf.is-list .skeleton-wrap {
  grid-template-columns: minmax(0, 1fr);
}

.skeleton-item {
  border: 1px solid var(--line);
  border-radius: var(--radius, 12px);
  background: var(--panel);
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.shelf.is-list .skeleton-item {
  flex-direction: row;
  align-items: center;
  gap: 12px;
  padding: 10px 12px;
}

.sk-cover {
  background: var(--soft);
  animation: shimmer 1.4s ease-in-out infinite;
}

.shelf.is-grid .sk-cover {
  aspect-ratio: 16 / 10;
}

.shelf.is-list .sk-cover {
  width: 50px;
  height: 66px;
  border-radius: 7px;
  flex: none;
}

.sk-lines {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  flex: 1;
}

.shelf.is-list .sk-lines {
  padding: 0;
}

.sk-line {
  height: 11px;
  border-radius: 6px;
  background: var(--soft);
  animation: shimmer 1.4s ease-in-out infinite;
}

.sk-line.wide {
  width: 82%;
}

.sk-line.mid {
  width: 58%;
}

.sk-line.short {
  width: 34%;
}

@keyframes pulse {
  0%, 100% {
    opacity: 1;
    transform: scale(1);
  }
  50% {
    opacity: 0.4;
    transform: scale(0.8);
  }
}

@keyframes shimmer {
  0%, 100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}

/* 390px 及窄屏响应式优化 */
@media (max-width: 520px) {
  .shelf.is-grid .items-flow,
  .shelf.is-grid .skeleton-wrap {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
  }

  .shelf.is-grid .cover {
    aspect-ratio: 4 / 3;
  }

  .shelf.is-grid .cover-inner {
    padding: 8px 9px 8px 14px;
  }

  .shelf.is-grid .cover-title {
    font-size: 13px;
  }

  .shelf.is-grid .cover-kicker {
    max-width: 72px;
  }

  .shelf.is-grid .cover-seal {
    width: 21px;
    height: 21px;
    font-size: 11.5px;
  }

  .shelf.is-grid .book-body {
    padding: 8px 9px 9px;
    gap: 6px;
  }

  .shelf.is-grid .meta-source {
    display: none;
  }

  .shelf.is-grid .meta-cat::after {
    display: none;
  }

  .shelf.is-grid .title-wrap {
    font-size: 13.5px;
  }

  .shelf.is-grid .excerpt {
    font-size: 11.5px;
  }

  .shelf.is-grid .foot-row {
    flex-wrap: wrap;
    align-items: center;
  }

  .shelf.is-list .book-item {
    grid-template-columns: auto 42px minmax(0, 1fr);
    gap: 9px;
    padding: 9px 10px;
  }

  .shelf.is-list .cover {
    width: 42px;
    height: 56px;
  }

  .meta-cat,
  .meta-source {
    max-width: 92px;
  }
}
</style>
