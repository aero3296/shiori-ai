# 拾页 · Shiori AI

个人本地阅读与知识整理助手（V0.3 完善版）。支持独立本地书库管理，也支持只读同步 Shiori 收藏和正文；在独立 SQLite（WAL 模式）内生成中文摘要、分类、核心要点和建议标签，并提供目录整理、标签管理、正文阅读器、422 手动兜底保存与正文补录、URL 归一化防重、跨页批量操作与单篇/批量 Markdown 导出。所有编辑、分类与删除仅作用于本地库，不会改写上游 Shiori。当前针对 [Shiori cc3fcc0 的 v1 Handler](https://github.com/go-shiori/shiori/blob/cc3fcc0d9c45a8620bad475c08a0aebc0831296c/internal/http/handlers/api/v1/bookmarks.go#L686-L804) 开发，其他版本请先核对接口。

## 离线试用

Windows x64 本地交付已包含根目录 `shiori-ai.exe` 和前端静态产物 `web/dist`。从项目根目录运行，保持这两项相对位置。使用未设置 Shiori 和模型环境变量的新 PowerShell 窗口：

```powershell
Set-Location E:\Dev\Projects\shiori-ai
.\shiori-ai.exe
```

默认监听 [http://127.0.0.1:8787](http://127.0.0.1:8787)（可通过 `$env:APP_PORT = '8793'` 等方式指定其他本机端口，仍仅绑定 IPv4 回环地址），按 `Ctrl+C` 停止。演示模式使用 `data/demo.db`、六条固定合成摘要和一条等待正文样例，无模型或外网依赖，支持浏览网格/列表视图、深浅色切换、阅读器排版调节、搜索「索引」、按状态/分类/目录/标签筛选以及导出 Markdown（等待正文样例导出返回 422 提示）。演示模式无登录要求，且禁用连接设置修改与外部网页抓取，仅适用于合成数据。

## 从源码构建

需要 Go 1.25+、Node.js 22.12+ 和 npm。首次构建需要下载依赖。生产构建使用纯 Go SQLite（`modernc.org/sqlite`）。Git 忽略本地二进制、前端构建物、数据库和依赖。

```powershell
npm.cmd --prefix web ci --ignore-scripts
npm.cmd --prefix web test
npm.cmd --prefix web run build
go mod verify
go build -trimpath -o shiori-ai.exe .
```

前端生产产物统一输出至 `web/dist`（亦可通过环境变量 `VITE_OUT_DIR=dist-next` 构建至隔离目录），由后端 `api.go` 静态托管（支持 `-web-dir` 参数或 `WEB_DIST` 环境变量切换静态资源目录，默认 `web/dist`）。

### 独立新版构建与无干扰切换

当本机已有旧版 `shiori-ai.exe` 在 `127.0.0.1:8787` 运行时，请勿直接覆盖运行中的 `shiori-ai.exe` 或 `web/dist`。项目已提供独立构建产物 `shiori-ai-next.exe`、`web/dist-next` 与一键启动脚本 `start-local-next.ps1`（数据库结构版本保持 `user_version=2`，可与旧版安全回退）：

1. **隔离端口先行试用（不干扰 8787 / 8793）**：
   ```powershell
   Set-Location E:\Dev\Projects\shiori-ai
   .\start-local-next.ps1 -Port 8795
   ```
   或显式指定目录与端口运行：`.\shiori-ai-next.exe -web-dir web\dist-next`（配合 `$env:APP_PORT='8795'` 与认证配置）。
2. **正式切换至 8787**：先按 `Ctrl+C` 停止原有 8787 进程并备份 `data/`，再选择任一方式启用：
   - 直接以新版脚本占用 8787：`.\start-local-next.ps1 -Port 8787`；
   - 或替换为默认命名后再运行 `.\start-local.ps1`：
     ```powershell
     Move-Item -Force shiori-ai-next.exe shiori-ai.exe
     Remove-Item -Recurse -Force web\dist
     Move-Item web\dist-next web\dist
     .\start-local.ps1
     ```

## 接入自己的服务与独立本地模式

程序只绑定 IPv4 回环地址，严格校验 `Host`、`Origin` 和 Fetch Metadata，非 `GET`/`HEAD` 请求还要求 `X-Shiori-AI: 1`，并附加 `X-Frame-Options: DENY`、严格 CSP 及登录失败限流（同一来源 IP 60 秒内连续认证失败 5 次返回 `429 Too Many Requests` 与 `Retry-After`）。请求体按接口施加 `http.MaxBytesReader` 上限（普通接口 64 KiB，书签新增/编辑接口 2 MiB，超限返回 `413`）。非演示模式启用 HTTP Basic 认证，用户名固定为 `reader`，默认要求 `APP_PASSWORD` 至少 16 字节（建议随机生成）。仅在显式启用 `127.0.0.1` 本机短密码模式（`ALLOW_LOCAL_SHORT_PASSWORD=1` 或 `-allow-local-short-password`）时，允许使用至少 8 个字符的本机密码，认证、限流与来源保护保持不变。不要映射公网、反向代理或共享给其他账户。Shiori 账户可见的共享库内容会全部进入此本地库，不按个人书签归属隔离。

0. **本机掩码密码一键启动（推荐个人本机使用）**：通过根目录脚本 `.\start-local.ps1` 启动，仅在当前子进程开启 `ALLOW_COMPATIBLE=1`、`ALLOW_REMOTE=1` 与 `ALLOW_LOCAL_SHORT_PASSWORD=1`（不修改全局环境变量），由 `shiori-ai.exe -prompt-password -allow-local-short-password` 直接在本机控制台以 `*` 掩码读取并二次确认密码，不硬编码、不记录、不通过环境变量传递用户密码。启动后访问 `http://127.0.0.1:8787`，使用用户名 `reader` 与自选密码登录。
1. **本地独立离线模式（免外部模型与 Shiori）**：仅注入 `APP_PASSWORD`（未指定 `AI_PROVIDER` 时自动回退为 `offline`），可使用内置离线摘录与公开网页收藏、目录/标签整理、阅读器与导出。
2. **接入 Shiori 与 Ollama**：在当前进程用可信的凭据管理器注入 `SHIORI_TOKEN`（只读账号的有效 Bearer 值，不带 Bearer 前缀）和 `APP_PASSWORD`，不要写入仓库或命令历史。程序不读取 `.env`，不落盘保存上游令牌或模型密钥，不会自动续期：

```powershell
$env:SHIORI_URL = 'http://127.0.0.1:8080'
$env:AI_PROVIDER = 'ollama'
$env:AI_BASE_URL = 'http://127.0.0.1:11434'
$env:AI_MODEL = 'qwen3:8b'
.\shiori-ai.exe
```

登录后按「同步收藏」或通过界面「设置」弹窗在运行时调整连接配置并执行连接测试（运行时配置仅存于内存，重启恢复为启动环境变量；同地址下留空凭据将保留现有凭据）。真实库位于 `data/library.db`，首次打开旧 V0.1/V0.2 数据库会自动执行无损结构迁移（`PRAGMA user_version` 0 → 1 → 2，启用 WAL、外键检查并补建归一化链接与查询索引）。同步由用户发起，已入队任务在启动后自动恢复。令牌失效后需重新注入或运行时更新。保持一个库对应一个 Shiori 实例和同一授权范围，变更实例或账户前停机并隔离旧库。

- **Ollama 与兼容接口**：Ollama 走 `/api/chat`，接口需支持非流式 JSON。使用 OpenAI 兼容接口时，必须**同时**在启动时设置 `ALLOW_COMPATIBLE=1` 且在运行时配置请求中显式传入 `allow_compatible: true`（后端双重校验），配以 `AI_PROVIDER=compatible`、`AI_BASE_URL=http://127.0.0.1:8000/v1`，按需安全注入 `AI_API_KEY`。程序自动去掉 `AI_BASE_URL` 末尾斜杠后追加 `/chat/completions` 并请求 JSON 对象。例如接入 DeepSeek 官方接口时，接口地址填写 `https://api.deepseek.com` 或 `https://api.deepseek.com/v1`（**不要**带 `/chat/completions`），模型名如 `deepseek-chat`，并勾选「显式启用兼容接口」与「允许远端 HTTPS 连接」。
- **远端连接授权**：默认只允许 `127.0.0.1` 和 `::1`。连接远端 Shiori 或模型服务时，必须**同时**在启动时设置 `ALLOW_REMOTE=1`、使用 `https://` 协议，并在运行时设置中勾选 `allow_remote: true`。客户端拒绝重定向。模型会接收待分析正文（短文 ≤12,000 Unicode 字符单次发送；长文自动按段落、句子、代码块和 Unicode 边界安全分段并汇总，不再静默截断后半部分），内容可能包含敏感信息，不自动脱敏；只使用可信模型与可信传输环境。更换模型路由后旧活跃任务会立即取消，重新同步或重新分析会按新配置执行。
- **长文分段分析与多次调用成本说明**：
  - **短文与离线模式保持不变**：`offline` 与 `demo` 模式仍零模型调用；接入 `ollama` 或 `compatible`（含 DeepSeek）且正文 ≤12,000 Unicode 字符时，保持单次模型调用。
  - **长文安全分段与分层汇总**：正文超过 12,000 Unicode 字符时，按标题、段落、代码块（含围栏代码块自动闭合/重开）、中英文句子与 Unicode 安全边界切分（目标约 7,000 字符/段，上限 8,000 字符/段，段间附最多 240 字符只读衔接上下文与起止位置提示），限制单篇并发 2、单次调用超时 90 秒、单篇总超时 8 分钟、瞬时错误段内最多重试 2 次（400/401/403/404 快速失败）。各段提取完成后按原序去重归并；当分段数 >8 或汇总输入超过 10,000 字符时自动启用分层汇总（Hierarchical Reduce），生成统一中文摘要、核心要点、分类与标签。
  - **上限保护、取消、租约续期与结果保留**：单篇默认上限 24 段 / 32 次模型调用，超出上限时立即中止并给出明确中文提示，绝不静默截断末尾。分析期间每 40 秒自动续期 150 秒任务租约并在取消/改稿/切源时提前终止；支持通过详情页「取消分析」（`POST /api/insights/{id}/cancel`）随时中止。发生分段失败、超限或取消时保留已有有效结果（已有完整摘要或已完成的局部段提取结果），并在界面清晰展示分段进度、调用次数与多次调用成本提示。
- **本地编辑与隐藏**：编辑书签（标题、分类、目录、标签）通过 `alias` 与 `patch` 覆盖层保存，上游重同步不会覆盖本地整理结果；删除上游书签仅在本地移除并写入 `hidden` 表防止下次同步复活，不会改动上游 Shiori。
- **数据安全**：SQLite 明文存储，请限制 `data` 目录的操作系统访问权限。导出的文件、备份与模型服务日志由使用者保管。应用内删除无法撤回已发给模型的数据，也不保证物理擦除。

## 公开网页抓取与安全边界

非演示模式下可通过「新增公开网页」（`POST /api/books`）直接抓取公开文章并入库：

- **SSRF 防护**：仅允许标准 80/443 端口且不含用户凭据的 `http://` 或 `https://` 地址；对 DNS 返回的全部 IP 做公网校验（拦截回环、内网、链路本地、保留段及特殊用途地址），再对已校验的字面 IP 直接拨号；**禁用环境/系统代理**；拒绝 `https` 降级重定向至 `http`，最多允许 5 次重定向并清除 `Referer`；单响应体上限 4 MiB，同时抓取并发上限 3。
- **双栈连通与正文提取**：`fetch.go` 采用 RFC 8305 风格的 Happy Eyeballs 交替并发拨号（IPv6/IPv4 错峰 250ms 竞速，收敛后关闭多余连接），解决双栈站点顺序拨号超时导致的间歇 422；字符集解码支持 HTTP `Content-Type`、长 `<head>` 下的 `<meta charset>`（前 64 KiB）、UTF-8 保护与 GBK/GB18030 解码；正文提取优先 `go-readability/v2`，对短文或结构化极简页面自动降级到 DOM 语义提取（优先 `<article>`/`<main>`），仅当确实为空白或纯客户端渲染壳时返回 422。
- **422 手动兜底保存与正文补录**：当自动抓取返回 422（例如纯 IPv4 禁代理不可直连、登录墙或空白 SPA）时，前端弹窗会给出明确中文原因并提供「改为手动保存 / 粘贴正文」兜底入口；后端 `POST /api/books` 支持 `manual: true` 手动保存（仍严格校验公开 `http(s)` 协议、禁止凭据与私网/回环地址，正文上限 1 MiB 且拒绝非法控制字符），无正文保存为 `waiting_content`，有正文自动进入分析队列；已有条目亦可在编辑弹层随时补录/修改正文并一键触发重新分析。
- **URL 归一化与重复收藏防重**：新增书签前对 URL 做归一化（scheme/host 小写、去默认端口 `:80`/`:443`、去 fragment、去常见追踪参数 `utm_*`/`fbclid`/`gclid`/`spm`/`vd_source` 等、排序其余查询参数、规范尾斜杠），若与本地或上游已同步记录重复，直接返回 `409` 及已有条目信息，前端支持一键跳转定位已有收藏。
- **已知边界**：为守住防 SSRF 底线，抓取器绝不启用系统/环境代理；若本机网络环境对某些纯 IPv4 站点（如部分仅 IPv4 解析且需代理的境外域名）无法直连，仍会超时并返回明确中文 422 原因提示，可通过上述手动兜底流程安全入库。

## 工作机制和限制

- `upstream.go` 逐页 GET `/api/v1/bookmarks?page=N&limit=100`，读取 `Items` / `Total` 后逐条 GET `/{id}/readable` 的 `Content`。不请求原网页。每个响应上限 8 MiB，单请求 90 秒。空字符串进入 `waiting_content`，下次同步再读。无效响应、重复 ID、总数漂移或读失败会令本轮不执行删除，已同步条目保留。只有完整扫描缺失且逐条详情均返回 Shiori 的 JSON 404（`Bookmark not found`）才事务删除。
- `store.go` 采用 SQLite WAL 模式（`synchronous=NORMAL`、`foreign_keys=ON`、`busy_timeout=5000`、`secure_delete=ON`）与单连接写串行化，建立 `status/id`、`folder`、`canonical_url`、`url`、`updated_at` 索引（`user_version=2` 保持兼容）。每条收藏只有一个任务槽，按 URL、标题、正文、模型配置和提示版本去重。两个工作协程原子领取，租期 150 秒并由心跳协程每 40 秒续期与代次校验；支持 `POST /api/insights/{id}/cancel` 实时取消；优雅停机（`Ctrl+C` / `SIGTERM`）时取消上下文、回收进行中租约并执行 `PRAGMA wal_checkpoint(TRUNCATE)`。可重试失败按 5、10、20 秒延迟重试（不可重试的鉴权错误或超限直接标为 `failed`），失败或重新分析时保留已有有效结果。
- `api.go` 使用 SQLite 参数化单遍扫描检索，空白分隔词取交集，覆盖标题、URL、正文、摘要、分类、标签、知识点，并支持 `status`、`category`、`folder`、`tag` 组合筛选（500 条中英混合实机库 HTTP 端到端均值约 6–15 ms）。Markdown 支持单篇导出与选中条目批量合并导出（跳过无正文条目并在导出头与响应头 `X-Export-Count`/`X-Export-Skipped` 反馈），转义标点和 HTML。
- 真实模型结果应人工核对。只解析纯 JSON，不执行网页指令或模型工具，要求 `summary` 含汉字、3 至 5 个不重复标签和 1 至 5 个要点。没有正文 OCR、动态网页渲染、原文归档或标签回写。

## 本地 API

所有路径加 `/api`。错误为 `{"error":"…"}`。列表项含 `id`、`title`、`url`、`summary`、`tags`、`category`、`key_points`、`status`、`error`、`folder`、`local`（不含 `body`）；单条详情额外包含 `body`。

| 方法和路径 | 行为 |
|---|---|
| `GET /search?q=&status=&category=&folder=&tag=&page=1&limit=20` | 返回 `items` 与 `total`，`limit` 1 至 100，越界页保留总数 |
| `GET /catalog` | 返回 `folders`（层级目录）、`tags`、`categories` |
| `GET /stats` | 返回 `total`、六种状态计数、`syncing`、`last_sync_at`、`last_sync_error`、`demo` |
| `GET /insights/{id}` | 单条详情（含正文 `body` 及分析进度/分段元信息 `progress`），缺失返回 404 |
| `POST /insights/{id}/analyze` | 202，重新排队分析（`pending`/`running` 不重复排队，保留已有有效结果直至新结果写入） |
| `POST /insights/{id}/cancel` | 200，立即取消 `pending`/`running` 中的分析任务并终止在途模型请求，保留已有有效结果 |
| `GET /export/{id}.md` | 单篇 UTF-8 Markdown 附件，缺正文返回 422 |
| `POST /export/batch` | 批量导出选中条目的合并 UTF-8 Markdown 附件（按序合并、跳过无正文条目并在导出头与 `X-Export-Count`/`X-Export-Skipped` 反馈，全无正文返回 422） |
| `POST /sync` | 202，触发同步（进行中自动合并） |
| `POST /books` | 抓取公开网页并新增本地书签（需非演示模式）；支持 `manual: true` 手动兜底保存（可选正文）；归一化重复返回 409 及 `duplicate` 信息；抓取失败返回明确中文 422 |
| `POST /books/{id}` | 更新书签本地标题、分类、目录、标签及可选正文补录/修改（支持 `reanalyze: true` 一键触发重新分析） |
| `POST /actions` | 事务执行目录/标签管理及批量操作（`createFolder`/`renameFolder`/`moveFolder`/`deleteFolder`/`renameTag`/`deleteTag`/`move`/`tag`/`untag`/`analyze`/`delete`） |
| `GET /settings` | 返回当前运行模式、连接地址、凭据存在标志及启动授权开关 |
| `POST /settings` | 更新运行时内存配置（校验 `ALLOW_COMPATIBLE` / `ALLOW_REMOTE` 双重授权） |
| `POST /test/{target}` | 测试 `shiori` 或 `model` 连接（204 通过，400 配置无效，422 连接失败） |

状态为 `pending`、`waiting_content`、`running`、`completed`、`failed`、`cancelled`。

## 验证和停用

```powershell
gofmt -l .
go mod verify
go vet ./...
go test ./...
# Windows race 测试另需兼容 MinGW 的 C 工具链及 CGO_ENABLED=1
go test -race ./...
npm.cmd --prefix web test
npm.cmd --prefix web run build
```

Go 测试仅用临时 SQLite 和模拟 HTTP；端到端实机验证使用隔离临时目录与独立 `APP_PORT`，不改动项目既有 `data/`。详细验收结果见 [VALIDATION.md](VALIDATION.md)，工具链记录见 [ENVIRONMENT.md](ENVIRONMENT.md)。

停用时按 `Ctrl+C`，移除当前会话的配置和凭据，必要时撤销上游令牌。停机后完整备份 `data` 目录再变更版本。恢复时使用对应版本的程序、前端和同批备份。原 Shiori 无需数据库回滚。
