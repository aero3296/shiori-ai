<script setup lang="ts">
import { computed } from "vue";
import { formatAnalysisProgress, formatCostNotice } from "./libraryActions";
import { labels, type Item } from "./types";

const props = defineProps<{
  item: Item & { body?: string };
  busy: boolean;
  cancelling?: boolean;
  provider?: string;
}>();
const emit = defineEmits<{
  (e: "analyze" | "download" | "cancel"): void;
  (e: "tag", tag: string): void;
}>();

const safeUrl = computed(() => {
  try {
    const u = new URL((props.item.url || "").trim());
    return u.protocol === "http:" || u.protocol === "https:" ? u.href : "";
  } catch {
    return "";
  }
});

const effectiveProgress = computed(() => props.item.progress ?? props.item.meta);

const canCancel = computed(
  () => props.item.status === "running" || props.item.status === "pending",
);

const progressText = computed(() =>
  formatAnalysisProgress(effectiveProgress.value, props.item.status),
);

const progressPercent = computed(() => {
  const p = effectiveProgress.value;
  if (!p) return 0;
  if (props.item.status === "completed") return 100;
  if (!p.total_chunks || p.total_chunks <= 0) return 0;
  if (p.stage === "reducing") return 92;
  const done = Math.min(p.completed_chunks ?? 0, p.total_chunks);
  return Math.max(4, Math.round((done / p.total_chunks) * 85));
});

const costNotice = computed(() =>
  formatCostNotice(
    effectiveProgress.value,
    props.provider,
    props.item.body ? Array.from(props.item.body.trim()).length : undefined,
  ),
);

const showRunningProgress = computed(
  () =>
    props.item.status === "running" ||
    (props.item.status === "pending" &&
      (effectiveProgress.value?.total_chunks ?? 0) > 1),
);

const hasPreservedResult = computed(
  () =>
    Boolean(props.item.error) &&
    (Boolean(props.item.summary?.trim()) ||
      Boolean(effectiveProgress.value?.partial)),
);

const actionLabel = computed(() =>
  props.item.status === "waiting_content"
    ? "重新同步"
    : props.busy
      ? "分析中…"
      : props.item.status === "failed" || props.item.status === "cancelled"
        ? "重试分析"
        : props.item.status === "completed"
          ? "重新分析"
          : "开始分析",
);
</script>

<template>
  <article class="pane" aria-label="阅读详情">
    <header class="head">
      <div class="meta">
        <span class="badge" :class="`st-${item.status}`">{{
          labels[item.status] ?? item.status
        }}</span>
        <span class="cat">{{ item.category || "未分类" }}</span>
      </div>
      <h1 class="title">{{ item.title || "未命名内容" }}</h1>
      <p class="source">
        <span class="k">来源</span>
        <a
          v-if="safeUrl"
          :href="safeUrl"
          target="_blank"
          rel="noopener noreferrer"
          >{{ item.url }}</a
        >
        <span v-else class="muted">{{
          item.url ? `${item.url}（非 http/https 链接）` : "暂无来源"
        }}</span>
      </p>
      <div class="actions">
        <button
          type="button"
          class="btn primary"
          :disabled="busy"
          @click="emit('analyze')"
        >
          {{ actionLabel }}
        </button>
        <button
          v-if="canCancel"
          type="button"
          class="btn danger-ghost"
          :disabled="cancelling"
          @click="emit('cancel')"
        >
          取消分析
        </button>
        <button class="btn ghost" @click="emit('download')">
          导出 Markdown
        </button>
      </div>
      <div
        v-if="showRunningProgress"
        class="progress-box"
        role="status"
        aria-live="polite"
      >
        <div class="progress-head">
          <strong>{{ progressText || "正在分析…" }}</strong>
          <span v-if="effectiveProgress?.total_chunks" class="progress-meta">
            {{ effectiveProgress.completed_chunks ?? 0 }}/{{ effectiveProgress.total_chunks }} 段
            <template v-if="effectiveProgress.calls_used || effectiveProgress.estimated_calls">
              · 已调用 {{ effectiveProgress.calls_used ?? 0 }} / 预计 {{ effectiveProgress.estimated_calls ?? effectiveProgress.total_chunks }} 次
            </template>
          </span>
        </div>
        <div
          v-if="(effectiveProgress?.total_chunks ?? 0) > 1"
          class="progress-track"
          role="progressbar"
          :aria-valuenow="progressPercent"
          aria-valuemin="0"
          aria-valuemax="100"
        >
          <div class="progress-fill" :style="{ width: `${progressPercent}%` }" />
        </div>
      </div>
      <p
        v-else-if="progressText && item.status === 'completed'"
        class="chunk-meta"
      >
        {{ progressText }}
      </p>
      <p
        v-if="costNotice"
        class="cost-note"
        :class="{ 'cost-warn': effectiveProgress?.over_limit }"
      >
        {{ costNotice }}
      </p>
    </header>
    <section v-if="item.error" class="err" role="alert">
      <strong>分析异常</strong>
      <p>{{ item.error }}</p>
      <p v-if="hasPreservedResult" class="err-sub">
        已保留已有有效结果，下方仍可查看；修复配置或精简后可随时重试。
      </p>
    </section>
    <section class="sec">
      <h2>内容摘要</h2>
      <p v-if="item.summary" class="summary">{{ item.summary }}</p>
      <p v-else class="empty">等待正文或分析结果。</p>
    </section>
    <section class="sec">
      <h2>核心要点</h2>
      <ul v-if="item.key_points?.length" class="points">
        <li v-for="(pt, i) in item.key_points" :key="i">{{ pt }}</li>
      </ul>
      <p v-else class="empty">暂无核心要点。</p>
    </section>
    <section class="sec">
      <h2>建议标签</h2>
      <div v-if="item.tags?.length" class="tags">
        <button
          @click="emit('tag', tag)"
          v-for="(tag, i) in item.tags"
          :key="`${tag}-${i}`"
          class="tag"
        >
          # {{ tag }}
        </button>
      </div>
      <p v-else class="empty">暂无建议标签。</p>
    </section>
  </article>
</template>

<style scoped>
.pane {
  --paper: var(--panel, #fcf9f2);
  --p-ink: var(--ink, #1e2a24);
  --sub: var(--muted, #616d66);
  --teal: var(--accent, #1f5440);
  --teal-h: var(--accent-hover, #174232);
  --teal-bg: var(--soft, #e6efe9);
  --p-line: var(--line, #dfd7c8);
  background: var(--paper);
  color: var(--p-ink);
  border: 1px solid var(--p-line);
  border-radius: var(--radius, 12px);
  padding: 24px 26px;
  box-shadow: var(--shadow-sm, 0 2px 8px rgba(28, 36, 31, 0.06));
  font-family: var(--font-sans, system-ui, sans-serif);
  line-height: 1.7;
  overflow-wrap: anywhere;
  max-width: 820px;
  margin: 0 auto;
  box-sizing: border-box;
}
.head {
  padding-bottom: 18px;
  border-bottom: 1px solid var(--p-line);
}
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}
.badge,
.cat {
  font-size: 12px;
  font-weight: 600;
  padding: 3px 10px;
  border-radius: 999px;
  letter-spacing: 0.02em;
}
.badge {
  background: var(--bg-subtle, #ede6d8);
  color: var(--sub);
}
.st-completed {
  background: var(--ok-soft, #e3f1ea);
  color: var(--ok, #266b4e);
}
.st-running {
  background: var(--info-soft, #e4eef2);
  color: var(--info, #2d596b);
}
.st-pending,
.st-waiting_content {
  background: var(--warn-soft, #f5ebd8);
  color: var(--warn, #8c5a18);
}
.st-failed {
  background: var(--danger-soft, #f7e4e1);
  color: var(--danger, #9e392d);
}
.st-cancelled {
  background: var(--bg-subtle, #ede6d8);
  color: var(--sub);
}
.cat {
  background: var(--teal-bg);
  color: var(--teal);
  border: 1px solid var(--p-line);
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.title {
  margin: 0 0 10px;
  font-family: var(--font-serif, serif);
  font-size: clamp(1.25rem, 2.2vw, 1.6rem);
  line-height: 1.38;
  letter-spacing: -0.01em;
}
.source {
  margin: 0 0 16px;
  font-size: 13px;
  color: var(--sub);
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  word-break: break-all;
}
.source .k {
  font-weight: 600;
  color: var(--p-ink);
  flex-shrink: 0;
}
.source a {
  color: var(--teal);
  text-decoration: none;
  border-bottom: 1px solid transparent;
}
.source a:hover {
  border-bottom-color: var(--teal);
}
.muted,
.empty {
  color: var(--sub);
  font-size: 14px;
  margin: 0;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}
.btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-sizing: border-box;
  height: 38px;
  padding: 0 14px;
  border-radius: var(--radius-sm, 8px);
  font-size: 13.5px;
  font-weight: 600;
  cursor: pointer;
  text-decoration: none;
  transition:
    background 0.16s,
    border-color 0.16s,
    opacity 0.16s;
}
.primary {
  background: var(--teal);
  color: var(--on-accent, #faf7f0);
  border: 1px solid var(--teal);
}
.primary:hover:not(:disabled) {
  background: var(--teal-h);
  border-color: var(--teal-h);
}
.primary:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.ghost {
  background: var(--paper);
  color: var(--teal);
  border: 1px solid var(--p-line);
}
.ghost:hover {
  background: var(--teal-bg);
  border-color: var(--teal);
}
.danger-ghost {
  background: var(--paper);
  color: var(--danger, #9e392d);
  border: 1px solid var(--danger, #9e392d);
}
.danger-ghost:hover:not(:disabled) {
  background: var(--danger-soft, #f7e4e1);
}
.danger-ghost:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.progress-box {
  margin-top: 12px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--info-soft, #e4eef2);
  border: 1px solid var(--p-line);
  color: var(--info, #2d596b);
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.progress-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 12.5px;
}
.progress-meta {
  font-size: 12px;
  color: var(--sub);
}
.progress-track {
  width: 100%;
  height: 6px;
  border-radius: 999px;
  background: var(--paper);
  overflow: hidden;
  border: 1px solid var(--p-line);
}
.progress-fill {
  height: 100%;
  background: var(--teal);
  border-radius: 999px;
  transition: width 0.25s ease;
}
.chunk-meta {
  margin: 12px 0 0;
  padding: 6px 10px;
  border-radius: 8px;
  background: var(--teal-bg);
  color: var(--teal);
  font-size: 12.5px;
  font-weight: 500;
}
.cost-note {
  margin: 10px 0 0;
  padding: 8px 11px;
  border-radius: 8px;
  background: var(--bg, #f4efe5);
  border: 1px solid var(--p-line);
  color: var(--sub);
  font-size: 12px;
  line-height: 1.55;
}
.cost-warn {
  background: var(--warn-soft, #f5ebd8);
  color: var(--warn, #8c5a18);
  border-color: var(--warn, #8c5a18);
}
.err-sub {
  margin-top: 6px !important;
  font-size: 12.5px;
  opacity: 0.9;
}
.err {
  margin-top: 16px;
  padding: 12px 14px;
  border-radius: 10px;
  background: var(--danger-soft, #f7e4e1);
  border: 1px solid var(--danger, #9e392d);
  color: var(--danger, #9e392d);
  font-size: 13.5px;
}
.err strong {
  display: block;
  margin-bottom: 4px;
}
.err p {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
}
.sec {
  margin-top: 20px;
}
.sec h2 {
  margin: 0 0 10px;
  font-size: 13.5px;
  font-weight: 700;
  color: var(--teal);
  letter-spacing: 0.04em;
  display: flex;
  align-items: center;
  gap: 8px;
}
.sec h2::before {
  content: "";
  width: 3px;
  height: 14px;
  border-radius: 2px;
  background: var(--teal);
}
.summary {
  margin: 0;
  font-size: 14.5px;
  line-height: 1.85;
  white-space: pre-line;
}
.points {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 8px;
}
.points li {
  position: relative;
  padding: 10px 14px 10px 26px;
  background: var(--bg, #f4efe5);
  border: 1px solid var(--p-line);
  border-radius: 8px;
  font-size: 14px;
}
.points li::before {
  content: "";
  position: absolute;
  left: 12px;
  top: 19px;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--teal);
}
.tags {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.tag {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  color: var(--teal);
  background: var(--teal-bg);
  border: 1px solid var(--p-line);
  padding: 4px 11px;
  border-radius: 999px;
  min-height: 28px;
}
@media (max-width: 640px) {
  .pane {
    padding: 16px 14px;
    border-radius: 10px;
  }
  .actions {
    flex-direction: column;
  }
  .btn {
    width: 100%;
  }
}
</style>
