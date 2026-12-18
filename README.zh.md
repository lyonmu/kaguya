<p align="center">
  <img src="images/kaguya.png" alt="Kaguya" width="120" />
</p>
<p align="center">用于日常对话与本地项目工作的个人桌面 AI Agent</p>
<p align="center">
  <a href="README.md">English</a> |
  <a href="README.zh.md">简体中文</a> ·
  <a href="docs/wiki.md">Wiki</a> |
  <a href="docs/wiki.zh.md">Wiki（中文）</a>
</p>

# Kaguya

**Kaguya** 是我个人使用的桌面 AI Agent：日常对话、本地项目操作、模型配置、MCP 与联网工具、历史记录和 Token 用量集中在一个应用中。后端使用 Go，React 界面随二进制一起打包，数据保存在本机的 SQLCipher 加密数据库中。

桌面应用使用中文界面。macOS 安装包适用于 **Apple 芯片、macOS 14 及以上**。Ubuntu 24.04 可打包 amd64 和 arm64 两种 deb。Linux 窗口仅在 **Ubuntu 24.04.5 LTS、amd64** 的 Xvfb 下测试过，尚未完成 GNOME 46 或 ARM 实机验收。

## 功能

- **工作区**　「全部」可同时搜索项目名称、普通对话和项目对话标题。「项目」和「对话」可分别筛选。左上角切换工作区，侧栏底部可打开偏好设置或选择「跟随系统」「明亮模式」「暗黑模式」。工作区在明亮模式下使用暖白底色，暗黑模式下使用蓝黑底色。首次使用或从旧版双模式升级时，默认随系统外观实时切换，之后在本机记住所选模式。右上角「更多操作」可刷新列表或收起快捷操作。液态玻璃输入区支持按提供商浏览和搜索模型。
- **快捷键**　在对话页按 `Ctrl+K` 聚焦搜索，`Ctrl+B` 切换侧栏，`Ctrl+Shift+O` 新建普通对话。macOS 可用 `⌘` 替代 `Ctrl`。
- **对话**：流式 Markdown 回答、Mermaid 图表、可展开的思考与工具卡片、轮次 Token / 耗时 / 工具调用统计、历史分页，以及切换页面也不会中断的并行会话；标题由持久 FIFO 队列生成，通过事件及重连快照按版本更新，默认标题可明确补生成。
- **本地项目**：在主目录内添加项目，使用内置文件与命令工具，支持文件、目录和项目根目录的分页类型化 `@` 引用、展示准备阶段及实际片段范围的引用详情，以及带文件树和统一 / 分栏 Git 差异的代码浏览器。在代码浏览器内点「引用到对话」可将所选文件加入草稿。失败轮次可在重新确认会话当前项目归属后恢复引用选择；恢复不会发送消息。
- **权限与审批**：普通与项目会话支持三种模式（完全审批 / 自主审批 / 完全访问）；受限模式下 Bash、MCP 和联网工具调用均需审批，自主审批只自动放行可信只读工具，等待上限 10 分钟；拒绝后模型收到结构化错误继续本轮。审计保存关联、哈希与独立执行结果，不保存参数正文；结果无法确认时显示未知，不自动重放。
- **模型与提供商**：支持连接 ChatGPT 套餐。普通提供商可选择 OpenAI Chat、OpenAI Responses 或 Anthropic 协议，从 [models.dev](https://models.dev) 预填并自定义请求路径。聊天、模型测试、标题和上下文压缩均使用流式推理。ChatGPT 模型自动同步，API Key 模型保存前须通过测试。
- **MCP 工具**：支持 `stdio`、`streamable-http`、`sse` 服务，可动态启停，显示运行状态、工具数与失败次数，可设置单服务超时。服务启用且已发现工具时，点击工具数可查看各工具名称和介绍。在支持心跳的 `streamable-http` 会话中，每 10 秒发送一次心跳，允许单次暂时性失败。推送流中断时会尝试续接，工具调用不会自动重放。会话断开后按指数退避自动重连，连续 5 次失败熔断并支持手动重新连接。恢复策略保存失败时停止自动重试，并单独显示存储故障。
- **联网工具**：在 **联网搜索管理** 中统一启用 DeepSeek Search 和 Fetch。支持工具调用的已配置聊天模型均可搜索网页和读取正文。
- **指令**：全局 `AGENTS.md` 动态监听并在后台加载，界面区分已保存与已发布，每轮固定同一份快照，项目指令在首个成功轮次冻结；旧合并快照可显式升级归档。
- **Skill**：在 AI 配置管理 `~/.kaguya/skills/` 和 `~/.agents/skills/`，在项目会话管理项目根下的 `.skill/` 与 `.Skill/`。支持指向 Skill 包目录的多级符号链接，项目内链接的最终目标须在当前项目内。链接包可以启停，不能通过 Kaguya 删除。有效的 Skill 默认启用，模型按需读取正文与资源。输入框的「本会话 Skill」只影响当前会话，普通与项目会话会记住各自的选择，新会话从管理设置开始。全局停用请用 **AI 配置 → Skill 管理**。
- **消息渠道**　通过 iLink 绑定一个微信账号，仅处理经核验的本人私聊文本。微信会话使用完全访问权限，支持 Bash、文件、已启用的 MCP 和 Skill。活动记录区分生成和回发结果，完整历史可在本机只读查看。
- **上下文管理**：上下文占用环、达到阈值自动压缩、未完成轮次可继续执行，失败轮次独立记录摘要准备用量。
- **用量分析**：Token 总量与峰值、最近一年活动热力图、按模型或厂商的用量构成。
- **本地优先**：SQLCipher 数据库、API Key 和 ChatGPT 令牌使用 AES-256-GCM 加密。Desktop 通过原生通道调用业务 API。

## 安装

### macOS · v0.1.0

从 [GitHub Releases](https://github.com/lyonmu/kaguya/releases/tag/v0.1.0) 下载 DMG。本地构建的 Apple 芯片镜像名为 `Kaguya-0.1.0-aarch64.dmg`。打开 DMG，将 `Kaguya.app` 拖入「应用程序」，然后从「应用程序」打开。应用包使用 ad-hoc 签名，本版未做 Apple 公证。

升级时先退出 Kaguya，再替换应用。下次启动会打开原有本地数据库。

### Ubuntu 24.04 本地安装

按下方步骤构建 deb，用 `dpkg --print-architecture` 查看目标机架构。amd64 使用 `Kaguya-0.1.0-X86_64.deb`，arm64 使用 `Kaguya-0.1.0-aarch64.deb`。以下以 amd64 为例。建议用普通用户构建和运行，仅安装软件包时使用管理员权限。

```sh
sudo apt install ./target/Kaguya-0.1.0-X86_64.deb
/usr/bin/kaguya
```

升级前按 `Ctrl+Q` 退出，备份数据库、剩余的 WAL/SHM 和密钥，再安装较高版本。`sudo apt remove kaguya` 和 `sudo apt purge kaguya` 均保留用户数据、密钥和项目。回退前保留当前副本，旧版无法读取迁移后的库时须恢复配套的升级前备份。

## 开始使用

1. 从侧栏底部进入 **偏好设置 → AI 配置 → 提供商与模型**，选择 **连接 ChatGPT**，或点击 **新增提供商** 填写 API Key。ChatGPT 模型会自动出现。使用 API Key 时，在 **模型管理** 中新增模型，先通过 **测试** 再保存。
2. 在 **系统配置** 选择默认对话模型与后台任务模型（用于生成对话标题），需要时同步目录。
3. 点 **返回对话** 开始聊天，或点侧栏的 **新建项目** 添加本机目录。项目名旁的 **＋** 可在该项目中新建对话。进入设置再返回时，当前项目和草稿会保留。

已安装的应用运行时不需要 Go、Bun 或独立数据库服务。模型请求使用你配置的提供商与凭据；项目命令和本地 MCP 服务使用主机上已安装的工具。网页搜索和抓取使用「联网搜索管理」中保存的 DeepSeek API Key。

在 macOS 上，点击红色关闭按钮（×）会隐藏窗口，Kaguya 继续在后台运行。点击 Dock 图标，或点击菜单栏的 Kaguya 图标并选择 **显示主窗口**，即可恢复原窗口。按 `⌘Q` 或选择 **退出 Kaguya** 可完全退出。

菜单栏图标旁的数字表示正在进行的对话数，包括等待工具审批的对话。空闲时数字自动隐藏。点击图标可查看 Kaguya 当前是否正在保持电脑唤醒。菜单中不会显示对话标题或消息内容。

Ubuntu 需要当前用户自己的图形会话、`XDG_RUNTIME_DIR` 和用户 D-Bus。已登录图形桌面的 root 用户也可直接启动。以 root 运行时，Bash 和本地 MCP 服务也拥有 root 权限。

点击 × 会隐藏窗口，任务继续运行。通过应用列表、Dock 启动器或再次执行 `/usr/bin/kaguya` 可唤回原窗口。第二次启动只请求激活，修改启动参数前请先在窗口内按 **`Ctrl+Q` 完全退出**。Linux 没有托盘、顶部状态图标或电源设置，系统挂起期间无法保证持续联网。

### 长会话与自动压缩

在 **系统配置** 中设置 **会话压缩比例（%）** 和 **聊天最大重试次数**。模型窗口已知时，Kaguya 会在每次模型调用前检查上下文预算。达到阈值后，当前模型会分段整理早期记录，对话中会显示分段和重试进度。图片编码不参与文本估算，也不会发给摘要模型。原始历史保留附件，摘要只记录附件标记和随附文字。

遇到临时故障时，Kaguya 只重试当前摘要分片或尚未输出内容的模型步骤。失败轮次显示的摘要用量按调用累计，可能超过单次上下文占用。可以在原会话中继续提问。后续请求保留未完成轮次的提问，排除不完整的回答和工具记录。已执行的操作仍可能生效，继续前请核对文件等实际状态。

### 使用 ChatGPT 套餐

在 **连接 ChatGPT** 中填写提供商名称，点击 **使用 ChatGPT 继续**，在系统浏览器中登录并授权套餐使用。Kaguya 会自动获取该账户的可用模型，可直接在对话或 **系统配置** 中选择。刷新列表不会发送模型测试消息，也不会更改已选的默认模型。此连接固定使用 OpenAI Responses，无需安装 Codex CLI。可用模型和额度取决于账户及工作区权限。

聊天、标题生成、上下文压缩和已绑定的自动任务都可能消耗套餐额度或获准使用的积分。**管理 ChatGPT 用量** 会打开 [ChatGPT 用量设置](https://chatgpt.com/settings/usage)。Kaguya 的 Token 统计仅反映本地记录。达到套餐限额时，本次请求停止，不会自动切换账户或改用 API Key。

在 macOS 上，ChatGPT 登录、续期和模型请求优先使用 `HTTPS_PROXY`，未设置时跟随系统手动配置的 HTTPS 或 SOCKS 代理。`NO_PROXY` 仍然生效。Kaguya 不执行 PAC 脚本。若授权失败并显示 HTTP 403，请根据提示检查网络、地区或账户权限。

在 **套餐账户** 中可以刷新模型、重新登录或退出。退出会停止该账户的在途请求并清除本地令牌，保留模型与历史。若远端撤销未确认，请在 ChatGPT 设置中断开连接。要使用其他账户，请单独创建提供商。

### 保持电脑唤醒（macOS 桌面端）

在 **系统配置 → 电源管理** 选择模式和供电策略，保存后立即生效。默认**关闭**，启用后默认仅在接通电源时生效。选择「使用电池时也开启」会增加耗电量。

- **关闭**遵循系统的休眠设置。
- **自动**在普通、项目或消息渠道会话执行任务时防止电脑因闲置而休眠，包括等待工具审批的时间。最后一个任务结束 30 秒后恢复，期间有新任务会继续保持唤醒。
- **始终开启**在 Kaguya 运行期间保持电脑唤醒，适用于需要持续接收微信消息的场景。

锁屏和显示器熄灭不受影响。合盖、手动选择睡眠或电量过低仍可能使电脑休眠。仅接电模式下拔掉电源会立即停止保持唤醒。

## 文档

Wiki 中的截图来自 macOS v0.1.0，仅供了解旧版布局。

| 语言 | Wiki |
| --- | --- |
| English | [docs/wiki.md](docs/wiki.md) |
| 简体中文 | [docs/wiki.zh.md](docs/wiki.zh.md) |

## 构建

两端均使用 [go.mod](go.mod) 指定的 Go 版本和 Bun。macOS 在本机编译，还需 Make、Git、Xcode Command Line Tools、Tcl、pkg-config、curl 和 Perl，可用 `brew install pkgconf tcl-tk` 安装部分依赖。macOS 最低部署版本为 14.0。

```sh
git clone https://github.com/lyonmu/kaguya.git
cd kaguya
# macOS
make package-macos      # 组装 target/Kaguya.app
make dmg-macos          # 打包 target/Kaguya-<版本>-aarch64.dmg
```

在 Ubuntu 24.04 的仓库根目录执行以下命令。`make deb` 构建一次前端，分别生成 amd64 和 arm64 安装包。`DEB_REVISION` 仅影响 apt 使用的包内版本。相同应用版本重新打包成功后会替换同名文件。

```sh
sudo apt update
sudo apt install build-essential git curl ca-certificates pkg-config openssl libssl-dev tcl \
  libgtk-4-dev libwebkitgtk-6.0-dev libsoup-3.0-dev libglib2.0-dev libx11-dev \
  dpkg-dev desktop-file-utils imagemagick ripgrep fd-find clang lld llvm
make deb
bash scripts/test-package-deb.sh
```

只构建一种架构时，使用 `make deb GOARCH=amd64` 或 `make deb GOARCH=arm64`。单包自检示例为 `GOARCH=amd64 bash scripts/test-package-deb.sh`。仅构建本机架构时可省略 Clang、LLD 和 LLVM。跨架构构建通过 apt 下载并解包目标架构的 Ubuntu 开发库，在 `target/deb-<架构>/` 下缓存，使用 QEMU 检查动态依赖和版本。如果未安装 `qemu-user-static`，脚本会通过 apt 下载并在同一目录提取所需的模拟器。运行 `make clean` 会清除整个 `target/`，下次构建会重新下载依赖。

| 命令 | 说明 |
| --- | --- |
| `make build` | 构建并嵌入前端，输出 `target/<仓库目录名>` |
| `make backend` / `make frontend` | 仅后端构建 / 准备嵌入资源 |
| `make native` | 构建固定版本 SQLCipher 静态库。macOS 构建固定版本 OpenSSL，Ubuntu 使用 `libssl-dev` 中的 `libcrypto.a` |
| `make install` | 安装 CLI 到 `~/.local/bin/<仓库目录名>` |
| `make test` | `go test -race -count=1 ./...` |

签名与公证由 `CODESIGN_IDENTITY`、`NOTARY_PROFILE` 配合 `make sign-macos` / `make notarize-macos` 完成；普通打包目标只施加 ad-hoc 签名。

## 启动桌面应用

```sh
./target/kaguya
```

桌面窗口通过 Wails 原生资源通道调用 Go 服务，业务 API 不监听端口。仅在发起 ChatGPT 登录时，Kaguya 临时监听 `127.0.0.1` 随机端口接收浏览器回调，登录结束、取消或 5 分钟超时后关闭。

`--router-prefix`（`-r`，默认 `/kaguya/api`）仅指定进程内 API 前缀。现在各层统一拒绝根路径、空段、尾斜杠、单点段、连续两个点、保留路径及其子路径。每段只允许 ASCII 字母、数字和 `._~-`，旧配置中的空格、百分号、冒号和非 ASCII 字符会导致启动失败。

**旧版迁移**　应用仅提供桌面窗口。请先停用旧服务及其代理转发，备份数据和密钥，再用相同的数据库和密钥配置启动桌面应用。`--web`、`--web-channels`、`--host`、`--port`、`-p` 和 `--trusted-host` 会报未知参数，`KAGUYA_WEB_CHANNELS` 不再生效。已移除独立浏览器和 Docker 服务部署入口。

## 微信消息渠道

1. 在 **偏好设置 → 消息渠道 → 微信** 点击 **扫码接入**，用本人微信扫码并确认。选择支持工具调用的回复模型，核对脱敏账号后在本机点击 **确认连接**。
2. 让 Kaguya 保持运行。在微信发来第一条符合条件的私聊后，Kaguya 会建立独立会话。文件工具使用 `~/.kaguya` 工作区。**Bash 以运行 Kaguya 的本机用户权限执行，工作目录不限制命令的访问范围，执行前不会逐次询问。** 仅在你控制的设备和账号上启用。
3. 在 **回复设置** 可切换模型或调整当前会话 Skill。**恢复默认 Skill** 清除本次会话的停用项，保留上下文和回复模型。重新授权或重启应用也会清除停用项。切换页面、断线重连或暂停后恢复会保留选择。
4. 暂停后需手动恢复。解除绑定会清除本机凭据，保留历史。已执行的操作不会撤销。“已发送”表示接口返回成功，不代表已读。缺少回执时显示“已提交 · 无回执”，发送结果不明时显示“发送结果待确认”。两种情况都不会自动重发。在微信核对后，可在 **活动记录** 中点 **标记已收到**，仅更新本机记录。授权失效时用原账号重新扫码。

页面可见时，渠道概览和活动记录每 3 秒刷新，微信会话预览每 2 秒刷新。只读对话每 3 秒检查新消息，当前页显示生成中的回复时每秒刷新。查看旧页时会保留阅读位置。切换页面或隐藏窗口后，相应轮询暂停，微信收发继续。普通聊天和项目聊天不额外轮询微信消息。

微信的上下文占用仅在 **回复设置 → 会话上下文** 显示。页面可见时每 5 秒刷新一次，百分比按最近完成轮次的用量和有效窗口（模型窗口 × 系统压缩阈值）计算。自动压缩后仍在原会话中继续，历史里会标记压缩发生的轮次。手动选择 **开启新会话** 后，下一条微信消息从空白上下文开始，Skill 恢复默认设置，旧会话保留供只读查看。

消息渠道默认可用，绑定后请保持桌面应用运行。

## 本地数据与备份

| 项目 | 位置 |
| --- | --- |
| 数据库 | `~/.kaguya/kaguya.db`（SQLCipher，WAL） |
| ChatGPT 安装标识 | 数据库同目录下的 `chatgpt-host-id`，首次登录时生成，换机时由新主机生成 |
| 数据库密钥 | `~/.kaguya/kaguya.key` |
| 覆盖项 | `--db.path` / `DB_PATH`、`--db.key-file` / `DB_KEY_FILE`、`--secret-key` / `KAGUYA_SECRET_KEY` |

备份时先退出应用，再复制数据库与剩余 WAL/SHM 文件，密钥单独妥善保存。丢失密钥即无法解密数据。不要让多个实例同时打开同一数据库。API Key 和 ChatGPT 令牌使用 AES-256-GCM（`enc:v2:`），旧格式凭据需用 [cmd/migrate-provider-secrets](cmd/migrate-provider-secrets/) 离线迁移。

数据库锁等待上限为 1 秒，进程内写入由单连接串行化；出现竞争写入时返回数据库错误，避免锁等待阻塞关停 5 秒。这不代表允许多个应用实例共用数据库。

## 开发

```sh
make frontend
make test                  # Go race 测试
cd web
bun install --frozen-lockfile
bun run test && bun run lint && bun run build
```

前端改动后执行 `make build` 并重启桌面应用。修改 `internal/ent/schema/` 后执行 `go generate ./internal/ent`。协作与验证约定见 [AGENTS.md](AGENTS.md)，生成的 Swagger 文档在 [docs/](docs/)。

## 名称与许可

Kaguya 取自辉夜姬（かぐや姫），也呼应《龙族》中日本分部的 AI 系统。

[MIT](LICENSE)。
