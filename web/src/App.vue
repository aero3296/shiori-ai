<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import BatchBar from "./BatchBar.vue";
import BookEditor from "./BookEditor.vue";
import BookShelf from "./BookShelf.vue";
import CategoryNav from "./CategoryNav.vue";
import Insight from "./Insight.vue";
import Organizer from "./Organizer.vue";
import Reader from "./Reader.vue";
import SettingsPanel from "./SettingsPanel.vue";
import type { Action, Book, Draft, DuplicateInfo, Edit, Folder, Settings } from "./contracts";
import { buildBatchExportIds } from "./batch";
import { formatExportSummary, humanizeError, resolveShortcut, togglePage } from "./libraryActions";
import { labels, type Status } from "./types";

type Stats = Record<Status, number> & {
  total: number;
  syncing: boolean;
  last_sync_at: string;
  last_sync_error: string;
  demo: boolean;
};

type Catalog = {
  folders: Folder[];
  tags: string[];
  categories: string[];
};

type ConfirmRequest = {
  title: string;
  message: string;
  confirmLabel: string;
  danger: boolean;
  run: () => Promise<void>;
};

const THEME_KEY = "shuye.theme";
const VIEW_KEY = "shuye.view.grid";
const PAGE_LIMIT = 20;

const stats = ref<Stats | null>(null);
const catalog = ref<Catalog>({ folders: [], tags: [], categories: [] });
const settings = ref<Settings | null>(null);
const list = ref<Book[]>([]);
const total = ref(0);
const page = ref(1);

const q = ref("");
const status = ref<Status | "">("");
const category = ref("");
const folder = ref<number | null>(null);
const tag = ref("");

const grid = ref(true);
const dark = ref(false);
const sidebarOpen = ref(false);

const selectedIds = ref<number[]>([]);
const activeBook = ref<Book | null>(null);
const readerBook = ref<Book | null>(null);

const editorOpen = ref(false);
const editingBook = ref<Book | null>(null);
const editorError = ref("");
const editorErrorCode = ref<number | undefined>(undefined);
const editorDuplicate = ref<DuplicateInfo | null>(null);

const settingsOpen = ref(false);
const settingsError = ref("");
const settingsNotice = ref("");

const confirmState = ref<ConfirmRequest | null>(null);
const confirmDialogRef = ref<HTMLDialogElement | null>(null);

const notice = ref("");
const noticeKind = ref<"info" | "error">("info");
const syncFailed = ref(false);
const busy = ref(false);
const loading = ref(true);

const searchInputRef = ref<HTMLInputElement | null>(null);
const drawerRef = ref<HTMLElement | null>(null);
const drawerCloseRef = ref<HTMLButtonElement | null>(null);

const wideQuery = matchMedia("(min-width: 1200px)");
const isWide = ref(wideQuery.matches);
const detailModal = computed(() => Boolean(activeBook.value && !isWide.value));
const visibleIds = computed(() => list.value.map((b) => b.id));
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / PAGE_LIMIT)));

const activeFolderName = computed(() => {
  if (folder.value === null) return "";
  return catalog.value.folders.find((f) => f.id === folder.value)?.name ?? `目录 #${folder.value}`;
});

const hasFilters = computed(
  () =>
    Boolean(
      q.value.trim() ||
        status.value ||
        category.value ||
        folder.value !== null ||
        tag.value,
    ),
);

const providerLabel = computed(() => {
  if (stats.value?.demo || settings.value?.demo) return "离线演示";
  switch (settings.value?.provider) {
    case "ollama":
      return "Ollama";
    case "compatible":
      return "兼容接口";
    default:
      return "离线摘录";
  }
});

const scopeLabel = computed(() => {
  if (stats.value?.demo || settings.value?.demo) return "合成演示库";
  if (settings.value?.source) return "本地 + Shiori 只读同步";
  return "本地独立书库";
});

const hasAnyTopDialog = computed(() =>
  Boolean(confirmState.value || editorOpen.value || settingsOpen.value || readerBook.value),
);

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

let fetching = false;
let seq = 0;
let detailSeq = 0;
let searchTimer = 0;
let pollTimer = 0;
let composing = false;
let typing = false;
let drawerOpener: HTMLElement | null = null;
let editorOpener: HTMLElement | null = null;
let settingsOpener: HTMLElement | null = null;
let readerOpener: HTMLElement | null = null;
let confirmOpener: HTMLElement | null = null;

function captureOpener(): HTMLElement | null {
  return document.activeElement instanceof HTMLElement ? document.activeElement : null;
}

function restoreFocus(target: HTMLElement | null): void {
  if (target?.isConnected) {
    void nextTick(() => {
      if (target.isConnected) target.focus();
    });
  }
}

function focusables(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (el) => !el.closest('[hidden], [inert], [aria-hidden="true"]'),
  );
}

function setToast(msg: string, kind: "info" | "error" = "info"): void {
  notice.value = msg;
  noticeKind.value = kind;
}

function clearToast(): void {
  notice.value = "";
  syncFailed.value = false;
}

function applyTheme(isDark: boolean): void {
  dark.value = isDark;
  if (isDark) {
    document.documentElement.dataset.theme = "dark";
  } else {
    delete document.documentElement.dataset.theme;
  }
  try {
    localStorage.setItem(THEME_KEY, isDark ? "dark" : "light");
  } catch {
    // ignore storage errors
  }
}

function toggleTheme(): void {
  applyTheme(!dark.value);
}

function setViewGrid(isGrid: boolean): void {
  grid.value = isGrid;
  try {
    localStorage.setItem(VIEW_KEY, isGrid ? "1" : "0");
  } catch {
    // ignore storage errors
  }
}

async function api(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<Response> {
  const headers: Record<string, string> = { "X-Shiori-AI": "1" };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  let r: Response;
  try {
    r = await fetch("/api/" + path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  } catch (err) {
    throw Object.assign(
      new Error(humanizeError(err, "无法连接本地服务，请确认拾页服务正在运行")),
      { code: 0 },
    );
  }
  if (!r.ok) {
    let message = `请求失败（${r.status}）`;
    let duplicate: DuplicateInfo | null = null;
    try {
      const data = (await r.json()) as { error?: string; duplicate?: DuplicateInfo };
      if (data?.error) message = data.error;
      if (data?.duplicate) duplicate = data.duplicate;
    } catch {
      // keep default status error
    }
    throw Object.assign(new Error(message), { code: r.status, duplicate });
  }
  return r;
}

async function loadSettings(): Promise<void> {
  try {
    const data = (await (await api("settings")).json()) as Settings;
    settings.value = data;
  } catch (e: unknown) {
    setToast(humanizeError(e, "读取设置失败"), "error");
  }
}

async function fetchBookDetail(id: number): Promise<Book> {
  return (await (await api(`insights/${id}`)).json()) as Book;
}

function closeDetail(restore = false): void {
  detailSeq += 1;
  const wasModal = detailModal.value;
  const target = drawerOpener;
  drawerOpener = null;
  activeBook.value = null;
  if (restore && wasModal && target?.isConnected) {
    void nextTick(() => {
      if (target.isConnected) target.focus();
    });
  }
}

async function openBook(book: Book, trigger?: EventTarget | null): Promise<void> {
  const n = ++detailSeq;
  isWide.value = wideQuery.matches;
  const asModal = !isWide.value;
  if (asModal) {
    drawerOpener =
      trigger instanceof HTMLElement
        ? trigger
        : document.activeElement instanceof HTMLElement
          ? document.activeElement
          : null;
  }
  activeBook.value = book;
  if (asModal) {
    void nextTick(() => {
      if (detailModal.value && activeBook.value?.id === book.id) {
        drawerCloseRef.value?.focus();
      }
    });
  }
  try {
    const full = await fetchBookDetail(book.id);
    if (n === detailSeq) {
      activeBook.value = full;
    }
  } catch (e: unknown) {
    if (n === detailSeq) {
      const err = e as { code?: number; message?: string };
      if (err.code === 404) closeDetail(detailModal.value);
      setToast(err.message || "读取详情失败", "error");
    }
  }
}

async function openReader(book: Book): Promise<void> {
  readerOpener = captureOpener();
  try {
    const full = book.body !== undefined ? book : await fetchBookDetail(book.id);
    activeBook.value = full;
    readerBook.value = full;
  } catch (e: unknown) {
    setToast(humanizeError(e, "读取正文失败"), "error");
  }
}

function closeReader(): void {
  const target = readerOpener;
  readerOpener = null;
  readerBook.value = null;
  restoreFocus(target);
}

async function refresh(includeSettings = false): Promise<void> {
  fetching = true;
  const n = ++seq;
  const params = new URLSearchParams({
    q: q.value.trim(),
    status: status.value,
    category: category.value,
    tag: tag.value,
    page: String(page.value),
    limit: String(PAGE_LIMIT),
  });
  if (folder.value !== null) {
    params.set("folder", String(folder.value));
  }
  try {
    const tasks: Array<Promise<Response>> = [
      api("stats"),
      api("catalog"),
      api("search?" + params.toString()),
    ];
    if (includeSettings || !settings.value) {
      tasks.push(api("settings"));
    }
    const responses = await Promise.all(tasks);
    const [s, c, r, cfg] = await Promise.all(responses.map((res) => res.json()));
    if (n !== seq) return;
    stats.value = s as Stats;
    catalog.value = c as Catalog;
    list.value = (r as { items: Book[]; total: number }).items;
    total.value = (r as { items: Book[]; total: number }).total;
    if (cfg) {
      settings.value = cfg as Settings;
    }

    if (page.value > 1 && list.value.length === 0) {
      page.value = 1;
      void refresh();
      return;
    }

    if (activeBook.value) {
      const prevStatus = activeBook.value.status;
      const updated = list.value.find((x) => x.id === activeBook.value?.id);
      if (updated) {
        activeBook.value = { ...updated, body: activeBook.value.body };
        if (updated.status !== prevStatus || updated.status === "running") {
          void fetchBookDetail(updated.id)
            .then((full) => {
              if (activeBook.value?.id === full.id) {
                activeBook.value = full;
              }
            })
            .catch(() => {
              // ignore transient detail refresh error
            });
        }
      } else if (!detailModal.value) {
        if (wideQuery.matches && list.value.length > 0) {
          void openBook(
            list.value.find((i) => i.status === "completed") || list.value[0],
          );
        } else {
          closeDetail(false);
        }
      }
    } else if (wideQuery.matches && list.value.length > 0) {
      void openBook(
        list.value.find((i) => i.status === "completed") || list.value[0],
      );
    }
  } catch (e: unknown) {
    if (n === seq) {
      setToast(e instanceof Error ? e.message : "加载数据失败", "error");
    }
  } finally {
    if (n === seq) {
      loading.value = false;
      fetching = false;
    }
  }
}

function scheduleSearch(): void {
  seq += 1;
  typing = true;
  clearTimeout(searchTimer);
  if (composing) return;
  searchTimer = window.setTimeout(() => {
    typing = false;
    page.value = 1;
    void refresh();
  }, 260);
}

function onSearchInput(event: Event): void {
  q.value = (event.target as HTMLInputElement).value;
  scheduleSearch();
}

function onCompositionStart(): void {
  composing = true;
  clearTimeout(searchTimer);
}

function onCompositionEnd(event: CompositionEvent): void {
  composing = false;
  q.value = (event.target as HTMLInputElement).value;
  scheduleSearch();
}

function selectStatus(next: Status | ""): void {
  clearTimeout(searchTimer);
  typing = false;
  status.value = next;
  page.value = 1;
  void refresh();
}

function selectCategory(next: string): void {
  category.value = next;
  page.value = 1;
  sidebarOpen.value = false;
  void refresh();
}

function selectFolder(next: number | null): void {
  folder.value = next;
  page.value = 1;
  sidebarOpen.value = false;
  void refresh();
}

function selectTag(next: string): void {
  tag.value = next;
  page.value = 1;
  sidebarOpen.value = false;
  void refresh();
}

function clearAllFilters(): void {
  clearTimeout(searchTimer);
  typing = false;
  q.value = "";
  status.value = "";
  category.value = "";
  folder.value = null;
  tag.value = "";
  page.value = 1;
  void refresh();
}

function toggleSelectId(id: number): void {
  const set = new Set(selectedIds.value);
  if (set.has(id)) set.delete(id);
  else set.add(id);
  selectedIds.value = [...set];
}

function handleTogglePage(): void {
  selectedIds.value = togglePage(selectedIds.value, visibleIds.value);
}

function clearSelection(): void {
  selectedIds.value = [];
}

function openCreateDialog(): void {
  if (stats.value?.demo || settings.value?.demo) {
    setToast("演示模式不支持抓取外部网页，请以本地认证模式启动新版。", "error");
    return;
  }
  editorOpener = captureOpener();
  editingBook.value = null;
  editorError.value = "";
  editorErrorCode.value = undefined;
  editorDuplicate.value = null;
  editorOpen.value = true;
  sidebarOpen.value = false;
}

async function openEditDialog(book: Book): Promise<void> {
  editorOpener = captureOpener();
  const base =
    activeBook.value?.id === book.id && activeBook.value.body !== undefined
      ? activeBook.value
      : book;
  editingBook.value = base;
  editorError.value = "";
  editorErrorCode.value = undefined;
  editorDuplicate.value = null;
  editorOpen.value = true;
  if (base.body === undefined) {
    try {
      const full = await fetchBookDetail(book.id);
      if (editorOpen.value && editingBook.value?.id === book.id) {
        editingBook.value = full;
      }
    } catch {
      // keep metadata even if detail fetch fails
    }
  }
}

function closeEditor(restore = true): void {
  const target = editorOpener;
  editorOpener = null;
  editorOpen.value = false;
  editingBook.value = null;
  editorError.value = "";
  editorErrorCode.value = undefined;
  editorDuplicate.value = null;
  if (restore) restoreFocus(target);
}

async function locateExistingBook(id: number): Promise<void> {
  closeEditor(false);
  try {
    const full = await fetchBookDetail(id);
    activeBook.value = full;
    if (hasFilters.value && !list.value.some((x) => x.id === id)) {
      clearAllFilters();
    }
    setToast(`已定位到已有收藏「${full.title || full.url}」`, "info");
  } catch (e: unknown) {
    setToast(humanizeError(e, "定位已有收藏失败"), "error");
  }
}

async function saveBook(edit: Edit): Promise<void> {
  busy.value = true;
  editorError.value = "";
  editorErrorCode.value = undefined;
  editorDuplicate.value = null;
  try {
    const isEdit = editingBook.value !== null;
    const path = isEdit ? `books/${editingBook.value!.id}` : "books";
    const payload: Record<string, unknown> = {
      url: edit.url,
      title: edit.title,
      category: edit.category,
      folder: edit.folder,
      tags: edit.tags,
    };
    if (edit.manual) payload.manual = true;
    if (edit.body !== undefined) payload.body = edit.body;
    if (edit.reanalyze) payload.reanalyze = true;
    const res = await api(path, "POST", payload);
    const data = (await res.json()) as { id: number; status?: Status };
    closeEditor(false);
    if (isEdit) {
      setToast(
        edit.reanalyze || data?.status === "pending"
          ? "书签已更新并重新加入分析队列"
          : "书签已更新（仅作用于本地库）",
        "info",
      );
    } else if (edit.manual) {
      setToast(
        data?.status === "waiting_content"
          ? "已手动保存为「等待正文」，后续可在编辑中补录正文"
          : "已手动保存并加入分析队列",
        "info",
      );
    } else {
      setToast("网页已收藏并加入分析队列", "info");
    }
    await refresh();
    if (data?.id) {
      try {
        activeBook.value = await fetchBookDetail(data.id);
      } catch {
        const target = list.value.find((x) => x.id === data.id);
        if (target) await openBook(target);
      }
    }
  } catch (e: unknown) {
    const err = e as { code?: number; duplicate?: DuplicateInfo | null };
    editorError.value = humanizeError(e, "保存书签失败");
    editorErrorCode.value = err?.code;
    editorDuplicate.value = err?.duplicate ?? null;
  } finally {
    busy.value = false;
  }
}

async function openSettings(): Promise<void> {
  settingsOpener = captureOpener();
  settingsError.value = "";
  settingsNotice.value = "";
  if (!settings.value) {
    await loadSettings();
  }
  if (settings.value) {
    settingsOpen.value = true;
    sidebarOpen.value = false;
  }
}

function closeSettings(): void {
  const target = settingsOpener;
  settingsOpener = null;
  settingsOpen.value = false;
  settingsError.value = "";
  settingsNotice.value = "";
  restoreFocus(target);
}

async function saveSettings(draft: Draft): Promise<void> {
  busy.value = true;
  settingsError.value = "";
  settingsNotice.value = "";
  try {
    await api("settings", "POST", draft);
    await refresh(true);
    closeSettings();
    setToast("运行时设置已更新", "info");
  } catch (e: unknown) {
    settingsError.value = e instanceof Error ? e.message : "保存设置失败";
  } finally {
    busy.value = false;
  }
}

async function testSettings(
  draft: Draft,
  target: "shiori" | "model",
): Promise<void> {
  busy.value = true;
  settingsError.value = "";
  settingsNotice.value = "";
  try {
    await api(`test/${target}`, "POST", draft);
    settingsNotice.value =
      target === "shiori" ? "Shiori 连接与认证测试通过。" : "模型接口连接测试通过。";
  } catch (e: unknown) {
    settingsError.value = e instanceof Error ? e.message : "连接测试失败";
  } finally {
    busy.value = false;
  }
}

async function triggerSync(): Promise<void> {
  busy.value = true;
  clearToast();
  try {
    await api("sync", "POST");
    setToast("已触发同步任务，正在更新书库…", "info");
    await refresh();
  } catch (e: unknown) {
    syncFailed.value = true;
    setToast(e instanceof Error ? e.message : "同步失败", "error");
  } finally {
    busy.value = false;
  }
}

async function analyzeActive(): Promise<void> {
  if (!activeBook.value) return;
  if (activeBook.value.status === "waiting_content") {
    if (activeBook.value.local) {
      await openEditDialog(activeBook.value);
      return;
    }
    await triggerSync();
    return;
  }
  busy.value = true;
  clearToast();
  try {
    await api(`insights/${activeBook.value.id}/analyze`, "POST");
    setToast("已重新加入分析队列", "info");
    await refresh();
  } catch (e: unknown) {
    setToast(humanizeError(e, "重新分析失败"), "error");
  } finally {
    busy.value = false;
  }
}

async function cancelActive(): Promise<void> {
  if (!activeBook.value) return;
  busy.value = true;
  clearToast();
  try {
    const id = activeBook.value.id;
    await api(`insights/${id}/cancel`, "POST");
    setToast("已取消当前分析任务（已有有效结果已保留）", "info");
    await refresh();
    if (activeBook.value?.id === id) {
      try {
        activeBook.value = await fetchBookDetail(id);
      } catch {
        // ignore
      }
    }
  } catch (e: unknown) {
    setToast(humanizeError(e, "取消分析失败"), "error");
  } finally {
    busy.value = false;
  }
}

async function downloadActive(): Promise<void> {
  const id = activeBook.value?.id;
  if (!id) return;
  try {
    const r = await api(`export/${id}.md`);
    const link = document.createElement("a");
    link.href = URL.createObjectURL(await r.blob());
    link.download = `收藏-${id}.md`;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(link.href), 30000);
  } catch (e: unknown) {
    setToast(humanizeError(e, "导出 Markdown 失败"), "error");
  }
}

async function exportBatchSelected(): Promise<void> {
  const ids = buildBatchExportIds(selectedIds.value);
  if (ids.length === 0) return;
  busy.value = true;
  clearToast();
  try {
    const r = await api("export/batch", "POST", { ids });
    const exported = Number(r.headers.get("X-Export-Count") || "0") || ids.length;
    const skipped = Number(r.headers.get("X-Export-Skipped") || "0") || 0;
    const blob = await r.blob();
    const link = document.createElement("a");
    link.href = URL.createObjectURL(blob);
    link.download = `拾页批量导出-${exported}篇.md`;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(link.href), 30000);
    setToast(formatExportSummary(exported, skipped), "info");
  } catch (e: unknown) {
    setToast(humanizeError(e, "批量导出 Markdown 失败"), "error");
  } finally {
    busy.value = false;
  }
}

function requestConfirm(req: ConfirmRequest): void {
  confirmOpener = captureOpener();
  confirmState.value = req;
  void nextTick(() => {
    const el = confirmDialogRef.value;
    if (el && typeof el.showModal === "function" && !el.open) {
      el.showModal();
    }
  });
}

function closeConfirm(restore = true): void {
  const el = confirmDialogRef.value;
  if (el?.open) el.close();
  confirmState.value = null;
  const target = confirmOpener;
  confirmOpener = null;
  if (restore) restoreFocus(target);
}

async function runConfirmed(): Promise<void> {
  const req = confirmState.value;
  if (!req || busy.value) return;
  closeConfirm(false);
  await req.run();
}

async function executeAction(a: Action): Promise<void> {
  busy.value = true;
  clearToast();
  try {
    await api("actions", "POST", a);

    if (a.action === "delete" && a.ids?.length) {
      const removed = new Set(a.ids);
      selectedIds.value = selectedIds.value.filter((id) => !removed.has(id));
      if (activeBook.value && removed.has(activeBook.value.id)) {
        closeDetail(false);
      }
      if (readerBook.value && removed.has(readerBook.value.id)) {
        closeReader();
      }
      setToast(`已从本地库删除 ${a.ids.length} 条记录（上游 Shiori 原数据不受影响）`, "info");
    } else if (a.action === "deleteFolder" && a.id !== undefined) {
      if (folder.value === a.id) folder.value = null;
      setToast("文件夹已删除，其中书签已移回根目录", "info");
    } else if (a.action === "deleteTag" && a.tag) {
      if (tag.value === a.tag) tag.value = "";
      setToast(`已从本地书签移除标签 #${a.tag}`, "info");
    } else if (a.action === "renameTag" && a.tag && a.name) {
      if (tag.value === a.tag) tag.value = a.name;
      setToast(`标签 #${a.tag} 已改名为 #${a.name}`, "info");
    } else if (a.action === "move") {
      setToast("已移动到目标目录", "info");
    } else if (a.action === "analyze") {
      setToast("已提交批量重新分析", "info");
    } else if (a.action === "tag" || a.action === "untag") {
      setToast(a.action === "tag" ? "已批量添加标签" : "已批量移除标签", "info");
    } else if (a.action === "createFolder") {
      setToast(`已新建目录「${a.name}」`, "info");
    } else if (a.action === "renameFolder") {
      setToast("目录名称已更新", "info");
    } else if (a.action === "moveFolder") {
      setToast("目录层级已更新", "info");
    }

    await refresh();
    if (activeBook.value) {
      try {
        activeBook.value = await fetchBookDetail(activeBook.value.id);
      } catch {
        // item might be removed
      }
    }
  } catch (e: unknown) {
    setToast(e instanceof Error ? e.message : "操作失败", "error");
  } finally {
    busy.value = false;
  }
}

function handleAction(a: Action): void {
  if (a.action === "delete" && a.ids?.length) {
    const count = a.ids.length;
    requestConfirm({
      title: count === 1 ? "确认删除此条收藏？" : `确认删除已选的 ${count} 条收藏？`,
      message:
        "删除仅作用于拾页本地库：本地新增的网页会被删除；来自 Shiori 的记录会在本地隐藏，不会修改上游 Shiori 服务器上的原数据。",
      confirmLabel: "确认删除",
      danger: true,
      run: () => executeAction(a),
    });
    return;
  }
  if (a.action === "deleteFolder" && a.id !== undefined) {
    const name = catalog.value.folders.find((f) => f.id === a.id)?.name ?? `#${a.id}`;
    requestConfirm({
      title: `确认删除文件夹「${name}」？`,
      message: "删除文件夹不会删除书签，该文件夹内的书签与子目录会移回根目录。",
      confirmLabel: "删除文件夹",
      danger: true,
      run: () => executeAction(a),
    });
    return;
  }
  if (a.action === "deleteTag" && a.tag) {
    requestConfirm({
      title: `确认删除标签 #${a.tag}？`,
      message: "将从本地库中所有包含该标签的书签上移除此标签，不会改动上游 Shiori。",
      confirmLabel: "删除标签",
      danger: true,
      run: () => executeAction(a),
    });
    return;
  }
  void executeAction(a);
}

function deleteSingle(book: Book): void {
  handleAction({ action: "delete", ids: [book.id] });
}

function scheduleNextPoll(): void {
  clearTimeout(pollTimer);
  const activeRunning =
    (stats.value?.running ?? 0) > 0 ||
    activeBook.value?.status === "running" ||
    activeBook.value?.status === "pending";
  const delay = activeRunning ? 1200 : 4000;
  pollTimer = window.setTimeout(() => {
    tick();
    scheduleNextPoll();
  }, delay);
}

function tick(): void {
  if (
    !document.hidden &&
    !fetching &&
    !typing &&
    !composing &&
    !busy.value &&
    !editorOpen.value &&
    !settingsOpen.value
  ) {
    void refresh();
  }
}

function onWideChange(): void {
  isWide.value = wideQuery.matches;
  if (!isWide.value && activeBook.value) {
    closeDetail(false);
  }
  tick();
}

function onWindowKeydown(e: KeyboardEvent): void {
  // Handle Tab focus trap inside narrow detail drawer
  if (e.key === "Tab" && detailModal.value && drawerRef.value && !hasAnyTopDialog.value) {
    const items = focusables(drawerRef.value);
    if (!items.length) {
      e.preventDefault();
      drawerRef.value.focus();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const active = document.activeElement;
    if (!drawerRef.value.contains(active)) {
      e.preventDefault();
      (e.shiftKey ? last : first).focus();
    } else if (e.shiftKey && (active === first || active === drawerRef.value)) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && active === last) {
      e.preventDefault();
      first.focus();
    }
    return;
  }

  const shortcut = resolveShortcut(e);
  if (!shortcut) return;

  if (shortcut === "escape") {
    if (confirmState.value) {
      e.preventDefault();
      closeConfirm();
    } else if (editorOpen.value) {
      e.preventDefault();
      if (!busy.value) closeEditor();
    } else if (settingsOpen.value) {
      e.preventDefault();
      if (!busy.value) closeSettings();
    } else if (readerBook.value) {
      e.preventDefault();
      closeReader();
    } else if (detailModal.value) {
      e.preventDefault();
      closeDetail(true);
    } else if (sidebarOpen.value) {
      e.preventDefault();
      sidebarOpen.value = false;
    }
    return;
  }

  if (hasAnyTopDialog.value) return;

  if (shortcut === "search") {
    e.preventDefault();
    searchInputRef.value?.focus();
    searchInputRef.value?.select();
  } else if (shortcut === "new") {
    e.preventDefault();
    openCreateDialog();
  }
}

watch(sidebarOpen, (open) => {
  if (open) {
    document.body.classList.add("no-scroll");
  } else {
    document.body.classList.remove("no-scroll");
  }
});

onMounted(() => {
  try {
    const savedTheme = localStorage.getItem(THEME_KEY);
    if (savedTheme === "dark") applyTheme(true);
    else if (savedTheme === "light") applyTheme(false);
    else if (matchMedia("(prefers-color-scheme: dark)").matches) applyTheme(true);

    const savedGrid = localStorage.getItem(VIEW_KEY);
    if (savedGrid === "0") grid.value = false;
  } catch {
    // ignore storage errors
  }

  void refresh(true);
  scheduleNextPoll();
  document.addEventListener("visibilitychange", tick);
  wideQuery.addEventListener("change", onWideChange);
  window.addEventListener("keydown", onWindowKeydown);
});

onUnmounted(() => {
  clearTimeout(pollTimer);
  clearTimeout(searchTimer);
  document.removeEventListener("visibilitychange", tick);
  wideQuery.removeEventListener("change", onWideChange);
  window.removeEventListener("keydown", onWindowKeydown);
  document.body.classList.remove("no-scroll");
});
</script>

<template>
  <div class="shell">
    <div
      v-if="sidebarOpen"
      class="sidebar-backdrop"
      aria-hidden="true"
      @click="sidebarOpen = false"
    />

    <aside class="sidebar" :class="{ open: sidebarOpen }" aria-label="书库导航">
      <div class="brand-card">
        <div class="brand-row">
          <div class="brand-mark" aria-hidden="true">拾</div>
          <div class="brand-text">
            <strong class="brand-name">拾页</strong>
            <span class="brand-sub">Shiori AI</span>
          </div>
          <button
            type="button"
            class="mobile-close-nav"
            aria-label="关闭侧栏"
            @click="sidebarOpen = false"
          >
            ×
          </button>
        </div>
        <div class="brand-badges">
          <span class="scope-pill">{{ providerLabel }}</span>
          <span class="scope-pill muted-pill">{{ scopeLabel }}</span>
        </div>
        <button
          type="button"
          class="primary add-btn"
          :disabled="busy"
          @click="openCreateDialog"
        >
          + 新增公开网页
          <kbd class="kbd">N</kbd>
        </button>
      </div>

      <CategoryNav
        :categories="catalog.categories"
        :category="category"
        @select="selectCategory"
      />

      <Organizer
        :folders="catalog.folders"
        :tags="catalog.tags"
        :folder="folder"
        :tag="tag"
        :busy="busy"
        @folder="selectFolder"
        @tag="selectTag"
        @action="handleAction"
      />
    </aside>

    <main class="content">
      <header class="topbar">
        <div class="topbar-left">
          <button
            type="button"
            class="nav-toggle"
            aria-label="打开目录与分类导航"
            :aria-expanded="sidebarOpen"
            @click="sidebarOpen = !sidebarOpen"
          >
            ☰ 导航
          </button>

          <label class="search-box">
            <span class="search-icon" aria-hidden="true">⌕</span>
            <input
              ref="searchInputRef"
              type="search"
              class="search-input"
              aria-label="搜索收藏"
              placeholder="搜索标题、正文、摘要或标签（按 / 聚焦）"
              :value="q"
              @compositionstart="onCompositionStart"
              @compositionend="onCompositionEnd"
              @input="onSearchInput"
            />
            <button
              v-if="q"
              type="button"
              class="search-clear"
              aria-label="清空搜索词"
              @click="
                q = '';
                page = 1;
                refresh();
              "
            >
              ×
            </button>
          </label>
        </div>

        <div class="topbar-actions">
          <div class="view-switch" role="group" aria-label="视图切换">
            <button
              type="button"
              class="seg-toggle"
              :class="{ active: grid }"
              :aria-pressed="grid"
              @click="setViewGrid(true)"
            >
              网格
            </button>
            <button
              type="button"
              class="seg-toggle"
              :class="{ active: !grid }"
              :aria-pressed="!grid"
              @click="setViewGrid(false)"
            >
              列表
            </button>
          </div>

          <button
            type="button"
            class="tool-btn"
            :aria-pressed="dark"
            @click="toggleTheme"
          >
            {{ dark ? "浅色" : "深色" }}
          </button>

          <button
            type="button"
            class="tool-btn"
            :disabled="busy || stats?.syncing"
            @click="triggerSync"
          >
            {{ stats?.syncing ? "同步中…" : "同步收藏" }}
          </button>

          <button
            type="button"
            class="tool-btn"
            :disabled="busy"
            @click="openSettings"
          >
            设置
          </button>
        </div>
      </header>

      <div
        v-if="notice"
        :role="noticeKind === 'error' ? 'alert' : 'status'"
        class="toast"
        :class="noticeKind === 'error' ? 'toast-error' : 'toast-info'"
      >
        <span class="toast-msg">{{ notice }}</span>
        <div class="toast-btns">
          <button
            v-if="syncFailed"
            type="button"
            class="mini-action"
            :disabled="busy || stats?.syncing"
            @click="triggerSync"
          >
            重试同步
          </button>
          <button type="button" class="mini-action" @click="clearToast">
            关闭
          </button>
        </div>
      </div>

      <div v-if="stats?.last_sync_error" role="alert" class="toast toast-error">
        <span class="toast-msg">{{ stats.last_sync_error }}</span>
        <button
          type="button"
          class="mini-action"
          :disabled="busy || stats?.syncing"
          @click="triggerSync"
        >
          重试同步
        </button>
      </div>

      <section class="summary-bar" aria-label="书库概览">
        <div class="summary-head">
          <h1 class="page-title">
            我的藏书
            <span class="title-count">{{ total }}</span>
            <span v-if="stats && total !== stats.total" class="title-sub">
              / 总计 {{ stats.total }}
            </span>
          </h1>
          <span class="sync-meta" role="status" aria-live="polite">
            {{
              stats?.syncing
                ? "正在同步…"
                : stats?.last_sync_at
                  ? "上次同步 " + new Date(stats.last_sync_at).toLocaleString("zh-CN")
                  : "本地管理（不改写上游 Shiori）"
            }}
          </span>
        </div>

        <nav class="status-tabs" aria-label="分析状态筛选">
          <button
            type="button"
            class="tab-btn"
            :class="{ active: status === '' }"
            @click="selectStatus('')"
          >
            全部 <span>{{ stats?.total ?? 0 }}</span>
          </button>
          <button
            v-for="(label, key) in labels"
            :key="key"
            type="button"
            class="tab-btn"
            :class="{ active: status === key }"
            @click="selectStatus(key)"
          >
            {{ label }} <span>{{ stats?.[key] ?? 0 }}</span>
          </button>
        </nav>

        <div v-if="hasFilters" class="active-filters" aria-label="当前筛选条件">
          <span v-if="folder !== null" class="filter-chip">
            目录：{{ activeFolderName }}
            <button type="button" aria-label="清除目录筛选" @click="selectFolder(null)">×</button>
          </span>
          <span v-if="category" class="filter-chip">
            分类：{{ category }}
            <button type="button" aria-label="清除分类筛选" @click="selectCategory('')">×</button>
          </span>
          <span v-if="tag" class="filter-chip">
            标签：#{{ tag }}
            <button type="button" aria-label="清除标签筛选" @click="selectTag('')">×</button>
          </span>
          <span v-if="status" class="filter-chip">
            状态：{{ labels[status] }}
            <button type="button" aria-label="清除状态筛选" @click="selectStatus('')">×</button>
          </span>
          <span v-if="q.trim()" class="filter-chip">
            搜索：{{ q.trim() }}
            <button
              type="button"
              aria-label="清除搜索词"
              @click="
                q = '';
                page = 1;
                refresh();
              "
            >
              ×
            </button>
          </span>
          <button type="button" class="clear-filters" @click="clearAllFilters">
            清空全部筛选
          </button>
        </div>
      </section>

      <BatchBar
        v-if="list.length > 0 || selectedIds.length > 0"
        :selected="selectedIds"
        :visible="visibleIds"
        :folders="catalog.folders"
        :busy="busy"
        @page="handleTogglePage"
        @clear="clearSelection"
        @action="handleAction"
        @export="exportBatchSelected"
      />

      <div class="workspace" :class="{ 'has-detail': Boolean(activeBook && isWide) }">
        <div class="shelf-col">
          <BookShelf
            :items="list"
            :grid="grid"
            :selected="selectedIds"
            :busy="loading || busy"
            :has-filters="hasFilters"
            :can-add="!(stats?.demo || settings?.demo)"
            @open="openBook($event)"
            @toggle="toggleSelectId"
            @tag="selectTag"
            @edit="openEditDialog"
            @clear-filters="clearAllFilters"
            @create="openCreateDialog"
          />

          <footer v-if="total > PAGE_LIMIT" class="pager" aria-label="分页导航">
            <button
              type="button"
              :disabled="page <= 1 || busy"
              @click="
                page -= 1;
                refresh();
              "
            >
              上一页
            </button>
            <span class="pager-info">第 {{ page }} / {{ totalPages }} 页（共 {{ total }} 条）</span>
            <button
              type="button"
              :disabled="page >= totalPages || busy"
              @click="
                page += 1;
                refresh();
              "
            >
              下一页
            </button>
          </footer>
        </div>

        <template v-if="activeBook">
          <div
            v-if="detailModal"
            class="detail-shade"
            aria-hidden="true"
            @click="closeDetail(true)"
          />
          <aside
            ref="drawerRef"
            :key="activeBook.id"
            class="detail-col"
            :class="{ 'is-modal': detailModal }"
            :role="detailModal ? 'dialog' : 'complementary'"
            :aria-modal="detailModal ? 'true' : undefined"
            :aria-label="activeBook.title || activeBook.url || '书签详情'"
            :tabindex="detailModal ? -1 : undefined"
          >
            <div class="detail-bar">
              <div class="detail-bar-left">
                <button
                  type="button"
                  class="primary detail-btn"
                  :disabled="busy"
                  @click="openReader(activeBook)"
                >
                  阅读正文
                </button>
                <button
                  type="button"
                  class="detail-btn"
                  :disabled="busy"
                  @click="openEditDialog(activeBook)"
                >
                  编辑
                </button>
                <button
                  type="button"
                  class="detail-btn danger-text"
                  :disabled="busy"
                  @click="deleteSingle(activeBook)"
                >
                  删除
                </button>
              </div>
              <button
                ref="drawerCloseRef"
                type="button"
                class="detail-btn"
                aria-label="关闭详情"
                @click="closeDetail(true)"
              >
                关闭 ×
              </button>
            </div>

            <Insight
              :item="activeBook"
              :busy="busy || ['pending', 'running'].includes(activeBook.status)"
              :cancelling="busy"
              :provider="settings?.provider"
              @analyze="analyzeActive"
              @cancel="cancelActive"
              @download="downloadActive"
              @tag="selectTag"
            />
          </aside>
        </template>
      </div>
    </main>

    <BookEditor
      v-if="editorOpen"
      :item="editingBook"
      :folders="catalog.folders"
      :busy="busy"
      :error="editorError"
      :error-code="editorErrorCode"
      :duplicate="editorDuplicate"
      @close="closeEditor()"
      @save="saveBook"
      @locate="locateExistingBook"
    />

    <SettingsPanel
      v-if="settingsOpen && settings"
      :settings="settings"
      :busy="busy"
      :error="settingsError"
      :notice="settingsNotice"
      @close="closeSettings"
      @save="saveSettings"
      @test="testSettings"
    />

    <Reader v-if="readerBook" :item="readerBook" @close="closeReader" />

    <dialog
      ref="confirmDialogRef"
      class="confirm-dialog"
      aria-labelledby="confirm-title"
      @cancel.prevent="closeConfirm()"
      @click="
        if ($event.target === confirmDialogRef) {
          closeConfirm();
        }
      "
    >
      <div v-if="confirmState" class="confirm-panel">
        <h2 id="confirm-title" class="confirm-title">{{ confirmState.title }}</h2>
        <p class="confirm-msg">{{ confirmState.message }}</p>
        <div class="confirm-actions">
          <button type="button" :disabled="busy" @click="closeConfirm()">
            取消
          </button>
          <button
            type="button"
            :class="confirmState.danger ? 'confirm-danger' : 'primary'"
            :disabled="busy"
            @click="runConfirmed"
          >
            {{ confirmState.confirmLabel }}
          </button>
        </div>
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.sidebar-backdrop {
  display: none;
}

.brand-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 10px;
  border: 1px solid var(--line);
  border-radius: var(--radius);
  background: var(--bg);
}

.brand-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.brand-mark {
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: var(--accent);
  color: var(--on-accent);
  display: grid;
  place-items: center;
  font-family: var(--font-serif);
  font-size: 18px;
  font-weight: 700;
  flex: none;
}

.brand-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}

.brand-name {
  font-family: var(--font-serif);
  font-size: 17px;
  line-height: 1.2;
}

.brand-sub {
  font-size: 11px;
  color: var(--muted);
}

.mobile-close-nav {
  display: none;
  width: 30px;
  height: 30px;
  padding: 0;
  font-size: 18px;
}

.brand-badges {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.scope-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--soft);
  color: var(--accent);
}

.muted-pill {
  background: var(--panel);
  color: var(--muted);
  border: 1px solid var(--line);
  font-weight: 500;
}

.add-btn {
  width: 100%;
  justify-content: space-between;
  padding: 8px 12px;
}

.kbd {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 4px;
  font-family: var(--font-mono);
  font-size: 11px;
  background: rgba(255, 255, 255, 0.18);
  color: inherit;
}

.topbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.topbar-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 320px;
  min-width: 0;
}

.nav-toggle {
  display: none;
  flex: none;
}

.search-box {
  position: relative;
  display: flex;
  align-items: center;
  flex: 1;
  min-width: 0;
}

.search-icon {
  position: absolute;
  left: 11px;
  color: var(--muted);
  font-size: 16px;
  pointer-events: none;
}

.search-input {
  width: 100%;
  min-height: 36px;
  padding: 6px 32px 6px 32px;
}

.search-clear {
  position: absolute;
  right: 5px;
  min-height: 24px;
  width: 24px;
  padding: 0;
  border: none;
  background: transparent;
  box-shadow: none;
  color: var(--muted);
}

.topbar-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.view-switch {
  display: inline-flex;
  padding: 2px;
  border: 1px solid var(--line);
  border-radius: var(--radius-sm);
  background: var(--panel);
  gap: 2px;
}

.seg-toggle {
  min-height: 28px;
  padding: 4px 10px;
  border: none;
  box-shadow: none;
  background: transparent;
  color: var(--muted);
  font-size: 12.5px;
}

.seg-toggle.active {
  background: var(--soft);
  color: var(--accent);
  font-weight: 600;
}

.tool-btn {
  min-height: 34px;
  font-size: 13px;
}

.toast {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 14px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--line);
  font-size: 13px;
}

.toast-info {
  background: var(--soft);
  color: var(--ink);
  border-color: var(--accent);
}

.toast-error {
  background: var(--danger-soft);
  color: var(--danger);
  border-color: var(--danger);
}

.toast-msg {
  flex: 1;
  min-width: 180px;
}

.toast-btns {
  display: inline-flex;
  gap: 6px;
}

.mini-action {
  min-height: 28px;
  padding: 4px 10px;
  font-size: 12px;
}

.summary-bar {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.summary-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}

.page-title {
  margin: 0;
  font-family: var(--font-serif);
  font-size: 20px;
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
}

.title-count {
  font-family: var(--font-sans);
  font-size: 13px;
  font-weight: 600;
  padding: 1px 8px;
  border-radius: 999px;
  background: var(--soft);
  color: var(--accent);
}

.title-sub {
  font-family: var(--font-sans);
  font-size: 12px;
  color: var(--muted);
  font-weight: 400;
}

.sync-meta {
  font-size: 12px;
  color: var(--muted);
}

.status-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tab-btn {
  min-height: 30px;
  padding: 4px 10px;
  border-radius: 999px;
  font-size: 12.5px;
  color: var(--muted);
}

.tab-btn span {
  font-size: 11.5px;
  opacity: 0.85;
}

.tab-btn.active {
  background: var(--soft);
  border-color: var(--accent);
  color: var(--accent);
  font-weight: 600;
}

.active-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.filter-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  padding: 3px 8px 3px 10px;
  border-radius: 999px;
  background: var(--soft);
  color: var(--accent);
  font-size: 12px;
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
}

.filter-chip button {
  min-height: 18px;
  width: 18px;
  padding: 0;
  border: none;
  background: transparent;
  box-shadow: none;
  color: inherit;
  font-size: 14px;
}

.clear-filters {
  min-height: 26px;
  padding: 2px 10px;
  font-size: 12px;
}

.workspace {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  align-items: start;
}

.workspace.has-detail {
  grid-template-columns: minmax(0, 1.15fr) minmax(340px, 0.85fr);
}

.shelf-col {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}

.pager {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 8px 0;
}

.pager-info {
  font-size: 12.5px;
  color: var(--muted);
}

.detail-col {
  position: sticky;
  top: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  max-height: calc(100dvh - 28px);
  overflow-y: auto;
}

.detail-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: var(--radius);
  background: var(--panel);
}

.detail-bar-left {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.detail-btn {
  min-height: 32px;
  font-size: 12.5px;
}

.danger-text {
  color: var(--danger);
}

.danger-text:hover:not(:disabled) {
  border-color: var(--danger);
  background: var(--danger-soft);
}

.detail-shade {
  position: fixed;
  inset: 0;
  z-index: 70;
  background: rgba(15, 22, 18, 0.48);
  backdrop-filter: blur(2px);
}

.detail-col.is-modal {
  position: fixed;
  top: 14px;
  right: 14px;
  bottom: 14px;
  z-index: 80;
  width: min(640px, calc(100vw - 28px));
  max-height: calc(100dvh - 28px);
  padding: 12px;
  border-radius: var(--radius-lg);
  border: 1px solid var(--line);
  background: var(--bg);
  box-shadow: var(--shadow-md);
}

.confirm-dialog {
  margin: auto;
  padding: 0;
  width: min(420px, calc(100vw - 24px));
  border: 1px solid var(--line);
  border-radius: var(--radius-lg);
  background: var(--panel);
  color: var(--ink);
  box-shadow: var(--shadow-md);
}

.confirm-dialog::backdrop {
  background: rgba(15, 22, 18, 0.5);
  backdrop-filter: blur(2px);
}

.confirm-panel {
  padding: 18px 20px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.confirm-title {
  margin: 0;
  font-size: 16px;
}

.confirm-msg {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.65;
  color: var(--muted);
}

.confirm-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 4px;
}

.confirm-danger {
  background: var(--danger);
  border-color: var(--danger);
  color: #ffffff;
  font-weight: 600;
}

.confirm-danger:hover:not(:disabled) {
  opacity: 0.92;
  background: var(--danger);
  border-color: var(--danger);
}

@media (max-width: 900px) {
  .sidebar-backdrop {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 50;
    background: rgba(15, 22, 18, 0.44);
  }

  .nav-toggle,
  .mobile-close-nav {
    display: inline-flex;
  }
}

@media (max-width: 480px) {
  .topbar-actions {
    width: 100%;
    justify-content: space-between;
  }

  .detail-col.is-modal {
    top: 8px;
    right: 8px;
    bottom: 8px;
    left: 8px;
    width: auto;
    max-height: calc(100dvh - 16px);
    padding: 10px;
  }
}
</style>
