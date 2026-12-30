import type { Action, Folder } from './contracts'

export interface SelectionSummary {
  ids: number[]
  total: number
  visibleTotal: number
  visibleSelected: number
  hiddenSelected: number
  allVisibleSelected: boolean
  someVisibleSelected: boolean
}

export interface FolderOption {
  folder: Folder
  depth: number
  path: string
  hasChildren: boolean
}

export function normalizeIds(ids: readonly number[]): number[] {
  const seen = new Set<number>()
  const out: number[] = []
  for (const id of ids) {
    if (!Number.isSafeInteger(id) || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

export function normalizeTag(raw: string): string {
  return raw.trim()
}

export function summarizeSelection(
  selected: readonly number[],
  visible: readonly number[],
): SelectionSummary {
  const ids = normalizeIds(selected)
  const visibleIds = normalizeIds(visible)
  const visibleSet = new Set<number>(visibleIds)

  let visibleSelected = 0
  for (const id of ids) {
    if (visibleSet.has(id)) {
      visibleSelected += 1
    }
  }

  const total = ids.length
  const visibleTotal = visibleIds.length
  const hiddenSelected = total - visibleSelected
  const allVisibleSelected = visibleTotal > 0 && visibleSelected === visibleTotal
  const someVisibleSelected = visibleSelected > 0 && visibleSelected < visibleTotal

  return {
    ids,
    total,
    visibleTotal,
    visibleSelected,
    hiddenSelected,
    allVisibleSelected,
    someVisibleSelected,
  }
}

export function parseFolderTarget(raw: string): number | null | undefined {
  const trimmed = raw.trim()
  if (!trimmed) return undefined
  if (trimmed === 'root') return null
  if (!/^\d+$/.test(trimmed)) return undefined
  const id = Number(trimmed)
  return Number.isSafeInteger(id) ? id : undefined
}

export function buildMoveAction(
  selected: readonly number[],
  parent: number | null,
): Action | null {
  const ids = normalizeIds(selected)
  if (ids.length === 0) return null
  return { action: 'move', ids, parent }
}

export function buildTagAction(
  kind: 'tag' | 'untag',
  selected: readonly number[],
  rawTag: string,
): Action | null {
  const ids = normalizeIds(selected)
  const tag = normalizeTag(rawTag)
  if (ids.length === 0 || !tag) return null
  return { action: kind, ids, tag }
}

export function buildSimpleBatchAction(
  kind: 'analyze' | 'delete',
  selected: readonly number[],
): Action | null {
  const ids = normalizeIds(selected)
  if (ids.length === 0) return null
  return { action: kind, ids }
}

export function buildBatchExportIds(selected: readonly number[]): number[] {
  return normalizeIds(selected)
    .filter((id) => id > 0)
    .slice(0, 1000)
}

export function flattenFolders(folders: readonly Folder[]): FolderOption[] {
  if (folders.length === 0) return []

  const byId = new Map<number, Folder>()
  for (const folder of folders) {
    if (!byId.has(folder.id)) {
      byId.set(folder.id, folder)
    }
  }

  const childrenByParent = new Map<number | null, Folder[]>()
  for (const folder of byId.values()) {
    const parentKey =
      folder.parent !== null && folder.parent !== folder.id && byId.has(folder.parent)
        ? folder.parent
        : null
    const list = childrenByParent.get(parentKey)
    if (list) {
      list.push(folder)
    } else {
      childrenByParent.set(parentKey, [folder])
    }
  }

  const result: FolderOption[] = []
  const visited = new Set<number>()

  const visit = (folder: Folder, depth: number, prefix: string): void => {
    if (visited.has(folder.id)) return
    visited.add(folder.id)

    const kids = (childrenByParent.get(folder.id) ?? []).filter(
      (child) => !visited.has(child.id),
    )
    const path = prefix ? `${prefix} / ${folder.name}` : folder.name

    result.push({
      folder,
      depth,
      path,
      hasChildren: kids.length > 0,
    })

    for (const child of kids) {
      visit(child, depth + 1, path)
    }
  }

  const roots = childrenByParent.get(null) ?? []
  for (const root of roots) {
    visit(root, 0, '')
  }

  for (const folder of byId.values()) {
    if (!visited.has(folder.id)) {
      visit(folder, 0, '')
    }
  }

  return result
}

export function formatFolderOptionLabel(folder: Folder, depth: number): string {
  const safeDepth = Math.max(0, Math.min(depth, 6))
  if (safeDepth === 0) return folder.name
  return `${'　'.repeat(safeDepth)}└ ${folder.name}`
}

export function canRunBatch(busy: boolean, selectedCount: number): boolean {
  return !busy && selectedCount > 0
}

export function formatBatchStatus(
  summary: SelectionSummary,
  busy: boolean,
  pendingLabel = '',
): string {
  if (busy) {
    const verb = pendingLabel.trim()
    if (verb) {
      return `正在${verb}（${summary.total} 项）…`
    }
    return summary.total > 0 ? `正在处理 ${summary.total} 项…` : '正在处理…'
  }
  if (summary.total === 0) {
    return '未选择条目'
  }
  if (summary.hiddenSelected > 0) {
    return `已选 ${summary.total} 项（当前页 ${summary.visibleSelected}，隐藏 ${summary.hiddenSelected}）`
  }
  return `已选 ${summary.total} 项`
}
