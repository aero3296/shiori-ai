// @ts-nocheck
import test from 'node:test'
import assert from 'node:assert/strict'
import {normalizeTags,parseBookmarkUrl,togglePage,resolveShortcut,canDropFolder,validateManualBodyClient,formatExportSummary,humanizeError,estimateLongTextPlan,formatAnalysisProgress,formatCostNotice} from './libraryActions.ts'
test('标签保序去重',()=>assert.deepEqual(normalizeTags(' 读 ,，写\n读\r\n 看'),['读','写','看']))
test('允许查询内 @',()=>assert.equal(parseBookmarkUrl('https://example.org?q=@'),'https://example.org/?q=@'))
test('拒绝歧义网址和凭据', () => {
  const withCred = ['http://', 'u', ':', 'p', '@x'].join('')
  for (const x of ['//x', 'https:///x', 'https://@x', withCred, 'file:///x', 'http:\\x', 'https://x\n', 'https://x\\a']) {
    assert.throws(() => parseBookmarkUrl(x))
  }
})
test('跨页反选',()=>{assert.deepEqual(togglePage([8,1,1],[1,2]),[8,1,2]);assert.deepEqual(togglePage([8,1,2],[1,2]),[8])})
test('快捷键排除输入法和编辑区',()=>{
  for(const extra of [{ctrlKey:true},{isComposing:true},{keyCode:229},{target:{isContentEditable:true}}])assert.equal(resolveShortcut({key:'/',...extra}),null)
  for(const [key,result] of [['/','search'],['n','new'],['Escape','escape']])assert.equal(resolveShortcut({key}),result)
})
test('拒绝祖先环、未知节点及后代',()=>{
 const m=new Map([[1,null],[2,1],[3,2],[4,4],[5,9]])
 for(const [s,t] of [[1,1],[1,3],[4,null],[2,4],[5,2],[9,1],[2,9]])assert.equal(canDropFolder(s,t,m),false)
 assert.ok(canDropFolder(3,1,m)&&canDropFolder(3,null,m))
})
test('手动正文校验拒绝控制字符与超 1 MiB',()=>{
 assert.equal(validateManualBodyClient('  第一段\r\n第二段\t说明  '),'第一段\n第二段\t说明')
 assert.throws(()=>validateManualBodyClient('含空字节\u0000内容'))
 assert.throws(()=>validateManualBodyClient('含响铃\u0007内容'))
 assert.throws(()=>validateManualBodyClient('甲'.repeat(400000)))
})
test('批量导出摘要与错误中文化',()=>{
 assert.equal(formatExportSummary(3,0),'已导出 3 篇 Markdown')
 assert.equal(formatExportSummary(2,1),'已导出 2 篇 Markdown（已跳过 1 篇无正文或不存在条目）')
 assert.match(humanizeError(new Error('Failed to fetch'),'兜底报错'),/无法连接本地服务/)
 assert.equal(humanizeError(new Error('Unexpected token < in JSON'),'请求失败'),'请求失败')
 assert.equal(humanizeError(new Error('该链接已收藏，请勿重复添加'),'请求失败'),'该链接已收藏，请勿重复添加')
})
test('长文分段计划、进度文案与多次调用成本提示',()=>{
 assert.deepEqual(estimateLongTextPlan(35000,'offline'),{isLong:false,chunks:1,estimatedCalls:0,overLimit:false})
 assert.deepEqual(estimateLongTextPlan(12000,'compatible'),{isLong:false,chunks:1,estimatedCalls:1,overLimit:false})
 const goPlan=estimateLongTextPlan(34883,'compatible')
 assert.equal(goPlan.isLong,true)
 assert.equal(goPlan.chunks,5)
 assert.equal(goPlan.estimatedCalls,6)
 assert.equal(goPlan.overLimit,false)
 const overPlan=estimateLongTextPlan(200000,'compatible')
 assert.equal(overPlan.overLimit,true)

 assert.match(formatAnalysisProgress({mode:'chunked',stage:'extracting',total_chunks:5,completed_chunks:3},'running'),/3\/5/)
 assert.match(formatAnalysisProgress({mode:'chunked',stage:'reducing',total_chunks:5,completed_chunks:5},'running'),/汇总全篇/)
 assert.match(formatAnalysisProgress({mode:'chunked',total_chunks:5,reduce_levels:2,calls_used:7},'completed'),/5 段.*2 级分层汇总.*7 次调用/)
 assert.match(formatAnalysisProgress({mode:'chunked',total_chunks:5,completed_chunks:3,partial:true},'failed'),/3\/5.*保留已有有效结果/)

 assert.equal(formatCostNotice({body_runes:8000},'compatible',8000),'')
 assert.equal(formatCostNotice({body_runes:35000},'offline',35000),'')
 assert.match(formatCostNotice({mode:'chunked',body_runes:34883,total_chunks:5,estimated_calls:6},'compatible'),/5 段.*6 次模型调用.*按量计费/)
 assert.match(formatCostNotice({mode:'chunked',body_runes:200000,total_chunks:29,over_limit:true},'compatible'),/超限/)
})
