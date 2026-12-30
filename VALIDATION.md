# 验收记录

2026-12-30，Windows x64，正式仓库 `E:\Dev\Projects\shiori-ai`（V0.2 + V0.3 深度优化、安全与可靠性审计及最终正式 `shiori-ai.exe` 全链路回归后）。所有自动化单测使用临时 SQLite 与模拟 HTTP；实机回归使用隔离临时目录与独立测试端口，未触碰既有 `data/demo.db`（28,672 字节，修改时间保持 `2026-12-30 03:28:34`）。

## 代码与构建检查

| 检查项 | 命令 | 实际结果 |
|---|---|---|
| Go 格式 | `gofmt -l .` | 0 差异 |
| 模块校验 | `go mod verify` | `all modules verified` |
| 静态检查 | `go vet ./...` | 0 告警 |
| Go 全量单测 | `go test -v ./...` | 25 组用例及全部子用例通过（`ok shiori-ai 4.572s`） |
| Go 竞态检测 | `go test -race ./...` | 全量通过，零数据竞态（`ok shiori-ai 9.210s`，LLVM-MinGW Clang 23.1.8） |
| 前端单测 | `npm.cmd --prefix web test` | 16/16 通过（`libraryActions.test.ts` 8 组 + `batch.test.ts` 8 组，175ms） |
| 前端类型与构建 | `npm.cmd --prefix web run build` | `vue-tsc --noEmit && vite build` 0 报错，产物输出至 `web/dist`（`index.html`、`favicon.svg`、`index-BnVOIQRr.js`、`index-DLWHKNLx.css`） |
| 正式二进制编译 | `go build -trimpath -o shiori-ai.exe .` | 成功生成根目录 `shiori-ai.exe`（18,335,744 字节，`CGO_ENABLED=0`，SHA-256 `0927E57B6606335552DEB483092527E2B0A14444190C19790BB877A30A43E5D9`） |

## 后端单测覆盖

- **原有核心契约与 422/安全单测**：`TestSearchContract`、`TestFiftySyntheticPages`、`TestAnalyzeDedup`、`TestSyncPagesAndDeletion`、`TestQueueGenerationAndRecovery`、`TestExportAndBoundary`、`TestCompatibleAndOptIn`、`TestLeaseAndEndpointChange`、`TestInterleaveIPs`、`TestPublicBlocksPrivateAndReserved`、`TestWebURLValidation`、`TestFetchArticleBlocksSSRF`、`TestRedirectPolicy`、`TestParseFetchedContentEncodingAndFallback`、`TestFetchArticleWithClientHTTPScenarios`、`TestExtractOfflineSummary`、`TestBookAPI422ClearMessages`、`TestSettingsDualValidation`。
- **本轮新增可靠性、实用功能与性能单测（`polish_test.go`）**：
  - `TestURLNormalizationAndDeduplication`：URL 归一化（scheme/host 小写、默认端口与 fragment 清除、追踪参数剥离、尾斜杠规范）与本地/上游已同步记录的 409 防重；
  - `TestManualSaveAndBodyEditReanalyze`：手动降级保存（无正文 `waiting_content`、有正文自动入队）、手动模式 SSRF/私网/回环拦截（422）、控制字符与超 1 MiB 拦截（400）、编辑补录正文并一键重新分析；
  - `TestBatchExportMarkdown`：选中条目按序合并导出 Markdown、跳过无正文/不存在条目并在头信息及 `X-Export-Count`/`X-Export-Skipped` 反馈、Markdown/HTML 注入转义、全无正文返回 422；
  - `TestAuthRateLimitAndOversizedBody`：登录失败 5 次 401 后第 6 次触发 429 与 `Retry-After`、超大请求体 413（`>64 KiB` `/api/actions` 与 `>2 MiB` `/api/books`）、非 `GET`/`HEAD` 缺少 `X-Shiori-AI` 返回 403、`X-Frame-Options: DENY`；
  - `TestV01ToV03AutoMigration`：V0.1 原始库（`user_version=0`）无损迁移至 `user_version=2`、WAL 与 `foreign_keys=ON` 校验、历史 `canonical_url` 回填与防重生效；
  - `TestGracefulShutdownLeaseRecovery`：停机取消上下文时活跃分析租约安全回退为 `pending` 且不消耗重试次数；
  - `TestSearchPerformance500Items`：500 条中英混合书库单测基准（`all_page1` <1ms、`status_folder_tag` 0.35ms、`zh_keyword` 2.64ms、`mixed_zh_en` 6.29ms、`category_and_q` 2.75ms）。

## 正式版 `shiori-ai.exe` 实机全链路回归

在隔离临时目录以独立端口（`19787`–`19794`）使用最终编译出的正式 `E:\Dev\Projects\shiori-ai\shiori-ai.exe` 实测：

| 验证场景 | 实测结果 |
|---|---|
| 真实网页抓取 `https://go.dev/doc/comment` | HTTP **200**（1,075 ms），标题 `Go Doc Comments - The Go Programming Language`，正文 **34,883** 字符，离线分析 `completed` |
| 极简短页抓取 `https://example.com/` | HTTP **200**（748 ms），DOM 降级提取成功（标题 `Example Domain`，正文 156 字符），离线分析 `completed` |
| 禁代理纯 IPv4 422 → 手动兜底 → 补录正文 → 分析 | `https://www.google.com/search?q=shiori` 返回 **422**（明确中文直连不可达提示）；手动兜底无正文保存为 `waiting_content`；编辑补录正文并勾选重新分析后自动完成（`completed`） |
| SSRF、URL 防重、批量导出、双重校验、413、登录限流 | 7 组自动/手动 SSRF 全拦 **422**；归一化重复返回 **409** 并带出已有条目 ID；批量导出合并 2 篇、跳过 1 篇（全空返回 422）；`allow_compatible`/`allow_remote` 双重校验 400/204 精确命中；超限请求体返回 **413**；错误密码 5 次 401 后第 6 次触发 **429**（`Retry-After: 60`） |
| 回环模拟 Ollama 与 OpenAI 兼容模型全流程 | 模拟 Ollama `/api/chat` 与兼容 `/v1/chat/completions` 均完成连接测试与入库分析；同地址留空密钥自动保留并通过 Bearer 校验；异常端点返回安全中文 422，响应与日志零密钥泄露 |
| V0.1 合成库 → V0.3 自动迁移无损回归 | 正式 `shiori-ai.exe` 打开 V0.1 合成库自动迁移至 `user_version=2`，2 条旧记录完整保留且防重命中旧 URL |
| 500 条中英混合书库 HTTP 端到端检索基准 | `all_page1` **5.95 ms**、`status_tag` **14.48 ms**、`zh_keyword` **11.50 ms**、`mixed_zh_en` **13.91 ms**、`category_and_q` **14.18 ms** |
| Playwright 三视口全链路交互（1440×900 / 900×900 / 390×844） | 全部 **0 `pageerror`、0 `console.error`、0 水平溢出**（含超长标题与无空格超长标签验证）；覆盖主题切换、网格/列表、IME 搜索、`/`/`N`/`Esc` 快捷键、422 手动兜底 UI、409 重复定位 UI、目录新建/拖拽/检环、批选/批量导出 Markdown 下载/删除确认、阅读器字号行距与设置连接测试 |

## 未验项与已知边界

- **本机真实 Ollama 与第三方云端模型**：本机未安装 Ollama，未调用真实付费云端模型（如真实 DeepSeek API）；真实模型在长文分段提取/汇总时的中文文风、真实 Token 账单与云端厂商限流抖动待目标模型环境实测（回环模拟已完整覆盖 `/api/chat`、DeepSeek 兼容 `/v1/chat/completions`、`response_format: json_object`、Bearer 认证及长文首中尾事实贯通）。
- **纯 IPv4 需代理站点**：为守住防 SSRF 底线，自动抓取严格禁用系统/环境代理，无法直连的站点会返回 422 并引导用户通过「手动保存 / 粘贴正文」兜底。
- **公网部署与万级大库**：程序按设计仅绑定本机 IPv4 回环；当前检索已实测 500 条亚 15 ms，万级规模尚未压测。

---

## 长文分段分析与汇总专项验收（2026-12-30）

在保持原有运行中的 `shiori-ai.exe`（8787）、`web/dist` 及 `8793` 端口零干扰的前提下，新增独立可切换构建 `shiori-ai-next.exe`（18,585,088 字节，SHA-256 `FF7A3D395E4B943DCFDB338B007870B7B2459D73DAFC5B1C282C94C68FED04DC`）与 `web/dist-next`、`start-local-next.ps1`。

### 截断点核查与复现结论

- **抓取（`fetch.go`）**：响应体上限 4 MiB；实抓公开页面 `https://go.dev/doc/comment` 返回标题 `Go Doc Comments - The Go Programming Language`、正文 **35,053 字节 / 34,883 Unicode 字符 / 29,019 非空白字 / 593 行**，正文无截断。
- **存储（`store.go`）**：SQLite `items.body` 完整保存 34,883 字符，无截断。
- **旧版模型输入（`upstream.go`）**：硬截断 `text[:min(len(text), 12000)]`，仅送入前 12,000 字符（34.4%），在 `Funcs` 小节单词 `no|t` 中途截断，静默丢失后半部分 **22,883 字符（65.6%）**，导致 `Deprecated`、`Headings`、`Links`、`Doc links`、`Lists`、`Code blocks` 及末尾嵌套列表规则全部遗漏。

### 自动化检查与单测结果

| 检查项 | 命令 | 实际结果 |
|---|---|---|
| Go 格式 | `gofmt -l .` | 0 差异 |
| 模块校验 | `go mod verify` | `all modules verified` |
| 静态检查 | `go vet ./...` | 0 告警 |
| Go 全量单测 | `go test -v ./...` | 全部通过（`ok shiori-ai 8.225s`，含新增 `long_analysis_test.go` 5 组及全部子用例） |
| Go 竞态检测 | `go test -race ./...` | 全量通过，零数据竞态（`ok shiori-ai 14.131s`，Clang 23.1.8） |
| 前端单测 | `npm.cmd --prefix web test` | **17/17 通过**（含新增分段计划、进度文案与多次调用成本提示断言） |
| 前端类型与隔离构建 | `VITE_OUT_DIR=dist-next npm.cmd --prefix web run build` | `vue-tsc --noEmit && vite build` 0 报错，产物输出至 `web/dist-next`（`web/dist` 未被覆盖） |

### 样例分段数、请求数与实机隔离回归（`shiori-ai-next.exe`，端口 `19811` + 模拟兼容模型 `19812`）

| 场景 | 文本规模 | 分段数 | 汇总层级 | 模型请求数 | 验收结果 |
|---|---|---|---|---|---|
| 真实抓取 `https://go.dev/doc/comment` | 34,883 字符（29,019 非空白字） | **8 段** | 1 级 | **9 次**（8 map + 1 reduce） | 首(`Packages`)、中(`Deprecated`/`Doc links`)、尾(`Code blocks`/`nested lists`) 全部传入最终汇总并在页面展示，显示 `长文全篇汇总 · 共 8 段 · 9 次调用` 与成本提示 |
| 合成首中尾独有事实长文（单测默认策略） | 34,853 字符 | **6 段** | 1 级 | **7 次**（6 map + 1 reduce） | `UNIQUE_HEAD_PACKAGE_DOC_901` / `UNIQUE_MIDDLE_DEPRECATED_DIRECTIVE_902` / `UNIQUE_TAIL_NESTED_LIST_WORKAROUND_903` 全部贯通至最终摘要与要点，实测最大并发 `2`（≤ 上限 2） |
| 合成首中尾独有事实长文（实机回归） | 24,034 字符 | **4 段** | 1 级 | **5 次**（4 map + 1 reduce） | `FACT_HEAD_101` / `FACT_MID_202` / `FACT_TAIL_303` 全部传入最终汇总并在详情页渲染 |
| 超多分段分层汇总（单测 `ReduceBatchSize=4`） | 34,853 字符 | **13 段** | **2 级** | **18 次**（13 map + 4 组中层 + 1 终层） | 分层归并后首中尾独有事实完整保留 |
| 短文单次调用 | 40 字符 / 1,800 字符 | **1 段** | 0 | **1 次** | `mode=single`，详情页不显示长文多次调用成本告警 |
| 分段失败保留结果（第 3 段持续 500） | ~29,900 字符 | 5 段 | — | 含段内重试 | 状态明确提示「已完成 4/5 段，第 3 段提取失败」，保留已完成分段的有效摘要与要点 |
| 超限长文快速中止 | 190,400 字符 | 28 段（超 24 上限） | — | **0 次** | 不静默丢弃末尾，直接标为 `failed` 并清晰提示超限；单测验证已有历史有效结果完整保留 |
| 运行中取消（Playwright 点击「取消分析」） | ~25,200 字符 | 多段 | — | 中止剩余请求 | 界面点击 `取消分析` 后立即变为 `cancelled`，单测验证历史有效结果不丢失且租约心跳可防重复领取 |
| Playwright 桌面 `1440×900` & 移动 `390×844` | 全量场景 | — | — | — | **0 `pageerror`、0 `console.error`、0 水平溢出** |
