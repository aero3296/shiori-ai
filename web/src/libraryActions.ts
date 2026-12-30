export function normalizeTags(raw:string):string[] {
  return [...new Set(raw.split(/[,，\r\n]/).map(x=>x.trim()).filter(Boolean))]
}
export function parseBookmarkUrl(raw:string):string {
  const s=raw.trim(), authority=/^https?:\/\/([^/?#]+)/i.exec(s)?.[1]
  if(!authority || /[@\s]/.test(authority) || /[\u0000-\u001f\u007f\\]/.test(raw)) throw Error("请输入不含凭据的完整 HTTP(S) 网址")
  try {
    const u=new URL(s)
    if(u.hostname && !u.username && !u.password) return u.href
  } catch {}
  throw Error("网址无效")
}
export function togglePage(selected:number[],visible:number[]):number[] {
  const all=new Set(selected), remove=visible.every(n=>all.has(n))
  for(const n of visible) {if(remove) all.delete(n);else all.add(n)}
  return [...all]
}
export function resolveShortcut(e:KeyboardEvent):'search'|'new'|'escape'|null {
  if(e.defaultPrevented||e.repeat||e.isComposing||e.keyCode===229||e.ctrlKey||e.metaKey||e.altKey||e.shiftKey)return null
  if(e.key==='Escape')return 'escape'
  const el=e.target as HTMLElement|null
  if(el?.isContentEditable || el?.closest?.('input,textarea,select,[role=textbox]'))return null
  return e.key==='/'?'search':e.key.toLowerCase()==='n'?'new':null
}
export function canDropFolder(source:number,target:number|null,parents:ReadonlyMap<number,number|null>):boolean {
  function valid(node:number|null,seen:Set<number>){
    while(node!==null){
      if(!parents.has(node)||seen.has(node))return false
      seen.add(node)
      node=parents.get(node)!
    }
    return true
  }
  return valid(source,new Set())&&valid(target,new Set([source]))
}
export function validateManualBodyClient(raw:string):string {
  if (/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f]/.test(raw)) {
    throw Error("正文包含非法控制字符，请清理后再保存")
  }
  const bytes = new TextEncoder().encode(raw).length
  if (bytes > 1024 * 1024) {
    throw Error("正文体积超过 1 MiB 上限，请精简后再保存")
  }
  return raw.replace(/\r\n?/g, '\n').trim()
}
export function formatExportSummary(exported:number, skipped:number):string {
  if (skipped > 0) {
    return `已导出 ${exported} 篇 Markdown（已跳过 ${skipped} 篇无正文或不存在条目）`
  }
  return `已导出 ${exported} 篇 Markdown`
}
export function humanizeError(err:unknown, fallback:string):string {
  if (err instanceof Error) {
    const msg = err.message.trim()
    if (!msg) return fallback
    if (/failed to fetch|networkerror|load failed|abort|fetch/i.test(msg) && !/[\u4e00-\u9fff]/.test(msg)) {
      return "无法连接本地服务，请确认拾页服务正在运行"
    }
    if (!/[\u4e00-\u9fff]/.test(msg)) {
      return fallback
    }
    return msg
  }
  return fallback
}

export const LONG_TEXT_THRESHOLD = 12000
export const CHUNK_TARGET_RUNES = 7000
export const MAX_CHUNKS = 24
export const MAX_TOTAL_CALLS = 32

export interface LongTextPlan {
  isLong: boolean
  chunks: number
  estimatedCalls: number
  overLimit: boolean
}

export function estimateLongTextPlan(bodyRunes: number, provider?: string): LongTextPlan {
  const n = Math.max(0, Math.floor(bodyRunes || 0))
  if (!n || provider === 'offline' || provider === 'demo') {
    return { isLong: false, chunks: n > 0 ? 1 : 0, estimatedCalls: 0, overLimit: false }
  }
  if (n <= LONG_TEXT_THRESHOLD) {
    return { isLong: false, chunks: 1, estimatedCalls: 1, overLimit: false }
  }
  const chunks = Math.max(2, Math.ceil(n / CHUNK_TARGET_RUNES))
  let reduceCalls = 0
  let cur = chunks
  while (cur > 1) {
    if (cur <= 8) {
      reduceCalls += 1
      break
    }
    const groups = Math.ceil(cur / 8)
    reduceCalls += groups
    cur = groups
  }
  const estimatedCalls = chunks + reduceCalls
  return {
    isLong: true,
    chunks,
    estimatedCalls,
    overLimit: chunks > MAX_CHUNKS || estimatedCalls > MAX_TOTAL_CALLS,
  }
}

export function formatAnalysisProgress(
  progress?: {
    mode?: string
    stage?: string
    total_chunks?: number
    completed_chunks?: number
    reduce_levels?: number
    calls_used?: number
    estimated_calls?: number
    partial?: boolean
    over_limit?: boolean
    message?: string
  },
  status?: string,
): string {
  if (!progress) return ''
  if (status === 'running') {
    if (progress.message) return progress.message
    if (progress.mode === 'chunked' && (progress.total_chunks ?? 0) > 1) {
      if (progress.stage === 'reducing') {
        return `正在汇总全篇（${progress.total_chunks} 段提取完成）`
      }
      return `正在分段提取（${progress.completed_chunks ?? 0}/${progress.total_chunks} 段）`
    }
    return '正在分析…'
  }
  if (status === 'completed' && progress.mode === 'chunked' && (progress.total_chunks ?? 0) > 1) {
    const levelText = (progress.reduce_levels ?? 0) > 1 ? ` · ${progress.reduce_levels} 级分层汇总` : ''
    const callsText = progress.calls_used ? ` · ${progress.calls_used} 次调用` : ''
    return `长文全篇汇总 · 共 ${progress.total_chunks} 段${levelText}${callsText}`
  }
  if ((status === 'failed' || status === 'cancelled') && progress.partial && (progress.total_chunks ?? 0) > 1) {
    return `分段未完整完成（已完成 ${progress.completed_chunks ?? 0}/${progress.total_chunks} 段，已保留已有有效结果）`
  }
  if (progress.over_limit && (progress.total_chunks ?? 0) > 0) {
    return `超出单篇上限（需 ${progress.total_chunks} 段 / 上限 ${MAX_CHUNKS} 段）`
  }
  return ''
}

export function formatCostNotice(
  progress?: {
    mode?: string
    body_runes?: number
    total_chunks?: number
    estimated_calls?: number
    calls_used?: number
    over_limit?: boolean
  },
  provider?: string,
  bodyLength?: number,
): string {
  if (provider === 'offline' || provider === 'demo') return ''
  const runes = progress?.body_runes || bodyLength || 0
  const plan = estimateLongTextPlan(runes, provider)
  const chunks = progress?.total_chunks && progress.total_chunks > 1 ? progress.total_chunks : plan.chunks
  const estCalls = progress?.estimated_calls && progress.estimated_calls > 1 ? progress.estimated_calls : plan.estimatedCalls
  const overLimit = Boolean(progress?.over_limit || plan.overLimit)
  const isChunked = progress?.mode === 'chunked' || plan.isLong || estCalls > 1
  if (!isChunked) return ''
  if (overLimit) {
    return `长文超限提示：正文约 ${runes.toLocaleString('zh-CN')} 字符（需分 ${chunks} 段，超过单篇 ${MAX_CHUNKS} 段 / ${MAX_TOTAL_CALLS} 次调用上限），为避免静默丢失末尾已停止自动全量分析，请精简或拆分正文。`
  }
  const providerHint =
    provider === 'compatible'
      ? '兼容接口按量计费时将产生多次请求与 Token 消耗。'
      : '将发起多次模型调用，耗时与算力/Token 消耗高于短文单次分析。'
  return `长文分段成本提示：正文约 ${runes.toLocaleString('zh-CN')} 字符，将自动分为 ${chunks} 段提取并汇总（预计约 ${estCalls} 次模型调用），${providerHint}短文（≤12,000 字符）仍仅调用 1 次。`
}
