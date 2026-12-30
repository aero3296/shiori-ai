# 本项目验证环境

2026-12-30，Windows amd64。独立根目录 `E:\Dev\Projects\shiori-ai`。正式可执行文件 `shiori-ai.exe` 使用项目相对路径 `web/dist` 和 `data`，默认监听 `127.0.0.1:8787`（支持 `APP_PORT` 环境变量覆盖端口，仍仅绑定 IPv4 回环）。未修改系统 PATH 或全局环境变量。

- Go 1.26.12，模块最低 Go 1.25.0，`modernc.org/sqlite` 1.39.0，`codeberg.org/readeck/go-readability/v2` 2.1.3，`golang.org/x/net` 0.48.0
- Windows `-race` 使用 LLVM-MinGW 20261215 UCRT x86_64，Clang 23.1.8
- Node.js 24.18.0，npm 11.16.0（位于 `E:\Dev\Tools\Nodejs`），依赖锁定见 `web/package-lock.json`
- 无头浏览器三视口端到端验证使用 `playwright-core` 1.66.1 与本机 Google Chrome（`C:\Program Files\Google\Chrome\Application\chrome.exe`）
- 本次构建与 `-race` 验证使用的 Go SDK、LLVM 与模块缓存均位于 E 盘隔离临时目录（`E:\Dev\Temp\shiori-ai-0b83` 下的 `sdk\go`、`llvm`、`gp`、`gc`），仅限构建/测试子进程临时引入；最终产出的 `shiori-ai.exe` 与 `web/dist` 运行时不依赖任何临时目录。
