<p align="center">
  <img src="images/kaguya.png" alt="Kaguya" width="120" />
</p>
<p align="center">A personal desktop AI Agent for everyday conversations and local projects</p>
<p align="center">
  <a href="README.md">English</a> |
  <a href="README.zh.md">简体中文</a> ·
  <a href="docs/wiki.md">Wiki</a> |
  <a href="docs/wiki.zh.md">Wiki（中文）</a>
</p>

# Kaguya

**Kaguya** is my personal desktop AI Agent: everyday conversations, local project work, model configuration, MCP and web tools, history, and token usage in one application. The backend uses Go, the React interface ships inside the binary, and data is stored locally in a SQLCipher-encrypted database.

The desktop interface is in Chinese. The Mac package requires **Apple silicon and macOS 14 or later**. Ubuntu 24.04 packaging produces amd64 and arm64 debs. Linux window tests have run only on **Ubuntu 24.04.5 LTS, amd64** under Xvfb. GNOME 46 and ARM hardware testing are still pending.

## Features

- **Workspace** — Search project names and both ordinary and project conversation titles under **全部**, or filter separately under **项目** and **对话**. Switch workspaces at the top left. Open preferences or choose **跟随系统** (System), **明亮模式** (Light) or **暗黑模式** (Dark) at the bottom of the sidebar. The workspace uses a solid warm white in light mode and a blue-black background in dark mode. New installations and upgrades from the two-mode version follow system appearance changes automatically. Kaguya remembers subsequent choices on this device. Use **更多操作** at the top right to refresh lists or collapse quick actions. The Liquid Glass composer lets you browse and search models by provider.
- **Shortcuts** — In chat, use `Ctrl+K` to focus search, `Ctrl+B` to toggle the sidebar and `Ctrl+Shift+O` to start an ordinary conversation. On macOS you can use `⌘` in place of `Ctrl`.
- **Conversations**: streaming Markdown answers, Mermaid diagrams, expandable reasoning and tool cards, per-turn tokens / duration / tool-call counts, paginated history, and concurrent sessions that keep running while you switch; titles come from a persistent FIFO queue and merge by revision through events and reconnect snapshots, with an explicit action to generate a missing title.
- **Local projects**: add a project under your home directory and use built-in file and command tools, `@` file, directory, and project-root references with a paged typed candidate list, reference details showing preparation state and actual excerpt ranges, and a code browser with file tree and unified / split Git diffs. Choose **引用到对话** in the code browser to add the selected file to the draft. Failed turns can restore reference selections after checking the conversation's current project association; restoring does not send a message.
- **Permissions and approvals**: three modes for ordinary and project conversations (full approval, auto approval, full access). Bash, MCP, and web tool calls require approval in restricted modes; auto approval exempts only trusted read-only tools. The wait window is 10 minutes, and structured denials let the model continue. Audits retain associations, hashes, and separate execution results rather than arguments; unconfirmed results stay unknown and are never replayed automatically.
- **Models and providers**: connect a ChatGPT plan or configure OpenAI Chat, OpenAI Responses, or Anthropic with catalog prefill from [models.dev](https://models.dev) and custom request paths. Chat, model tests, titles, and compaction all use streaming inference. ChatGPT models sync automatically. API-key models must pass a test before saving.
- **MCP tools**: `stdio`, `streamable-http`, and `sse` services with dynamic enable / disable, runtime status, tool and failure counts, and per-service timeouts. Click the tool count for an enabled service with discovered tools to see their names and descriptions. For `streamable-http` sessions that support ping, Kaguya sends a heartbeat every 10 seconds and tolerates one transient failure. It attempts to resume interrupted event streams without replaying tool calls. Dropped sessions trigger automatic reconnection with exponential backoff, with a circuit breaker after five consecutive failures and manual reconnect. Recovery-state storage failures stop automatic retries and are shown separately.
- **Web tools**: enable DeepSeek Search and Fetch together under **联网搜索管理**. Any configured chat model with tool calling can search the web and retrieve page text.
- **Instructions**: globally watched `AGENTS.md` files loaded in the background with a visible publication status and served from one snapshot per turn, project instructions frozen on the first successful turn, and explicit upgrade for merged legacy snapshots.
- **Skills**: manage `~/.kaguya/skills/` and `~/.agents/skills/` in AI configuration, and project-root `.skill/` and `.Skill/` in project chats. Package directories can be symlinks, including chains of links. Project links must resolve inside the project. Linked skills can be enabled or disabled but cannot be deleted through Kaguya. Valid skills are enabled by default. The model loads instructions and resources on demand. **本会话 Skill** in the composer affects only that conversation. Ordinary and project chats remember their own exclusions. New chats start from the management settings. Use **AI 配置 → Skill 管理** to disable a skill globally.
- **Message channels** · Connect one WeChat account over iLink. Only verified direct text messages from the account owner are processed. WeChat conversations have full access to Bash, files, enabled MCP tools and skills. Activity distinguishes generation from delivery. Full history is available locally in read-only mode.
- **Context management**: context-occupancy ring, automatic compaction at a configurable threshold, continuation of unfinished turns, and separate preparation-usage audits for failed turns.
- **Usage analytics**: token totals and peaks, a one-year activity heatmap, and composition by model or provider.
- **Local-first data**: SQLCipher database, AES-256-GCM encryption for API keys and ChatGPT tokens, and a native channel for Desktop API calls.

## Install

### macOS · v0.1.0

Download the DMG from [GitHub Releases](https://github.com/lyonmu/kaguya/releases/tag/v0.1.0). Local Apple silicon builds produce `Kaguya-0.1.0-aarch64.dmg`. Open the DMG, drag `Kaguya.app` into `Applications`, and open it from there. The app bundle is ad-hoc signed. This release has no Apple notarization.

When upgrading, quit Kaguya before replacing the app. On the next launch it opens the existing local database.

### Local installation on Ubuntu 24.04

Build the deb as described below. Run `dpkg --print-architecture` on the target machine. Use `Kaguya-0.1.0-X86_64.deb` for amd64 or `Kaguya-0.1.0-aarch64.deb` for arm64. The example uses amd64. We recommend building and running as a regular user and using administrator privileges only to install packages.

```sh
sudo apt install ./target/Kaguya-0.1.0-X86_64.deb
/usr/bin/kaguya
```

Before upgrading, quit with `Ctrl+Q`, back up the database, remaining WAL/SHM files and key, then install the higher version. Both `sudo apt remove kaguya` and `sudo apt purge kaguya` leave user data, keys and projects in place. Save a copy before rolling back and restore the matching pre-upgrade backup if the old version cannot read the migrated database.

## Getting started

1. At the bottom of the sidebar, open **偏好设置 → AI 配置 → 提供商与模型**, choose **连接 ChatGPT** or use **新增提供商** to enter an API key. ChatGPT models appear automatically. For an API-key provider, add a model under **模型管理** and pass **测试** before saving.
2. In **系统配置**, pick a default chat model and a background-task model (used for conversation titles), and sync the catalogs if needed.
3. Click **返回对话** to chat, or use **新建项目** in the sidebar to add a local directory. Click **＋** next to a project to start a conversation there. The current project and draft stay in place when you return from settings.

An installed application needs neither Go, Bun, nor a separate database service. Model requests use your configured providers and credentials; project commands and local MCP services use tools installed on the host. Web search and page retrieval use the DeepSeek API key saved under **联网搜索管理**.

On macOS, clicking the red close button (×) hides the window and keeps Kaguya running in the background. Click the Dock icon or choose **显示主窗口** from the Kaguya menu bar icon to restore the same window. Press `⌘Q` or choose **退出 Kaguya** to quit.

The number beside the menu bar icon counts active conversations, including those waiting for tool approval. It disappears when idle. Click the icon to see whether Kaguya is currently keeping the Mac awake. The menu shows no conversation titles or message content.

Ubuntu requires the current user’s own graphical session, `XDG_RUNTIME_DIR` and session D-Bus. You can also launch Kaguya directly from a root desktop session. When Kaguya runs as root, Bash and local MCP services also run with root privileges.

Clicking × hides the window while tasks continue. Launch Kaguya again from the app list, a Dock launcher or `/usr/bin/kaguya` to restore the same window. A second launch only requests activation. **Press `Ctrl+Q` in the window to quit** before changing launch options. Linux has no tray, top bar indicator or power settings. Network activity may stop during system sleep.

### Long conversations and automatic compaction

Set **会话压缩比例（%）** and **聊天最大重试次数** in **系统配置**. When the model window is known, Kaguya checks the context budget before each chat step. At the threshold, the current model summarizes earlier messages in fragments. Chat shows the current fragment and retry progress. Image encodings are excluded from text estimates and summary requests. The original history retains attachments. The summary input includes attachment markers and accompanying text.

On transient failures, Kaguya retries only the current summary fragment or a model step that has emitted no content. Summary usage shown on failed turns adds up across calls and can exceed the context used by a single request. You can continue in the same conversation. Later requests retain questions from unfinished turns and exclude partial answers and tool records. Check files and other affected resources before continuing because tool actions may already have taken effect.

### Using a ChatGPT plan

Under **连接 ChatGPT**, enter a provider name, select **使用 ChatGPT 继续**, and sign in and authorize plan usage in your browser. Kaguya loads the account’s available models automatically. Choose one directly in chat or in **系统配置**. Refreshing the list sends no model test and keeps your existing default selection. This connection uses OpenAI Responses and requires no Codex CLI installation. Available models and limits depend on your account and workspace permissions.

Chat, title generation, compaction, and assigned automated tasks may consume plan usage or authorized credits. **管理 ChatGPT 用量** opens [ChatGPT usage settings](https://chatgpt.com/settings/usage). Kaguya’s token counts reflect local records only. A plan limit stops the request without automatically switching accounts or using an API key.

On macOS, ChatGPT sign-in, token refresh, and model requests use `HTTPS_PROXY` when set. Otherwise, they follow the system’s manual HTTPS or SOCKS proxy settings. `NO_PROXY` still applies. Kaguya does not execute PAC scripts. For an HTTP 403 during authorization, follow the message to check your network, region, or account permissions.

Open **套餐账户** to refresh models, sign in again, or sign out. Signing out stops requests in progress for that account and clears local tokens while keeping models and history. If revocation is unconfirmed, disconnect the app in ChatGPT settings. Create a separate provider to use another account.

### Keeping your Mac awake (Desktop)

Choose a mode and power source under **系统配置 → 电源管理**. Changes take effect when you save. The default is **Off**. Once enabled, the feature applies only while plugged in unless you select **使用电池时也开启**, which can drain the battery faster.

- **Off (关闭)** follows the system sleep settings.
- **Auto (自动)** prevents idle sleep during ordinary, project, and message channel turns, including time spent waiting for tool approval. Kaguya releases the request 30 seconds after the last turn ends unless another turn starts.
- **Always (始终开启)** keeps your Mac awake while Kaguya is running, including when waiting for incoming WeChat messages.

The screen can still lock or turn off. Closing the lid, choosing Sleep, or running low on battery can still put the Mac to sleep. In plugged-in-only mode, Kaguya releases the request immediately when unplugged.

## Documentation

The wiki screenshots illustrate the earlier macOS v0.1.0 layout.

| Language | Wiki |
| --- | --- |
| English | [docs/wiki.md](docs/wiki.md) |
| 简体中文 | [docs/wiki.zh.md](docs/wiki.zh.md) |

## Building

Use the Go version in [go.mod](go.mod) and Bun for both platforms. Build macOS packages natively with Make, Git, Xcode Command Line Tools, Tcl, pkg-config, curl and Perl. Install pkg-config and Tcl with `brew install pkgconf tcl-tk`. The macOS deployment target is 14.0.

```sh
git clone https://github.com/lyonmu/kaguya.git
cd kaguya
# macOS
make package-macos      # assemble target/Kaguya.app
make dmg-macos          # package target/Kaguya-<version>-aarch64.dmg
```

Run the following from the repository root on Ubuntu 24.04. `make deb` builds the frontend once and produces separate amd64 and arm64 packages. `DEB_REVISION` only affects the internal version used by apt. A successful rebuild of the same application version replaces the file.

```sh
sudo apt update
sudo apt install build-essential git curl ca-certificates pkg-config openssl libssl-dev tcl \
  libgtk-4-dev libwebkitgtk-6.0-dev libsoup-3.0-dev libglib2.0-dev libx11-dev \
  dpkg-dev desktop-file-utils imagemagick ripgrep fd-find clang lld llvm
make deb
bash scripts/test-package-deb.sh
```

To build one architecture, run `make deb GOARCH=amd64` or `make deb GOARCH=arm64`. To test one package, use e.g. `GOARCH=amd64 bash scripts/test-package-deb.sh`. Native-only builds can omit Clang, LLD and LLVM. Cross builds download and extract Ubuntu development libraries for the target architecture with apt, cache them under `target/deb-<arch>/`, and use QEMU to check dynamic dependencies and the program version. If `qemu-user-static` is missing, the script downloads it via apt and extracts the emulator into the same directory. `make clean` removes all of `target/` so the next build downloads the dependencies again.

| Command | Description |
| --- | --- |
| `make build` | Build and embed the frontend, output `target/<repo directory name>` |
| `make backend` / `make frontend` | Backend-only build / prepare embedded assets |
| `make native` | Build pinned SQLCipher. macOS builds pinned OpenSSL. Ubuntu uses `libcrypto.a` from `libssl-dev` |
| `make install` | Install the CLI entry at `~/.local/bin/<repo directory name>` |
| `make test` | `go test -race -count=1 ./...` |

Distribution signing and notarization use `CODESIGN_IDENTITY` and `NOTARY_PROFILE` with `make sign-macos` / `make notarize-macos`; ordinary packaging applies an ad-hoc signature only.

## Launch the desktop app

```sh
./target/kaguya
```

The desktop window calls Go services through Wails’ native asset channel. The Desktop API has no listening port. Only during ChatGPT sign-in, Kaguya opens a random port on `127.0.0.1` for the browser callback. The listener closes on completion, cancellation, or a five-minute timeout.

`--router-prefix` (`-r`, default `/kaguya/api`) sets the in-process API prefix. All layers now reject the root path, empty segments, trailing slashes, single-dot segments, consecutive dots, reserved paths and their descendants. Segments accept only ASCII letters, digits and `._~-`. Old values containing spaces, percent signs, colons or non-ASCII characters fail at startup.

**Migrating from Web mode**  Stop the old service and remove its proxy forwarding. Back up your data and key, then start the desktop app with the same database and key settings. The CLI rejects `--web`, `--web-channels`, `--host`, `--port`, `-p` and `--trusted-host`. `KAGUYA_WEB_CHANNELS` has no effect. Standalone browser and Docker service deployments have been removed.

## WeChat message channel

1. Open **偏好设置 → 消息渠道 → 微信** and choose **扫码接入**. Scan and approve with your own WeChat account. Select a model that supports tool calls, verify the masked account and choose **确认连接** locally.
2. Keep Kaguya running. The first eligible direct message starts a separate conversation. File tools use the `~/.kaguya` workspace. **Bash runs as the local user running Kaguya, can access paths outside the working directory and does not prompt before each command.** Enable this only on devices and accounts you control.
3. In **回复设置**, change the model or adjust skills for this conversation. **恢复默认 Skill** clears local skill exclusions and keeps the current context and reply model. Reauthorizing or restarting also clears exclusions. Switching pages, reconnecting after a network outage, and pausing and resuming preserve your choices.
4. Resume manually after pausing. Unbinding clears local credentials and retains history. Completed actions cannot be undone by stopping the connection. “已发送” means the API reported success, without implying a read receipt. “已提交 · 无回执” means the request succeeded at the HTTP level without an explicit receipt. “发送结果待确认” means the outcome is unknown. Neither state triggers a resend. After checking WeChat, choose **标记已收到** in **活动记录** to update the local record only. Scan again with the original account if authorization expires.

While visible, the channel overview and activity log refresh every three seconds and the WeChat preview every two seconds. Read-only conversations check for new messages every three seconds, switching to once a second while a reply is generating on the current page. Reading an older page preserves your position. Switching pages or hiding the window pauses polling for that view while WeChat continues to receive and send messages. Ordinary and project chats do not poll for WeChat messages.

WeChat context usage appears only under **回复设置 → 会话上下文** and refreshes every five seconds while the page is visible. The percentage compares the latest completed turn’s context usage with the effective window (model window × system compaction threshold). Automatic compaction keeps the conversation going and marks the affected turn in history. Choose **开启新会话** to start the next WeChat message with empty context and default skills. The previous conversation remains available in read-only mode.

Message channels are available by default. Keep the desktop app running after binding.

## Local data and backups

| Item | Location |
| --- | --- |
| Database | `~/.kaguya/kaguya.db` (SQLCipher, WAL) |
| ChatGPT installation ID | `chatgpt-host-id` next to the database, generated at first sign-in and separately on each new host |
| Database key | `~/.kaguya/kaguya.key` |
| Overrides | `--db.path` / `DB_PATH`, `--db.key-file` / `DB_KEY_FILE`, `--secret-key` / `KAGUYA_SECRET_KEY` |

Quit the application, then copy the database plus any remaining WAL/SHM files and keep the key separately and securely. Losing the key makes the data unreadable. Never open the same database in multiple instances. API keys and ChatGPT tokens use AES-256-GCM (`enc:v2:`), and legacy credentials require the offline migration tool in [cmd/migrate-provider-secrets](cmd/migrate-provider-secrets/).

Database lock waits are limited to 1 second; writes within the process use a single connection. A competing writer returns a database error instead of blocking shutdown for 5 seconds. This does not permit multiple application instances to share a database.

## Development

```sh
make frontend
make test                  # Go race tests
cd web
bun install --frozen-lockfile
bun run test && bun run lint && bun run build
```

Run `make build` and restart the desktop app after frontend changes. After changing schemas in `internal/ent/schema/`, run `go generate ./internal/ent`. See [AGENTS.md](AGENTS.md) for collaboration and validation conventions, and [docs/](docs/) for the generated Swagger documentation.

## Name and license

Kaguya takes its name from Kaguya-hime (辉夜姬), also echoing the Japanese branch's AI system in *Dragon Raja* (《龙族》).

[MIT](LICENSE).
