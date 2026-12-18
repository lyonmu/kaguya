# AGENTS.md

## 项目与协作

- 个人使用的桌面 AI Agent，模块 `github.com/lyonmu/kaguya`，Go 版本以 `go.mod` 为准。原生宿主与打包覆盖 macOS 14+ 和 Ubuntu 24.04 amd64 本机构建。Ubuntu 的 GNOME 实机验收尚未完成，不扩大已验证的平台范围。React 前端嵌入 Go 二进制，业务 API 不监听端口，默认前缀 `/kaguya/api`。
- 默认中文沟通，提交信息使用 `type(scope): 中文描述`。先理解再修改，沿用现有风格，只做任务所需变更。
- 根目录存在 `.codegraph/` 时，定位和理解代码先用 `codegraph_explore` 或 `codegraph explore`；结果不足时再精确搜索、读取源码。
- 功能与使用说明维护在 `README.md` 和 `README.zh.md`，保持双语结构、功能、命令和技术值一致；以当前实现和真实应用界面为依据，只描述已实现功能，不加入规划或未验证的平台支持。截图必须与描述匹配，不能将旧图作为当前界面证据。

## 架构与约束

- 入口为 `main.go`（Kong CLI）→ `internal/cmd/`（`runDesktop`）→ `internal/router/`、`internal/api/` → `internal/service/`。仅提供原生桌面窗口。
- `internal/desktop/` 的 Wails 原生通道直接调用同进程 Gin。仅系统剪贴板与外部链接使用窄接口，不注册业务 Binding。两端共享初始化和关停流程。Linux 在环境导入、启动日志和开库前取得用户 D-Bus 名称与文件锁，再次启动只激活原窗口。退出时先停止准入，排空后关闭数据库，最后释放实例。
- 聊天编排、历史、标题、指令快照与上下文压缩在 `internal/service/agent/`；模型执行基于 `charm.land/fantasy`，位于 `internal/agent/runtime/`，聊天、测试、标题和压缩统一流式调用，不回退非流式。ChatGPT 授权及令牌轮换位于 `internal/agent/chatgpt/`；配置与用量分析在 `internal/service/system/`；项目管理、文件树和 Git 差异在 `internal/service/project/`。
- `web/src/pages/chat/` 与 `web/src/features/chat/` 承载聊天界面、并发会话状态、SSE 和内容块；项目界面在 `web/src/features/project/`。`web/src/pages/system/` 包含 AI 配置（提供商与模型、MCP 管理）、系统配置和用量分析。模型弹出层保持“提供商 → 模型”，收起显示真实模型名；API 使用本地模型记录 ID。
- `internal/agent/tools/` 提供七个工具工厂，默认通过 `WithTools` 注册 `read/bash/edit/write/grep/find/ls`；`grep/find/ls` 依赖主机 `rg` 与 `fd`，仅 Linux 找不到 `fd` 时尝试 `fdfind`。项目对话使用项目路径作为工作目录，普通对话使用 `~/.kaguya` 作为工作目录（与数据库、日志同级）。普通与项目对话都可使用已启用的 MCP 工具；标题任务不使用工具。续聊目录必须来自数据库项目归属，不接受请求覆盖。
- 项目路径限制在运行用户主目录内，规范化后唯一；删除项目只解除会话归属，不删除历史或主机文件。项目 `@` 文件引用、内容预览和 Git 差异必须复用服务端路径校验、忽略规则和大小限制，不信任前端路径。
- MCP 运行时位于 `internal/agent/mcp/`，配置与动态启停在 `internal/service/system/mcp.go`。支持 `stdio/streamable-http/sse`；新配置默认停用，启用时发现工具，修改启用服务先验证替代连接。停用/删除需关闭连接并取消请求；HTTP 请求保持配置 URL 同源，拒绝跨源重定向与 HTTPS 降级。列表不返回环境变量和认证头，编辑详情含原值，禁止写入日志。
- 文件工具用 `os.Root` 限制工作区；bash 以服务进程权限运行，工作目录不是沙箱。工具副作用立即生效，不随对话取消或数据库回滚而撤销。保持取消/超时终止进程组、输出截断和同文件修改串行；日志不要记录原始命令或文件内容。
- 超长 Bash 输出使用 `global.Id.GenID()` 生成文件 ID，保存到 `/tmp/kaguya/YYYYMMDD/<conversation-id>/bash-<id>.log`；仅当前会话可通过 `read` 读取其输出，保持输出和目录配额。生命周期交给 OS 临时目录机制，不在历史分页或应用关闭时删除。
- `split` 会话每轮从全局指令 Manager 的同一份原子快照一次取得正文、hash 与 version，本轮固定，配置或文件更新在后续轮次生效；全局路径按设置顺序读取，文件名大小写不敏感，不人工限制路径数量或内容合计字节，不截断全局正文。项目根目录 `AGENTS.md` 通过 `os.Root` 读取，保持 256 KiB 上限，在首次成功轮次独立冻结，后续跨重启和压缩复用；NULL 未初始化与空快照必须区分。非空混合快照的旧项目会话保持 opaque `legacy`，不按分隔符拆解、不静默重读，显式升级才归档原文并捕获项目指令；普通旧会话沿动态全局合同迁移。已知模型窗口装不下时明确返回容量错误，未知窗口只报告估算，不承诺无限内存或上下文容量。
- 上下文占用来自最近模型调用，不能用累计消费替代；自动压缩保留原始历史和工具调用/结果配对，成功轮次事务保存续聊快照。摘要用当前聊天模型且不带工具，摘要用量计入本轮；窗口未知时跳过压缩，失败明确报错。聊天重试由 `chat_max_retries` 控制（默认 5，范围 0–20），已输出内容后不重试。
- 启动参数来自 CLI／环境变量，主程序不加载 `config.yml`；提供商、模型和系统提示词保存在数据库中。API Key 在写库前用 `internal/secret` 加密（`enc:v2:`）：密钥优先取 `KAGUYA_SECRET_KEY`，否则由 SQLCipher 主密钥经 HKDF 派生。启动会校验存量记录，旧格式必须先用 `cmd/migrate-provider-secrets` 离线转换；不要恢复运行时就地重写或证书派生密钥。
- `internal/global` 和 `internal/db` 使用包级状态。测试沿用已有初始化与清理模式，插入依赖生成 ID 的记录前必须初始化 `global.Id`，避免并行测试污染共享状态。
- 生成前写入 `running` 占位轮次并节流增量落库；只有 `completed` 轮次进入完整历史与用量，事务提交后才能发送 `done`。断联/超时标 `interrupted`、用户主动停止标 `canceled`、生成错误标 `failed`，都保留已推送内容供展示；未完成轮次的用户提问会按轮次顺序拼回下一轮（对齐 pi：用户消息始终保留，不完整的助手消息过滤），半截助手内容与工具记录不进入上下文。SSE 连接即轮次生命周期，切换会话不关闭连接、轮次继续执行。标题任务独立于聊天上下文与聊天用量。

## 数据与部署

- 关闭窗口仅隐藏。macOS 通过 Dock 或菜单栏恢复，按 `⌘Q` 或菜单退出。Ubuntu 支持普通用户或 root 自己的图形会话，保留用户运行目录归属与锁校验。通过应用列表、Dock 启动器或 `/usr/bin/kaguya` 恢复，按 `Ctrl+Q` 完全退出。Linux 不提供托盘、顶部状态菜单或电源管理，不返回或覆盖存量电源设置。主机须提供 Bash 和项目工具链。`make install` 构建并安装到 `~/.local/bin/<仓库目录名>`，须先创建目标目录。
- 默认数据与密钥在 `~/.kaguya/kaguya.db` / `~/.kaguya/kaguya.key`，不写入应用包。仅全新数据库且未指定密钥路径时自动生成默认密钥；已有数据缺密钥必须报错。备份须退出应用并保留数据库、剩余 WAL/SHM 和密钥，不同时以多个实例打开同一数据库。
- Finder 启动时 `internal/desktop/environment_darwin.go` 尝试通过登录 shell 显式加载 `~/.zshrc`，并导入其中导出的完整环境（5 秒超时）；终端启动沿用已有环境。不要把主机目录或终端环境硬编码进应用。 Ubuntu 启动器用 `KAGUYA_DESKTOP_LAUNCH=1` 触发 Bash/Zsh 交互登录环境导入（5 秒超时），不覆盖配置、HOME、显示与会话变量。
- `make native` 先在 `target/` 下构建固定版本的 C 依赖：macOS 构建 OpenSSL 静态库到 `target/openssl`，再构建 SQLCipher 到 `target/sqlcipher`；两者都以 `MACOSX_DEPLOYMENT_TARGET`（默认 14.0）为部署目标。Ubuntu 默认使用系统 `libssl-dev` 的 `libcrypto.a`，对 WebKit 隐藏静态归档符号。Go 侧固定使用 `github.com/mattn/go-sqlite3`（`USE_LIBSQLITE3`），`modernc.org/sqlite` 仅作为测试用的明文对照引擎。不要重新引入其他数据库驱动。
- 聊天传输为 POST SSE，标题事件为 GET SSE。原生通道中间件校验请求来源。仅 ChatGPT 登录期间临时监听 IPv4 回环随机端口接收 OAuth 回调，不在该端口注册业务路由。

## 构建与验证

| 场景 | 命令 |
| --- | --- |
| Go 测试 | 干净检出先执行 `make frontend`，再执行 `make test`（`go test -race -count=1 ./...`） |
| 前端依赖 | 在 `web/` 执行 `bun install --frozen-lockfile`，不引入其他包管理器锁文件 |
| 前端验证 | 在 `web/` 执行 `bun run test`、`bun run lint`（oxlint）、`bun run build`（TypeScript + Vite） |
| 完整构建 | `make build`：构建并嵌入前端，再输出 `target/<仓库目录名>` |
| 仅后端构建 | `make backend`，需先由 `make frontend` 准备嵌入资源；使用 `production` 构建标签 |
| macOS 应用包 | `make package-macos`（组装 `target/Kaguya.app` 并核对 C 静态库的最低系统版本）、`make dmg-macos`（打包拖拽安装的 `target/Kaguya-<版本>.dmg`）；签名／公证用 `CODESIGN_IDENTITY`、`NOTARY_PROFILE` 驱动 `make sign-macos`／`make notarize-macos`（后者同时公证并 staple 应用包与 DMG） |
| Ubuntu 24.04 amd64 | 依赖见 [中文 README](README.zh.md)。普通用户执行 `make deb`，输出 `target/kaguya_<版本>-<修订号>_amd64.deb`。用 `bash scripts/test-package-deb.sh` 解包自检。修订号由 `DEB_REVISION` 指定，默认 1 |
| 前端开发 | `make build` 后重启桌面应用，使用嵌入资源 |
| Linux 原生流式测试 | 用 `CGO_ENABLED=1 bash scripts/go-sqlcipher.sh test -tags production -c -o ./target/webkit.test ./internal/desktop` 编译，再用普通图形用户执行 `KAGUYA_TEST_WEBKIT=1 dbus-run-session -- ./target/webkit.test`。保留 WebKit 沙箱 |
| 旧凭据迁移 | `CGO_ENABLED=1 bash scripts/go-sqlcipher.sh build -o ./target/migrate-provider-secrets ./cmd/migrate-provider-secrets`，只在数据库副本上执行 |

行为变更补充相应测试，运行受影响部分的验证；失败先定位原因，不削弱测试。纯文档改动检查链接、命令与 `git diff --check`。完成后说明变更、验证结果及未验证项。

## 生成文件

- Ent schema 只在 `internal/ent/schema/` 修改，随后运行 `go generate ./internal/ent`；不要手改生成代码，保留 `generate.go` 中的生成特性。启动自动迁移时使用 `migrate.WithForeignKeys(false)` 不生成外键约束；连接本身的 `_foreign_keys=on` 保持启用，不要混淆两者。
- API 注解变化后同步 `docs/`，生成命令以 `internal/cmd/run.go` 顶部注释为准。Ent 与 Swagger 的受版本控制产物随对应源码更新。
- 不提交凭据、运行数据或构建产物。工具生成的报告、截图等非运行时资料默认不提交；修改、删除或暂存已有此类资料前需有用户授权。
