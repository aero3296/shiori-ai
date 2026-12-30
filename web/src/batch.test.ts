// @ts-nocheck
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildBatchExportIds,
  buildMoveAction,
  buildSimpleBatchAction,
  buildTagAction,
  canRunBatch,
  flattenFolders,
  formatBatchStatus,
  formatFolderOptionLabel,
  normalizeIds,
  normalizeTag,
  parseFolderTarget,
  summarizeSelection,
} from './batch.ts'

test('normalizeIds deduplicates and filters non-safe integers', () => {
  assert.deepEqual(normalizeIds([3, 1, 3, 2, 1]), [3, 1, 2])
  assert.deepEqual(normalizeIds([1, Number.NaN, Infinity, 1.5, 4]), [1, 4])
  assert.deepEqual(normalizeIds([]), [])
})

test('summarizeSelection tracks visible and hidden selected counts accurately', () => {
  const mixed = summarizeSelection([1, 2, 5, 6, 2], [1, 2, 3, 4, 4])
  assert.deepEqual(mixed, {
    ids: [1, 2, 5, 6],
    total: 4,
    visibleTotal: 4,
    visibleSelected: 2,
    hiddenSelected: 2,
    allVisibleSelected: false,
    someVisibleSelected: true,
  })

  const allVisiblePlusHidden = summarizeSelection([10, 20, 99], [10, 20])
  assert.equal(allVisiblePlusHidden.allVisibleSelected, true)
  assert.equal(allVisiblePlusHidden.someVisibleSelected, false)
  assert.equal(allVisiblePlusHidden.visibleSelected, 2)
  assert.equal(allVisiblePlusHidden.hiddenSelected, 1)

  const emptyVisible = summarizeSelection([7, 8], [])
  assert.equal(emptyVisible.allVisibleSelected, false)
  assert.equal(emptyVisible.visibleSelected, 0)
  assert.equal(emptyVisible.hiddenSelected, 2)
})

test('parseFolderTarget distinguishes placeholder, root, numeric id, and invalid input', () => {
  assert.equal(parseFolderTarget(''), undefined)
  assert.equal(parseFolderTarget('   '), undefined)
  assert.equal(parseFolderTarget('root'), null)
  assert.equal(parseFolderTarget(' root '), null)
  assert.equal(parseFolderTarget('0'), 0)
  assert.equal(parseFolderTarget('42'), 42)
  assert.equal(parseFolderTarget(' 18 '), 18)
  assert.equal(parseFolderTarget('-1'), undefined)
  assert.equal(parseFolderTarget('1.2'), undefined)
  assert.equal(parseFolderTarget('abc'), undefined)
})

test('batch action builders validate inputs and produce normalized Action payloads', () => {
  assert.equal(buildMoveAction([], null), null)
  assert.deepEqual(buildMoveAction([2, 2, 5], null), {
    action: 'move',
    ids: [2, 5],
    parent: null,
  })
  assert.deepEqual(buildMoveAction([7], 12), {
    action: 'move',
    ids: [7],
    parent: 12,
  })

  assert.equal(normalizeTag('  效率  '), '效率')
  assert.equal(buildTagAction('tag', [], '阅读'), null)
  assert.equal(buildTagAction('tag', [1], '   '), null)
  assert.deepEqual(buildTagAction('tag', [1, 3, 1], '  技术  '), {
    action: 'tag',
    ids: [1, 3],
    tag: '技术',
  })
  assert.deepEqual(buildTagAction('untag', [4], '旧标签'), {
    action: 'untag',
    ids: [4],
    tag: '旧标签',
  })

  assert.equal(buildSimpleBatchAction('analyze', []), null)
  assert.deepEqual(buildSimpleBatchAction('analyze', [9, 8, 9]), {
    action: 'analyze',
    ids: [9, 8],
  })
  assert.deepEqual(buildSimpleBatchAction('delete', [6]), {
    action: 'delete',
    ids: [6],
  })
})

test('flattenFolders builds ordered depth hierarchy and handles orphans and cycles', () => {
  const folders = [
    { id: 1, name: '技术', parent: null },
    { id: 2, name: '前端', parent: 1 },
    { id: 3, name: 'Vue', parent: 2 },
    { id: 4, name: '随笔', parent: null },
    { id: 5, name: '孤儿目录', parent: 999 },
  ]
  const flat = flattenFolders(folders)
  assert.deepEqual(
    flat.map((item) => ({
      id: item.folder.id,
      depth: item.depth,
      path: item.path,
      hasChildren: item.hasChildren,
    })),
    [
      { id: 1, depth: 0, path: '技术', hasChildren: true },
      { id: 2, depth: 1, path: '技术 / 前端', hasChildren: true },
      { id: 3, depth: 2, path: '技术 / 前端 / Vue', hasChildren: false },
      { id: 4, depth: 0, path: '随笔', hasChildren: false },
      { id: 5, depth: 0, path: '孤儿目录', hasChildren: false },
    ],
  )

  const cyclic = flattenFolders([
    { id: 10, name: '环A', parent: 11 },
    { id: 11, name: '环B', parent: 10 },
    { id: 12, name: '自环', parent: 12 },
  ])
  assert.deepEqual(
    cyclic.map((item) => item.folder.id),
    [12, 10, 11],
  )
  assert.equal(cyclic[0].depth, 0)
  assert.equal(cyclic[1].depth, 0)
  assert.equal(cyclic[2].depth, 1)
})

test('formatFolderOptionLabel indents nested folders and caps excessive depth', () => {
  const f = { id: 1, name: '子目录', parent: null }
  assert.equal(formatFolderOptionLabel(f, 0), '子目录')
  assert.equal(formatFolderOptionLabel(f, 2), '　　└ 子目录')
  assert.equal(formatFolderOptionLabel(f, 12), '　　　　　　└ 子目录')
})

test('canRunBatch and formatBatchStatus reflect busy feedback and hidden selection counts', () => {
  assert.equal(canRunBatch(false, 2), true)
  assert.equal(canRunBatch(true, 2), false)
  assert.equal(canRunBatch(false, 0), false)

  const empty = summarizeSelection([], [1, 2])
  assert.equal(formatBatchStatus(empty, false), '未选择条目')

  const allVisible = summarizeSelection([1, 2], [1, 2, 3])
  assert.equal(formatBatchStatus(allVisible, false), '已选 2 项')

  const withHidden = summarizeSelection([1, 5, 6], [1, 2])
  assert.equal(
    formatBatchStatus(withHidden, false),
    '已选 3 项（当前页 1，隐藏 2）',
  )
  assert.equal(formatBatchStatus(withHidden, true, '移动'), '正在移动（3 项）…')
  assert.equal(formatBatchStatus(withHidden, true), '正在处理 3 项…')
})

test('buildBatchExportIds filters invalid/non-positive ids and preserves order', () => {
  assert.deepEqual(buildBatchExportIds([9, 0, -2, 3, 9, 1.5, 5]), [9, 3, 5])
  assert.deepEqual(buildBatchExportIds([]), [])
})
