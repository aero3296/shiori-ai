<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { Draft, Settings } from './contracts'

const props = defineProps<{
  settings: Settings
  busy: boolean
  error: string
  notice?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'save', d: Draft): void
  (e: 'test', d: Draft, target: 'shiori' | 'model'): void
}>()

const dialogRef = ref<HTMLDialogElement | null>(null)
const closeBtnRef = ref<HTMLButtonElement | null>(null)
const compatibleCheckRef = ref<HTMLInputElement | null>(null)
const remoteCheckRef = ref<HTMLInputElement | null>(null)
const sourceInputRef = ref<HTMLInputElement | null>(null)
const endpointInputRef = ref<HTMLInputElement | null>(null)

const showAccess = ref(false)
const showKey = ref(false)
const localError = ref('')
const pendingAction = ref<'save' | 'shiori' | 'model' | null>(null)

function makeDraft(s: Settings): Draft {
  return {
    source: s.source,
    provider: s.provider,
    endpoint: s.endpoint,
    model: s.model,
    has_access: s.has_access,
    has_key: s.has_key,
    allow_remote: s.allow_remote,
    allow_compatible: s.allow_compatible,
    demo: s.demo,
    access: '',
    key: '',
  }
}

const form = reactive<Draft>(makeDraft(props.settings))

watch(
  () => props.settings,
  (next) => {
    Object.assign(form, makeDraft(next))
    localError.value = ''
    showAccess.value = false
    showKey.value = false
  },
  { deep: true },
)

watch(
  () => props.busy,
  (isBusy) => {
    if (!isBusy) {
      pendingAction.value = null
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

const isDemo = computed(() => props.settings.demo)
const isLockedAll = computed(() => isDemo.value || props.busy)
const isSourceBound = computed(() => props.settings.source.trim().length > 0)
const isOffline = computed(() => form.provider === 'offline' || form.provider === 'demo')
const isCompatible = computed(() => form.provider === 'compatible')
const needsCompatibleFlag = computed(() => isCompatible.value && !form.allow_compatible)

const effectiveSource = computed(() =>
  isSourceBound.value ? props.settings.source.trim() : form.source.trim(),
)
const sourceSameAsSaved = computed(
  () => effectiveSource.value === props.settings.source.trim(),
)
const endpointSameAsSaved = computed(
  () => form.endpoint.trim() === props.settings.endpoint.trim(),
)

const displayError = computed(() => localError.value || props.error)

type UrlCheck =
  | { state: 'empty' }
  | { state: 'invalid'; message: string }
  | { state: 'local' }
  | { state: 'remote-http'; message: string }
  | { state: 'remote-https-blocked'; message: string }
  | { state: 'remote-https-ok' }

function isLocalHost(hostname: string): boolean {
  const host = hostname.toLowerCase()
  return (
    host === 'localhost' ||
    host === '::1' ||
    host === '[::1]' ||
    host.endsWith('.localhost') ||
    /^127(?:\.\d{1,3}){3}$/.test(host)
  )
}

function inspectUrl(raw: string, label: string): UrlCheck {
  const trimmed = raw.trim()
  if (!trimmed) return { state: 'empty' }
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return {
      state: 'invalid',
      message: `${label}格式无效，请输入完整的 http:// 或 https:// 地址。`,
    }
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return {
      state: 'invalid',
      message: `${label}仅支持 http:// 或 https:// 协议。`,
    }
  }
  if (isLocalHost(parsed.hostname)) {
    return { state: 'local' }
  }
  if (parsed.protocol !== 'https:') {
    return {
      state: 'remote-http',
      message: `${label}为远端地址时必须使用 HTTPS 协议（https://）。`,
    }
  }
  if (!form.allow_remote) {
    return {
      state: 'remote-https-blocked',
      message: `${label}为远端 HTTPS 地址，需同时勾选「允许远端 HTTPS 连接」。`,
    }
  }
  return { state: 'remote-https-ok' }
}

const sourceCheck = computed(() => inspectUrl(effectiveSource.value, 'Shiori 地址'))
const endpointCheck = computed(() =>
  isOffline.value ? ({ state: 'empty' } as UrlCheck) : inspectUrl(form.endpoint, '模型接口地址'),
)

const sourceUrlError = computed(() =>
  'message' in sourceCheck.value ? sourceCheck.value.message : '',
)
const endpointUrlError = computed(() =>
  'message' in endpointCheck.value ? endpointCheck.value.message : '',
)

const remoteBlocked = computed(
  () =>
    sourceCheck.value.state === 'remote-https-blocked' ||
    endpointCheck.value.state === 'remote-https-blocked',
)

const canTestShiori = computed(
  () => !isLockedAll.value && effectiveSource.value.length > 0,
)
const canTestModel = computed(
  () => !isLockedAll.value && !isOffline.value,
)

function buildDraft(): Draft {
  return {
    source: effectiveSource.value,
    provider: form.provider,
    endpoint: form.endpoint.trim(),
    model: form.model.trim(),
    has_access: props.settings.has_access,
    has_key: props.settings.has_key,
    allow_remote: form.allow_remote,
    allow_compatible: form.allow_compatible,
    demo: props.settings.demo,
    access: form.access.trim(),
    key: form.key.trim(),
  }
}

function clearLocalError() {
  if (localError.value) localError.value = ''
}

function failValidation(message: string, target?: HTMLInputElement | null): false {
  localError.value = message
  target?.focus()
  return false
}

function validateShiori(requireSource: boolean): boolean {
  if (requireSource && !effectiveSource.value) {
    return failValidation('请先填写 Shiori 服务地址后再测试连接。', sourceInputRef.value)
  }
  const check = sourceCheck.value
  if (check.state === 'invalid' || check.state === 'remote-http') {
    return failValidation(check.message, sourceInputRef.value)
  }
  if (check.state === 'remote-https-blocked') {
    return failValidation(check.message, remoteCheckRef.value)
  }
  return true
}

function validateModel(requireEndpoint: boolean): boolean {
  if (isOffline.value) return true
  if (needsCompatibleFlag.value) {
    return failValidation(
      '使用 OpenAI 兼容接口前，必须勾选「显式启用兼容接口」。',
      compatibleCheckRef.value,
    )
  }
  if ((requireEndpoint || isCompatible.value) && !form.endpoint.trim()) {
    return failValidation('请填写模型接口地址。', endpointInputRef.value)
  }
  const check = endpointCheck.value
  if (check.state === 'invalid' || check.state === 'remote-http') {
    return failValidation(check.message, endpointInputRef.value)
  }
  if (check.state === 'remote-https-blocked') {
    return failValidation(check.message, remoteCheckRef.value)
  }
  return true
}

function handleSave() {
  if (isLockedAll.value) return
  clearLocalError()
  if (!validateShiori(false)) return
  if (!validateModel(false)) return
  pendingAction.value = 'save'
  emit('save', buildDraft())
}

function handleTest(target: 'shiori' | 'model') {
  if (isLockedAll.value) return
  clearLocalError()
  if (target === 'shiori') {
    if (!validateShiori(true)) return
  } else {
    if (isOffline.value) return
    if (!validateModel(true)) return
  }
  pendingAction.value = target
  emit('test', buildDraft(), target)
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

onMounted(() => {
  const el = dialogRef.value
  if (el && typeof el.showModal === 'function' && !el.open) {
    el.showModal()
  }
  void nextTick(() => {
    closeBtnRef.value?.focus()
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
    aria-labelledby="settings-title"
    aria-describedby="settings-runtime-note"
    @cancel.prevent="handleClose"
    @click="handleBackdropClick"
  >
    <form class="panel" novalidate @submit.prevent="handleSave">
      <header class="header">
        <div class="title-group">
          <h2 id="settings-title" class="title">拾页设置</h2>
          <span v-if="isDemo" class="badge badge-warn">演示只读</span>
          <span v-else class="badge badge-soft">运行时生效</span>
        </div>
        <button
          ref="closeBtnRef"
          type="button"
          class="icon-btn"
          aria-label="关闭设置"
          :disabled="busy"
          @click="handleClose"
        >
          ×
        </button>
      </header>

      <div class="body">
        <p id="settings-runtime-note" class="notice notice-info">
          设置仅保存在当前运行时内存中，服务重启后将重置为默认配置。密钥与访问凭证留空时仅在原地址不变的前提下保留。
        </p>

        <p v-if="isDemo" class="notice notice-warn" role="status">
          当前为演示模式（demo），所有配置均为只读，不可修改、保存或测试连接。
        </p>

        <p v-if="displayError" class="notice notice-error" role="alert">
          {{ displayError }}
        </p>

        <p v-else-if="notice" class="notice notice-ok" role="status">
          {{ notice }}
        </p>

        <section class="section" aria-labelledby="shiori-heading">
          <div class="section-head">
            <div>
              <h3 id="shiori-heading" class="section-title">Shiori 书签源</h3>
              <p class="section-sub">可选配置；一旦绑定来源地址并保存后，不可更换来源。</p>
            </div>
            <button
              type="button"
              class="btn btn-ghost btn-sm"
              :disabled="!canTestShiori"
              @click="handleTest('shiori')"
            >
              {{ busy && pendingAction === 'shiori' ? '测试中…' : '测试 Shiori' }}
            </button>
          </div>

          <div class="field">
            <div class="label-row">
              <label for="sp-source" class="label">服务地址</label>
              <span v-if="isSourceBound" class="pill pill-lock">已绑定 · 不可换源</span>
              <span v-else class="pill">可选</span>
            </div>
            <input
              id="sp-source"
              ref="sourceInputRef"
              v-model="form.source"
              type="url"
              class="input"
              inputmode="url"
              autocomplete="url"
              placeholder="留空仅用本地书签，如 http://127.0.0.1:8080"
              :readonly="isSourceBound"
              :disabled="isLockedAll || isSourceBound"
              @input="clearLocalError"
            />
            <p v-if="sourceUrlError" class="hint hint-warn">
              {{ sourceUrlError }}
            </p>
            <p v-else-if="isSourceBound" class="hint">
              当前已绑定固定来源地址，如需切换来源请重启或重新部署实例。
            </p>
            <p v-else class="hint">
              本地地址可用 http://；远端地址须使用 https:// 并勾选下方「允许远端 HTTPS 连接」。
            </p>
          </div>

          <div class="field">
            <div class="label-row">
              <label for="sp-access" class="label">访问凭证 / 密钥</label>
              <span v-if="settings.has_access && sourceSameAsSaved" class="pill pill-ok">
                已保存 · 同地址留空保留
              </span>
              <span v-else-if="settings.has_access && !sourceSameAsSaved" class="pill pill-warn">
                地址已变 · 需重填
              </span>
            </div>
            <div class="secret-wrap">
              <input
                id="sp-access"
                v-model="form.access"
                :type="showAccess ? 'text' : 'password'"
                class="input input-secret"
                autocomplete="off"
                spellcheck="false"
                :placeholder="
                  settings.has_access && sourceSameAsSaved
                    ? '留空保留已保存的访问凭证'
                    : '输入 Shiori 访问凭证或密钥（可选）'
                "
                :disabled="isLockedAll"
                @input="clearLocalError"
              />
              <button
                type="button"
                class="secret-toggle"
                :aria-label="showAccess ? '隐藏 Shiori 凭证' : '显示 Shiori 凭证'"
                :disabled="isLockedAll"
                @click="showAccess = !showAccess"
              >
                {{ showAccess ? '隐藏' : '显示' }}
              </button>
            </div>
            <p v-if="settings.has_access && !sourceSameAsSaved" class="hint hint-warn">
              来源地址与已保存配置不同，留空不会沿用旧凭证，请重新填写。
            </p>
            <p v-else class="hint">
              留空仅在服务地址不变时保留现有凭证；修改地址后需重新输入。
            </p>
          </div>
        </section>

        <section class="section" aria-labelledby="model-heading">
          <div class="section-head">
            <div>
              <h3 id="model-heading" class="section-title">摘要与分析引擎</h3>
              <p class="section-sub">支持离线内置提取、Ollama 或显式启用的 OpenAI 兼容接口。</p>
            </div>
            <button
              type="button"
              class="btn btn-ghost btn-sm"
              :disabled="!canTestModel"
              @click="handleTest('model')"
            >
              {{ busy && pendingAction === 'model' ? '测试中…' : '测试模型' }}
            </button>
          </div>

          <fieldset class="provider-group" :disabled="isLockedAll">
            <legend class="sr-only">选择分析提供方</legend>
            <label class="provider-card" :class="{ active: form.provider === 'offline' }">
              <input
                v-model="form.provider"
                type="radio"
                name="sp-provider"
                value="offline"
                class="sr-only"
                @change="clearLocalError"
              />
              <span class="provider-name">离线内置</span>
              <span class="provider-desc">内置提取，免外部模型</span>
            </label>

            <label class="provider-card" :class="{ active: form.provider === 'ollama' }">
              <input
                v-model="form.provider"
                type="radio"
                name="sp-provider"
                value="ollama"
                class="sr-only"
                @change="clearLocalError"
              />
              <span class="provider-name">Ollama</span>
              <span class="provider-desc">本地或远端 Ollama</span>
            </label>

            <label class="provider-card" :class="{ active: form.provider === 'compatible' }">
              <input
                v-model="form.provider"
                type="radio"
                name="sp-provider"
                value="compatible"
                class="sr-only"
                @change="clearLocalError"
              />
              <span class="provider-name">兼容接口</span>
              <span class="provider-desc">需显式勾选启用</span>
            </label>
          </fieldset>

          <p v-if="isOffline" class="offline-box">
            <strong>离线内置提取模式：</strong>使用内置规则与正文提取，不向外部模型发送请求，也无需配置接口地址、模型名称或密钥。
          </p>

          <template v-else>
            <div class="grid-2">
              <div class="field">
                <label for="sp-endpoint" class="label">
                  接口地址<span v-if="isCompatible" class="req">*</span>
                </label>
                <input
                  id="sp-endpoint"
                  ref="endpointInputRef"
                  v-model="form.endpoint"
                  type="url"
                  class="input"
                  inputmode="url"
                  autocomplete="url"
                  :placeholder="
                    isCompatible
                      ? 'https://api.example.com/v1'
                      : 'http://127.0.0.1:11434'
                  "
                  :disabled="isLockedAll"
                  @input="clearLocalError"
                />
              </div>

              <div class="field">
                <label for="sp-model" class="label">模型名称</label>
                <input
                  id="sp-model"
                  v-model="form.model"
                  type="text"
                  class="input"
                  autocomplete="off"
                  spellcheck="false"
                  :placeholder="isCompatible ? '如 gpt-4o-mini' : '如 qwen2.5:7b'"
                  :disabled="isLockedAll"
                  @input="clearLocalError"
                />
              </div>
            </div>

            <p v-if="endpointUrlError" class="hint hint-warn">
              {{ endpointUrlError }}
            </p>

            <div class="field">
              <div class="label-row">
                <label for="sp-key" class="label">API 密钥</label>
                <span v-if="settings.has_key && endpointSameAsSaved" class="pill pill-ok">
                  已保存 · 同地址留空保留
                </span>
                <span v-else-if="settings.has_key && !endpointSameAsSaved" class="pill pill-warn">
                  地址已变 · 需重填
                </span>
              </div>
              <div class="secret-wrap">
                <input
                  id="sp-key"
                  v-model="form.key"
                  :type="showKey ? 'text' : 'password'"
                  class="input input-secret"
                  autocomplete="off"
                  spellcheck="false"
                  :placeholder="
                    settings.has_key && endpointSameAsSaved
                      ? '留空保留已保存的 API 密钥'
                      : '输入模型 API 密钥（如需要）'
                  "
                  :disabled="isLockedAll"
                  @input="clearLocalError"
                />
                <button
                  type="button"
                  class="secret-toggle"
                  :aria-label="showKey ? '隐藏 API 密钥' : '显示 API 密钥'"
                  :disabled="isLockedAll"
                  @click="showKey = !showKey"
                >
                  {{ showKey ? '隐藏' : '显示' }}
                </button>
              </div>
              <p v-if="settings.has_key && !endpointSameAsSaved" class="hint hint-warn">
                接口地址已更改，留空不会沿用旧密钥，请重新填写新地址对应的密钥。
              </p>
              <p v-else class="hint">
                密钥留空仅在接口地址不变时保留；更换接口地址后需重新输入。
              </p>
            </div>
            <p class="notice notice-info">
              长文调用说明：正文 ≤12,000 字符保持单次调用；超过 12,000 字符将自动分段提取并汇总（单篇上限 24 段 / 32 次调用，支持随时取消），使用按量计费接口（如 DeepSeek 等兼容接口）时会按实际分段与汇总次数计费。
            </p>
          </template>
        </section>

        <section class="section" aria-labelledby="policy-heading">
          <h3 id="policy-heading" class="section-title">安全与连接开关</h3>

          <label class="toggle-row" :class="{ 'toggle-warn': needsCompatibleFlag }">
            <input
              ref="compatibleCheckRef"
              v-model="form.allow_compatible"
              type="checkbox"
              class="checkbox"
              :disabled="isLockedAll"
              @change="clearLocalError"
            />
            <span class="toggle-copy">
              <span class="toggle-title">显式启用兼容接口</span>
              <span class="toggle-desc">
                使用 OpenAI 兼容模式需同时选择上方「兼容接口」并勾选此项。
              </span>
            </span>
          </label>

          <label class="toggle-row" :class="{ 'toggle-warn': remoteBlocked }">
            <input
              ref="remoteCheckRef"
              v-model="form.allow_remote"
              type="checkbox"
              class="checkbox"
              :disabled="isLockedAll"
              @change="clearLocalError"
            />
            <span class="toggle-copy">
              <span class="toggle-title">允许远端 HTTPS 连接</span>
              <span class="toggle-desc">
                连接非本机 Shiori 或模型接口时，必须使用 https:// 地址并勾选此项。
              </span>
            </span>
          </label>
        </section>
      </div>

      <footer class="footer">
        <button
          type="button"
          class="btn btn-ghost"
          :disabled="busy"
          @click="handleClose"
        >
          {{ isDemo ? '关闭' : '取消' }}
        </button>
        <button
          type="submit"
          class="btn btn-primary"
          :disabled="isLockedAll"
        >
          {{ busy && pendingAction === 'save' ? '保存中…' : '保存设置' }}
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
  --d-warn-bg: #fdf6e7;
  --d-warn-ink: #8a5600;
  --d-warn-line: #ebd29f;
  --d-ok-bg: #eaf6ef;
  --d-ok-ink: #1e6a45;
  --d-shadow: 0 20px 48px rgba(15, 23, 20, 0.22);

  box-sizing: border-box;
  margin: auto;
  padding: 0;
  width: min(560px, calc(100vw - 24px));
  max-height: min(88dvh, 780px);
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
  --d-warn-bg: rgba(214, 152, 34, 0.16);
  --d-warn-ink: #f6ce7a;
  --d-warn-line: rgba(232, 179, 74, 0.38);
  --d-ok-bg: rgba(46, 156, 102, 0.18);
  --d-ok-ink: #8ee0b5;
  --d-shadow: 0 22px 54px rgba(0, 0, 0, 0.56);
}

.panel {
  display: flex;
  flex-direction: column;
  max-height: min(88dvh, 780px);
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
  letter-spacing: 0.01em;
}

.badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

.badge-soft {
  background: var(--d-soft);
  color: var(--d-accent);
}

.badge-warn {
  background: var(--d-warn-bg);
  color: var(--d-warn-ink);
  border: 1px solid var(--d-warn-line);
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
  gap: 14px;
}

.notice {
  margin: 0;
  padding: 9px 12px;
  border-radius: 10px;
  font-size: 12.5px;
  line-height: 1.5;
  border: 1px solid transparent;
}

.notice-info {
  background: var(--d-soft);
  color: var(--d-ink);
  border-color: var(--d-line);
}

.notice-warn {
  background: var(--d-warn-bg);
  color: var(--d-warn-ink);
  border-color: var(--d-warn-line);
}

.notice-error {
  background: var(--d-err-bg);
  color: var(--d-err-ink);
  border-color: var(--d-err-line);
  font-weight: 500;
}

.notice-ok {
  background: var(--d-ok-bg);
  color: var(--d-ok-ink);
  border-color: var(--d-line);
  font-weight: 500;
}

.section {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--d-line);
  border-radius: 12px;
  background: var(--d-surface);
}

.section-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.section-title {
  margin: 0;
  font-size: 13.5px;
  font-weight: 650;
  line-height: 1.35;
}

.section-sub {
  margin: 2px 0 0;
  font-size: 12px;
  line-height: 1.45;
  color: var(--d-muted);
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
  background: var(--d-bg);
  color: var(--d-muted);
  border: 1px solid var(--d-line);
}

.pill-lock {
  color: var(--d-accent);
  background: var(--d-soft);
  border-color: transparent;
}

.pill-ok {
  background: var(--d-ok-bg);
  color: var(--d-ok-ink);
  border-color: transparent;
}

.pill-warn {
  background: var(--d-warn-bg);
  color: var(--d-warn-ink);
  border-color: var(--d-warn-line);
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
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.input::placeholder {
  color: var(--d-muted);
  opacity: 0.78;
}

.input:disabled,
.input:read-only {
  opacity: 0.76;
  cursor: not-allowed;
}

.secret-wrap {
  position: relative;
  display: flex;
  align-items: center;
}

.input-secret {
  padding-right: 54px;
}

.secret-toggle {
  position: absolute;
  right: 4px;
  height: 28px;
  padding: 0 9px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--d-muted);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.secret-toggle:hover:not(:disabled) {
  background: var(--d-soft);
  color: var(--d-ink);
}

.hint {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--d-muted);
}

.hint-warn {
  color: var(--d-warn-ink);
  font-weight: 500;
}

.provider-group {
  margin: 0;
  padding: 0;
  border: 0;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}

.provider-card {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 9px 10px;
  border: 1px solid var(--d-line);
  border-radius: 10px;
  background: var(--d-bg);
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.provider-card.active {
  border-color: var(--d-accent);
  background: var(--d-soft);
}

.provider-card:has(input:focus-visible) {
  outline: 2px solid var(--d-accent);
  outline-offset: 2px;
}

.provider-card:has(input:disabled) {
  opacity: 0.68;
  cursor: not-allowed;
}

.provider-name {
  font-size: 13px;
  font-weight: 650;
  color: var(--d-ink);
}

.provider-desc {
  font-size: 11px;
  line-height: 1.35;
  color: var(--d-muted);
}

.offline-box {
  margin: 0;
  padding: 9px 11px;
  border-radius: 9px;
  background: var(--d-bg);
  border: 1px dashed var(--d-line);
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--d-ink);
}

.grid-2 {
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
  gap: 10px;
}

.toggle-row {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 9px 10px;
  border: 1px solid var(--d-line);
  border-radius: 10px;
  background: var(--d-bg);
  cursor: pointer;
}

.toggle-row.toggle-warn {
  border-color: var(--d-warn-line);
  background: var(--d-warn-bg);
}

.toggle-row:has(input:disabled) {
  opacity: 0.72;
  cursor: not-allowed;
}

.checkbox {
  margin: 2px 0 0;
  width: 16px;
  height: 16px;
  accent-color: var(--d-accent);
  flex-shrink: 0;
  cursor: inherit;
}

.toggle-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.toggle-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--d-ink);
}

.toggle-desc {
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--d-muted);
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
  transition: opacity 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
}

.btn-sm {
  height: 30px;
  padding: 0 10px;
  font-size: 12px;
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
.secret-toggle:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.input:focus-visible,
.btn:focus-visible,
.icon-btn:focus-visible,
.secret-toggle:focus-visible,
.checkbox:focus-visible {
  outline: 2px solid var(--d-accent);
  outline-offset: 2px;
}

.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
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
    gap: 12px;
  }

  .section {
    padding: 11px 12px;
  }

  .section-head {
    flex-direction: column;
    align-items: stretch;
  }

  .section-head .btn-sm {
    align-self: flex-start;
  }

  .provider-group,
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
  .provider-card,
  .btn {
    transition: none;
  }
}
</style>
