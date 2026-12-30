<script setup lang="ts">
import { computed, ref } from 'vue'

const props = defineProps<{
  categories: string[]
  category: string
}>()

const emit = defineEmits<{
  (e: 'select', name: string): void
}>()

const navRef = ref<HTMLElement | null>(null)

const normalizedCategories = computed<string[]>(() => {
  const seen = new Set<string>()
  const list: string[] = []
  for (const raw of props.categories) {
    const trimmed = raw.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    list.push(raw)
  }
  return list
})

function isActive(name: string): boolean {
  return props.category === name
}

function choose(name: string): void {
  emit('select', name)
}

function onKeydown(event: KeyboardEvent): void {
  const key = event.key
  if (key !== 'ArrowDown' && key !== 'ArrowUp' && key !== 'Home' && key !== 'End') {
    return
  }
  const root = navRef.value
  if (!root) return
  const buttons = Array.from(root.querySelectorAll<HTMLButtonElement>('button[data-cat-item]'))
  if (buttons.length === 0) return

  const currentIndex = buttons.findIndex((btn) => btn === document.activeElement)
  let nextIndex = 0
  if (key === 'ArrowDown') {
    nextIndex = currentIndex >= 0 ? (currentIndex + 1) % buttons.length : 0
  } else if (key === 'ArrowUp') {
    nextIndex = currentIndex > 0 ? currentIndex - 1 : buttons.length - 1
  } else if (key === 'Home') {
    nextIndex = 0
  } else if (key === 'End') {
    nextIndex = buttons.length - 1
  }

  event.preventDefault()
  buttons[nextIndex]?.focus()
}
</script>

<template>
  <nav ref="navRef" class="cat-nav" aria-label="分类导航" @keydown="onKeydown">
    <div class="cat-head">
      <span class="cat-title">分类</span>
      <span v-if="normalizedCategories.length > 0" class="cat-count" aria-hidden="true">
        {{ normalizedCategories.length }}
      </span>
    </div>

    <ul class="cat-list" role="list">
      <li class="cat-row">
        <button
          type="button"
          data-cat-item
          class="cat-btn"
          :class="{ active: isActive('') }"
          :aria-current="isActive('') ? 'page' : undefined"
          @click="choose('')"
        >
          <span class="cat-mark all-mark" aria-hidden="true" />
          <span class="cat-label">全部</span>
        </button>
      </li>

      <li v-for="name in normalizedCategories" :key="name" class="cat-row">
        <button
          type="button"
          data-cat-item
          class="cat-btn"
          :class="{ active: isActive(name) }"
          :aria-current="isActive(name) ? 'page' : undefined"
          :title="name"
          @click="choose(name)"
        >
          <span class="cat-mark" aria-hidden="true" />
          <span class="cat-label">{{ name }}</span>
        </button>
      </li>
    </ul>

    <p v-if="normalizedCategories.length === 0" class="cat-empty">暂无分类</p>
  </nav>
</template>

<style scoped>
.cat-nav {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.cat-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 2px 8px;
}

.cat-title {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.08em;
  color: var(--muted);
}

.cat-count {
  min-width: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--soft);
  color: var(--accent);
  font-size: 11px;
  font-weight: 600;
  line-height: 18px;
  text-align: center;
}

.cat-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.cat-row {
  min-width: 0;
}

.cat-btn {
  position: relative;
  width: 100%;
  min-height: 32px;
  padding: 6px 10px 6px 12px;
  justify-content: flex-start;
  gap: 8px;
  border: 1px solid transparent;
  border-radius: var(--radius-sm, 8px);
  background: transparent;
  color: var(--ink);
  font-size: 13px;
  font-weight: 450;
  text-align: left;
  box-shadow: none;
  white-space: nowrap;
  overflow: hidden;
}

.cat-btn::before {
  content: "";
  position: absolute;
  left: 3px;
  top: 7px;
  bottom: 7px;
  width: 3px;
  border-radius: 99px;
  background: var(--accent);
  opacity: 0;
  transform: scaleY(0.45);
  transition: opacity 0.15s ease, transform 0.15s ease;
}

.cat-btn:hover:not(:disabled) {
  background: var(--soft);
  border-color: transparent;
  color: var(--ink);
}

.cat-btn.active {
  background: var(--soft);
  border-color: var(--line);
  color: var(--accent);
  font-weight: 600;
}

.cat-btn.active::before {
  opacity: 1;
  transform: scaleY(1);
}

.cat-btn:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -1px;
}

.cat-mark {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  flex: none;
  border: 1.5px solid var(--muted);
  opacity: 0.65;
  transition: background-color 0.15s ease, border-color 0.15s ease, opacity 0.15s ease;
}

.cat-mark.all-mark {
  width: 7px;
  height: 7px;
  border-radius: 2px;
}

.cat-btn.active .cat-mark {
  background: var(--accent);
  border-color: var(--accent);
  opacity: 1;
}

.cat-label {
  min-width: 0;
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cat-empty {
  margin: 2px 8px 0;
  font-size: 12px;
  color: var(--muted);
}

@media (max-width: 480px) {
  .cat-btn {
    min-height: 36px;
    font-size: 13.5px;
  }
}
</style>
