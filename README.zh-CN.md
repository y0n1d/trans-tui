[English](README.md) | [简体中文](README.zh-CN.md)

# trans-tui

轻量级、按需启动的终端翻译工具，内置交互式 Bubble Tea TUI、Unix socket 单实例 IPC、stdin 管道以及严格解耦的可选扩展模块。

`trans-tui` 坚持 **最小核心 + 可选模块化扩展** 的设计理念：

- **最小核心**：只需一个纯 Go 二进制（`trans-tui`）加上任意在线翻译 Provider 的 API key。无需后台守护进程、无需 Python 环境、无需 OCR/TTS 组件，也无需大而全的一键安装器。
- **可选扩展**：OCR（`trans-ocr`）、本地英文朗读（`[tts]`）、离线翻译与自动降级（`contrib/setup-argos.sh` + `contrib/argos-translate.sh`，或对接 `llama-server` / Ollama 等无密钥本地大模型）以及 Wayland 合成器辅助脚本（`contrib/`）均可按需独立启用。

## 功能特性

- **终端优先** — 在任何终端模拟器中运行（foot、kitty、alacritty 等）
- **Bubble Tea TUI** — 交互式界面，支持回滚历史、卡片锁定与鼠标选择
- **单实例** — 多次调用通过 Unix socket IPC 共享同一个 TUI 窗口
- **stdin 管道** — `echo "text" | trans-tui`，方便脚本和管道使用
- **交互式输入** — `trans-tui -i` 在 TUI 中打开输入面板
- **鼠标选择与剪贴板** — 拖拽选中原文、译文或 OCR 文本松手即通过 OSC52（`stderr`，兼容 SSH）自动复制；单击锁定卡片配合 `c`（`copy_record`）复制
- **可插拔 Provider** — 支持 OpenAI 兼容（含无密钥本地服务）、Google Translate、DeepL、LibreTranslate、本地 `command` 以及自动降级 `[provider.fallback]`
- **自动语言检测** — 中文输入翻译为英文，其他语言翻译为中文
- **行内翻译指令** — 在 TUI 手动输入或 CLI 位置参数后追加 `| <目标语言/指令>`，按需覆盖目标语言或附加 LLM 翻译要求（可配置分隔符、输入实时预览、仅在线生效并在离线降级时安全忽略）
- **可选模块化扩展** — 独立 OCR 命令行工具（`trans-ocr`）、外部本地英文朗读钩子（`[tts]`）、离线 Argos / 本地大模型降级，以及可选 Wayland 合成器脚本

## 最小核心与可选扩展

最小可用安装仅需 `trans-tui` 二进制和任意在线 Provider（如 OpenAI 兼容、DeepL 或 Google Translate）的 API key。其余能力均为解耦的可选扩展：

| 可选扩展 | 入口 | 作用 | 额外依赖 |
|----------|------|------|----------|
| **OCR（`trans-ocr`）** | `cmd/trans-ocr` | 独立 CLI，从图片文件或二进制 stdin 提取文本并管道传入 `trans-tui` / `trans-tui --display` | 百度 OCR 凭据（`BAIDU_OCR_API_KEY`、`BAIDU_OCR_SECRET_KEY`） |
| **本地英文朗读（`[tts]`）** | `[tts].command` + `.` / `。` | 将英文文本通过 stdin 交给用户指定的外部 TTS 命令；独占且可随时打断；仓库不捆绑个人桌面 TTS 脚本 | 任意从 stdin 读取文本的本地 TTS 命令/脚本 |
| **离线翻译与自动降级** | `contrib/setup-argos.sh` + `contrib/argos-translate.sh` **或** 无密钥 `openai-compatible` | 本地离线 `en <-> zh` 翻译，可作主 `[provider]` 或自动 `[provider.fallback]` | **Argos**：`uv`（推荐）或 `python3.12`（隔离 CPU-only venv）；**本地大模型**：`llama-server` 或 Ollama |
| **Wayland 合成器脚本** | `contrib/*.sh` | 可选示例脚本，用于划词翻译、手动输入和截图 OCR 快捷键绑定 | Wayland 工具链（`footclient`、`wl-paste`、`slurp`、`grim`，可选 `notify-send`）；仅作示例，非核心依赖 |

## 安装

### 最小核心（`trans-tui`）

从源码构建：

```bash
git clone https://github.com/y0n1d/trans-tui.git
cd trans-tui
go build -o trans-tui ./cmd/trans-tui
```

或通过 `go install` 安装：

```bash
go install github.com/y0n1d/trans-tui/cmd/trans-tui@latest
```

### 可选 OCR 伴侣工具（`trans-ocr`）

仅在需要图片/截图文字识别时安装：

```bash
go build -o trans-ocr ./cmd/trans-ocr
# 或
go install github.com/y0n1d/trans-tui/cmd/trans-ocr@latest
```

## 使用方法

直接翻译文本（支持行内指令或 `-t`/`--target`）：

```bash
trans-tui "Hello world"
trans-tui "今天天气不错 | ja"
trans-tui "把这段话翻译一下 | 简写"
trans-tui -t ja "你好"
trans-tui --no-directives "cat a | grep b"
```

通过 stdin 管道输入：

```bash
echo "Hello world" | trans-tui
cat file.txt | trans-tui
```

打开交互式输入模式：

```bash
trans-tui -i
```

OCR 管道 — 从图片中提取文本并翻译：

```bash
trans-ocr screenshot.png | trans-tui
cat image.png | trans-ocr - | trans-tui
```

使用自定义配置文件：

```bash
trans-tui -c /path/to/config.toml "Hello world"
```

直接展示文本而不翻译（卡片顶部显示 `[OCR]` 标识，适用于 OCR 结果或管道展示）：

```bash
trans-ocr screenshot.png | trans-tui --display
```

检查 `trans-tui` 实例是否正在运行（运行中退出 `0`，否则退出 `1`；供启动脚本使用）：

```bash
trans-tui --check-running
trans-tui --check-running -c /path/to/config.toml
```

### 命令行选项

| 选项 | 说明 |
|------|------|
| `-i`, `--input` | 启动时直接打开交互式输入面板 |
| `-t`, `--target LANG` | 覆盖本次调用的目标语言（例如 `trans-tui -t ja "你好"`） |
| `--no-directives` | 禁用本次调用的行内指令解析 |
| `--display` | 仅展示文本而不进行翻译（例如 OCR 输出） |
| `-c`, `--config PATH` | 指定自定义配置文件路径 |
| `--check-running` | 若服务端正在运行则退出 `0`，否则退出 `1`（仅作为首个参数识别；可后接 `-c`/`--config`） |
| `-h`, `--help` | 显示帮助信息并退出（仅作为首个参数识别） |
| `-v`, `--version` | 显示版本号并退出（仅作为首个参数识别） |

**输入解析规则：** 位置参数文本优先级最高（高于 `-i` 与管道 stdin）；当未传位置参数但传入 `-i`/`--input` 时，直接打开交互式输入模式且**不会**读取管道 stdin；否则在存在管道 stdin 时读取 stdin。

### 行内翻译指令

在 TUI 手动输入（`,` 或 `-i`）和 CLI 位置参数文本（`trans-tui "text | directive"`）中，可在原文后追加已配置的分隔符（默认为 `|`）以及目标语言和/或自由格式指令：

- **覆盖目标语言**（支持所有在线 Provider：`openai-compatible`、`google`、`deepl`、`libretranslate`）：
  - `今天天气不错 | ja`
  - `今天天气不错 | 日语`
  - `Hello | fr`
- **自由格式 LLM 指令**（仅 `openai-compatible` 生效）：
  - `把这段话翻译一下 | 简写`
  - `你好 | 日语 简写`
  - `今天开会 | 翻译成日语并更正式`
- **转义字面分隔符** — 在分隔符前加 `\` 将其视为普通原文（例如 `cat a \| grep b`；当 `directive_delimiter = "||"` 时写作 `\||`）。
- **管道文本安全保护** — 通过 stdin 管道传入的文本（包括 Wayland 脚本 `contrib/selection-translate.sh` 和 `contrib/grim-ocr-translate.sh`）默认**不**解析行内指令，因此包含 `|` 的 shell 管道命令、Markdown 表格、代码和 OCR 文本不会被意外截断。对于 CLI 位置参数调用，也可传入 `--no-directives` 显式关闭解析。
- **实时预览** — 在 TUI 输入模式键入时，状态栏会在提交前实时预览识别到的目标语言和/或指令。
- **仅在线生效与降级行为**：
  - **离线降级**（例如本地 Argos `command` provider）— 行内指令仅在线生效。当请求交由离线降级后端处理时，`trans-tui` 会剥离指令、将通过指令覆盖的目标语言回退为默认自动目标（`en`/`zh`）并继续正常翻译，同时在 TUI 状态栏和卡片顶部边框提示 `ignored`。
  - **在线非 LLM Provider**（`google`、`deepl`、`libretranslate`）— 遵循结构化目标语言覆盖（如 `| ja`），忽略自由格式指令并在状态栏给出提示，同时继续正常翻译。

## 配置

默认配置文件位置：`$XDG_CONFIG_HOME/trans-tui/config.toml`
（通常为 `~/.config/trans-tui/config.toml`）

未指定 `-c` 时，首次运行会自动生成默认配置文件。加载时会严格拒绝未知的 TOML 字段。完整带注释的配置项请参见 [`configs/example.toml`](configs/example.toml)。

最小配置示例：

```toml
[provider]
type = "openai-compatible"
api_key_env = "OPENAI_API_KEY"
timeout = 30
proxy = true

[provider.openai]
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"

[translation]
source_lang = "auto"
target_lang = "auto"
```

API key 从环境变量读取 — 切勿在配置文件中存储真实的 key。

#### `proxy`

`[provider].proxy` 决定 API 请求如何访问网络：

- `proxy = true`（默认）—— 允许使用环境代理：`HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY` 由 Go 标准库解释。如果环境里没有设置任何代理变量，请求仍然是直连。因此 `true` **不等于**"强制经过代理"，它的含义是"存在环境代理时就使用它"。
- `proxy = false` —— 始终直连，忽略 `HTTP_PROXY` / `HTTPS_PROXY`。

由于 `proxy` 会改变请求的网络出口，因此参与 IPC 配置指纹：`proxy` 取值不同的客户端不会附着到已运行的 server 上。

#### `system_prompt`

`[translation].system_prompt` 是 LLM 翻译的基础策略 prompt —— 角色、语气、术语要求、格式保留规则，以及你希望模型遵守的其他翻译指令。它**不是**完整的 system message。`trans-tui` 按以下顺序构造最终的 system message：

```text
配置的基础 prompt
+ 源语言句子（仅当 source_lang 不是 "auto"）
+ 目标语言句子（按请求解析；"auto" -> en/zh）
+ " Return ONLY the translated text, nothing else."
```

省略该字段（或设为 `""`）时使用内置默认 prompt。该字段只对接受 LLM system prompt 的 provider 生效，目前是 `openai-compatible`（包括将其用作 `[provider.fallback]` 时）；`google`、`deepl`、`libretranslate` 与 `command` 会忽略它。prompt 在 server 启动时即固定，因此参与 IPC 配置指纹：修改后需要重启正在运行的 server。

#### `directive_delimiter`

`[translation].directive_delimiter` 用于配置分隔原文与可选行内指令的分隔符（参见[行内翻译指令](#行内翻译指令)），默认为 `"|"`（省略或设为 `""` 时均使用 `"|"`）。

```toml
[translation]
directive_delimiter = "|"    # 或多字符分隔符，如 "||"、">>"、"::"、" -> "
```

- 支持任意单字符或多字符字符串（例如 `"|"`、`"||"`、`">>"`、`"::"`、`" -> "`）。
- 不得为纯空白，且不得包含换行符（`\n`、`\r`）或 `\`（`\` 用于转义字面分隔符）。
- 参与 IPC 配置指纹：修改后需要重启正在运行的 `trans-tui` 实例。

#### `[provider.fallback]`

可以在 `[provider.fallback]` 下配置可选的降级（fallback）provider，使 `trans-tui` 在主 provider 不可用（例如断网或远端故障）时自动切换到本地或备用后端。`[provider.fallback].proxy` 默认为 `true`（本地后端请设为 `false`），`timeout` 默认为 `30`。

```toml
[provider.fallback]
type = "command"
timeout = 30
proxy = false

[provider.fallback.command]
command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
model = "argos"
```

自动降级行为：

- **触发条件** — 网络/连接错误（DNS 解析失败、连接被拒/重置/不可达、意外 EOF）、超时（HTTP 连接/请求超时或 `command` 超时），以及瞬态 HTTP 状态码（`5xx`、`408`、`429`）。
- **跳过条件** — 用户主动取消或被更新请求取代（superseded）、缺少 API key 环境变量、其余所有 HTTP `4xx`（`400`、`401`、`403`、`404`、`422` 等）及非 200 的 `<400` 响应、JSON 解析/空译文/响应体超过 1 MiB 错误，以及非超时的 `command` 退出失败或找不到可执行文件。
- **行内指令** — 行内指令仅在线生效。当离线降级处理请求时，`trans-tui` 会剥离指令、将通过指令覆盖的目标语言回退为默认自动目标（`en`/`zh`）并继续正常翻译，同时在 TUI 状态栏和卡片顶部边框显示 `ignored`。
- **界面标识** — 通过 fallback 产出的译文会在卡片底部边框的模型标签后显示 `(fallback)`（例如 `argos (fallback)`；若 provider 无模型名则显示 `<provider> (fallback)`）。
- **配置指纹** — `[provider.fallback]` 参与 IPC 配置指纹。省略 `[provider.fallback]`（或保持 `type = ""`）即关闭降级。

### 按键绑定

默认 TUI 按键绑定：

| 功能 | 配置键名 | 默认按键 |
|------|----------|---------|
| 退出 | `quit` | `q`、`ctrl+c`、`esc` |
| 手动输入 | `manual_input` | `,`（英文逗号）、`，`（中文全角逗号） |
| 上/下滚动 | `scroll_up` / `scroll_down` | `up` / `down`、`k` / `j` |
| 上/下半页翻页 | `page_up` / `page_down` | `pgup` / `pgdown`、`b` / `f` |
| 跳到顶部/底部 | `goto_top` / `goto_bottom` | `home` / `end`、`g` / `G` |
| 上一条/下一条记录 | `previous_record` / `next_record` | `h` / `l` |
| 复制选中记录 | `copy_record` | `c` |
| 朗读英文文本（TTS） | `speak_record` | `.`、`。` |
| 重试 | `retry` | `r` |
| 关闭错误提示 | `dismiss_error` | `esc` |
| 取消输入 | `cancel_input` | `esc` |
| 提交输入 | `submit_input` | `enter` |
| 复制选区 | `copy_selection` | `ctrl+shift+c` |

自定义按键绑定（未写的动作保持默认值）：

```toml
[keybindings]
quit = ["q", "ctrl+c", "esc"]
manual_input = [",", "，"]
speak_record = [".", "。"]
```

每个动作至少需要一个按键，为空会报配置错误。不同动作的按键允许重复，TUI 按固定优先级处理：

- **普通模式**：`关闭错误 > 退出 > 手动输入 > 滚动 > 导航 > 复制选中记录 > 朗读记录 > 重试`
- **输入模式**：`复制选区 > 取消 > 提交 > 打字`（输入框内已禁用 `ctrl+v`，请使用终端括号粘贴如 `ctrl+shift+v`）

### 导航与视角跟随

鼠标左键点击卡片（或按 `h`/`l`）可锁定条目，按 `c`（`copy_record`）复制该条目的译文（`--display` 模式下复制原文/OCR 文本），按 `.`/`。`（`speak_record`）朗读其中的英文文本。在历史视图中拖拽选择同时支持原文、译文与 OCR 文本，松手即通过 OSC52（`stderr`）自动复制。

可选的 `[navigation]` 段控制 `h`/`l` 如何与手动滚动交互：

```toml
[navigation]
follow_viewport = true   # 手动滚动后，按 h/l 按当前视角第一个可见头部锚定
```

设为 `follow_viewport = false` 时，`h`/`l` 始终基于当前锁定条目做 `±1` 跳转。

### 界面外观

可选的 `[appearance]` 段控制颜色以及是否显示各个区域；省略时保持默认外观：

```toml
[appearance]
background = "235"                 # 整个窗口的底色：ANSI 调色板编号或十六进制（"#1e1e1e"）
transparent_background = false     # true = 不绘制 TUI 自身背景色

[appearance.header]
enabled = true                   # false = 隐藏标题行

[appearance.status_bar]
enabled = true                   # false = 隐藏信息栏

[appearance.record]
active_border_foreground = "86"  # 锁定条目的边框颜色
active_background = ""           # 锁定条目的背景颜色（可选）

[appearance.copy_notice]
enabled = true                   # 复制成功后在右上角显示短暂提示
text = "Copied"
duration_ms = 1500
```

背景行为说明：

- `transparent_background = false`（默认）：TUI 会用 `background` 填满窗口内的每一个单元格——包括边框、标题行和空白区域——整个界面是不透明的，终端背后的内容不会透出来（在 foot 开启 `alpha-mode = all` 时尤其重要，未绘制的单元格会透出桌面）。各组件自身的背景色（状态栏、卡片、面板）和选中高亮优先于底色填充。
- `background` 接受 ANSI 调色板编号（`"235"`）或十六进制颜色（`"#1e1e1e"`）。它不会自动匹配你的终端背景色——请按自己的终端配色设置。为空或无法解析时禁用底色填充（组件与选中高亮的颜色仍然生效）。
- `transparent_background = true`：TUI 不绘制任何表面或组件背景（仅保留选中高亮），终端背景直接透出。实际透明程度受终端本身限制；TUI 从不读写终端背景（不发 OSC 11）。

各子段（`header`、`status_bar`、`record`、`source`、`translation`、`error`、`error_panel`、`loading`、`input`、`selection`、`copy_notice`）支持的颜色与显示字段均列在 [`configs/example.toml`](configs/example.toml) 中。

### IPC 配置指纹

Unix socket 位于 `$XDG_RUNTIME_DIR/trans-tui.sock`（回退至 `$TMPDIR/trans-tui/trans-tui.sock`）。当新的 `trans-tui` 调用尝试附着到已运行的 server 时，会校验 SHA-256 配置指纹，不一致时拒绝附着：

- **纳入指纹**：当前生效的主 `[provider]` 配置、当前生效的 `[provider.fallback]` 配置、`[appearance]`、`[keybindings]`、`[navigation]`、`[tts]` 以及解析后的 `[translation].system_prompt` 与 `[translation].directive_delimiter`。
- **不纳入指纹**：`[translation].source_lang` / `target_lang`（随每条请求下发）、`[ocr]` 以及未启用的 provider 子段。

## Provider

| 类型 | 默认环境变量 | 说明 |
|------|-------------|------|
| `openai-compatible` | `OPENAI_API_KEY`（或 `""`） | 默认。支持 OpenAI、DeepSeek、SiliconFlow 等；显式设置 `api_key_env = ""` 可对接本地无密钥服务（`llama-server` / Ollama） |
| `google` | `GOOGLE_TRANSLATE_API_KEY` | Google Cloud Translation API |
| `deepl` | `DEEPL_API_KEY` | 免费版：`https://api-free.deepl.com`，专业版：`https://api.deepl.com`。自动拼接 `/v2/translate`（`base_url` 不要包含 `/v2`），并将目标语言 `en` 规范化为 `EN-US` |
| `libretranslate` | （可选） | 自托管。在 `[provider.libretranslate]` 中设置 `base_url`；未显式设置 `[provider.libretranslate].api_key_env`（含 `""`）时继承顶层 `[provider].api_key_env` |
| `command` | （不使用） | 本地命令 provider（离线脚本/CLI，参见 `contrib/argos-translate.sh`） |

### 无密钥本地 `openai-compatible`

当 `openai-compatible` 省略 `api_key_env` 时，默认读取 `OPENAI_API_KEY`。如需连接无需鉴权的本地 OpenAI 兼容服务（例如 `llama-server` 或 Ollama），显式配置 `api_key_env = ""` 即可 —— `trans-tui` 会跳过环境变量检查且不发送 `Authorization` 请求头（对 `[provider]` 与 `[provider.fallback]` 均有效）。

### 本地 `command` Provider

`command` provider 通过 `os/exec` 直接执行参数列表（不经过 shell），会对**每一个** argv 元素展开开头的 `~` 和 `~/`，并在独立进程组（`Setpgid`）中运行，以便取消或超时时干净回收整棵子进程树（`SIGTERM` → 200ms → `SIGKILL`）：

```toml
[provider]
type = "command"
timeout = 30

[provider.command]
command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
model = "argos"
```

进程契约：

- **stdin** — 传入 UTF-8 待翻译原文并关闭写入（EOF）。
- **环境变量** — 传入 `TRANS_SOURCE_LANG` 和 `TRANS_TARGET_LANG`（例如 `auto`、`en`、`zh`），并覆盖同名已有环境变量。
- **stdout** — 输出译文（去除首尾空白，上限 1 MiB；空输出或非零退出码视为翻译失败；stderr 最多采集 4 KiB 用于错误提示）。
- **`model`（可选）** — 显示在卡片底部边框的模型名称；省略时默认取 `command[0]` 的文件名（basename）。

## 可选扩展

### 1. 离线翻译与本地大模型升级路径

#### 推荐方案：在线主 Provider + Argos 离线降级

若需要零守护进程的离线中英互译（`en <-> zh`）降级能力，可运行可选的幂等安装脚本：

```sh
./contrib/setup-argos.sh
```

`contrib/setup-argos.sh` 的职责边界：

- 在 `${XDG_DATA_HOME:-$HOME/.local/share}/trans-tui/argos-venv` 创建隔离的 Python 3.12 虚拟环境：优先使用 `uv`，无 `uv` 时使用 `python3.12`（绝不盲目回退到可能缺少预编译 wheel 的系统默认 `python3`，如 3.14）。
- 使用 CPU-only PyTorch wheel 安装 `argostranslate`（避免拉取数 GB 的 CUDA 包）。
- 幂等安装 `en -> zh` 与 `zh -> en` 语言包（两者都已安装时跳过索引更新与联网）。
- 在双向多句文本上预热 MiniSBD（`ARGOS_CHUNK_TYPE=MINISBD`），并在磁盘上校验 `en.onnx` 与 `zh-hans.onnx` 均已就绪。
- 将 `contrib/argos-translate.sh` 原子安装至 `${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/scripts/argos-translate.sh`（权限 `0755`），**绝不修改你的 `config.toml`**。
- 对已安装的包装脚本执行 100% 离线双向自检（通过临时 `sitecustomize.py` 阻断 Python `AF_INET`/`AF_INET6` socket 与 DNS、清空代理环境变量，并在系统允许时叠加 `unshare -rn` 网络命名空间隔离）。
- 下载阶段自动继承调用方的 `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY`；传入 `--upgrade` 可在 venv 内升级/重装 `argostranslate`。
- 最后打印可直接粘贴的 `[provider.fallback]` 配置片段：

```toml
[provider.fallback]
type = "command"
timeout = 30
proxy = false

[provider.fallback.command]
command = ["~/.config/trans-tui/scripts/argos-translate.sh"]
model = "argos"
```

手动验证已安装的 Argos 离线翻译脚本：

```sh
printf 'Hello world. This is an offline translation test.\n' \
  | TRANS_SOURCE_LANG=auto TRANS_TARGET_LANG=zh ~/.config/trans-tui/scripts/argos-translate.sh

printf '你好世界。这是一次离线翻译测试。\n' \
  | TRANS_SOURCE_LANG=auto TRANS_TARGET_LANG=en ~/.config/trans-tui/scripts/argos-translate.sh
```

#### 低成本升级路径：本地大模型（`llama-server` / Ollama）

当你希望获得高于轻量 NMT（Argos）的离线翻译质量，或想将本地大模型用作主 Provider / 降级后端时，无需编写任何封装脚本：只需将 `[provider]` 或 `[provider.fallback]` 改为 `type = "openai-compatible"`，并设置 `api_key_env = ""` 与 `proxy = false` 即可。

**`llama-server`（`llama.cpp`）：**

```toml
[provider.fallback]
type = "openai-compatible"
api_key_env = ""
timeout = 30
proxy = false

[provider.fallback.openai]
base_url = "http://127.0.0.1:8080/v1"
model = "qwen2.5-7b-instruct"
```

**Ollama：**

```toml
[provider.fallback]
type = "openai-compatible"
api_key_env = ""
timeout = 30
proxy = false

[provider.fallback.openai]
base_url = "http://127.0.0.1:11434/v1"
model = "qwen2.5:3b"
```

如需将本地大模型作为**主翻译后端**而非降级后端，把相同字段放入 `[provider]` 与 `[provider.openai]` 即可。

### 2. OCR（`trans-ocr`）

`trans-ocr` 是一个独立的伴侣命令行工具，**不是** TUI 的内置 OCR 模式。

命令行用法：

```bash
trans-ocr [-c PATH] <image-file | ->
trans-ocr -h | --help
```

- 传入图片文件路径，或传入 `-` 从 stdin 读取二进制图片数据。
- `-c` / `--config PATH` 指定自定义配置文件（默认读取 `config.toml`）。
- 将 stdout 管道传入 `trans-tui` 即可翻译，或传入 `trans-tui --display` 仅展示识别文本（卡片顶部显示 `[OCR]` 标识）。

配置文件（`config.toml` 中的 `[ocr]` 段）：

```toml
[ocr]
provider = "baidu"
model = "general_basic"          # general_basic | accurate_basic | general | accurate
language_type = "CHN_ENG"
timeout = 30

[ocr.baidu]
base_url = "https://aip.baidubce.com"
api_key_env = "BAIDU_OCR_API_KEY"
secret_key_env = "BAIDU_OCR_SECRET_KEY"
```

当前 OCR Provider 说明：

- **百度 OCR** — 需要设置 `BAIDU_OCR_API_KEY` 和 `BAIDU_OCR_SECRET_KEY` 环境变量。
- 支持 `general_basic`（默认）、`accurate_basic`、`general`、`accurate` 四种模型。
- 遵循百度接口对 base64 + URL 编码后图片载荷 4 MiB 的上限。

### 3. 本地英文朗读（`[tts]`）

`trans-tui` 提供可选且解耦的外部 TTS 钩子（`[tts]`），让你可以通过 `.` / `。`（`speak_record`）调用任意本地语音合成脚本或 CLI。本仓库不捆绑任何个人桌面 TTS 脚本或音频配置。

配置示例（默认 `command = []` 关闭）：

```toml
[tts]
command = ["~/.config/trans-tui/scripts/tts.sh"]
```

工作机制：

- **进程契约** — `command` 为参数列表，通过 `os/exec` 直接执行（不经过 shell），对每个 argv 元素展开开头的 `~` 和 `~/`。选中的英文文本通过 stdin 传入并关闭写入（EOF）；stdout 丢弃，失败时最多采集 4 KiB stderr。
- **独占且可打断** — 在独立进程组（`Setpgid`）中运行。发起新朗读、对同一段文本再次按 `.`/`。` 或退出 `trans-tui` 时，会同步终止当前 TTS 进程组（`SIGTERM` → 200ms → `SIGKILL`）。
- **朗读文本选择优先级（`speak_record`）** — 当存在鼠标选区时，若选区为非中文则直接朗读，若选区为中文则提示 `No English text to speak`（不会回退到当前锁定卡片）；当无选区时，优先朗读当前锁定卡片的译文（若为非中文），否则回退到当前锁定卡片的原文（若为非中文，例如英译中或 `--display` 英文 OCR）。
- **状态栏提示** — 朗读中显示 `Speaking...`，并支持持续 3 秒的瞬时提示：`TTS not configured`、`No English text to speak`、`TTS stopped`、`TTS error: ...`。

### 4. Wayland 合成器与辅助脚本（`contrib/`）

`contrib/` 目录提供**可选的** POSIX 辅助脚本，用于 Argos 离线环境配置以及 Wayland 合成器快捷键集成（最初面向 Niri + `footclient` 编写，可轻松改写适配其他 Wayland 合成器或终端）。这些脚本和桌面工具均非 `trans-tui` 核心依赖。

| 脚本 | 作用 | 依赖 | 安装 / 调用方式 |
|------|------|------|----------------|
| [`contrib/setup-argos.sh`](contrib/setup-argos.sh) | 幂等 Argos `en <-> zh` 离线安装脚本（Python 3.12 venv、CPU-only PyTorch、MiniSBD `en.onnx`/`zh-hans.onnx` 预热、安装 `argos-translate.sh`、离线双向自检、输出 TOML 片段；支持 `--upgrade`、`-h`/`--help`） | POSIX `sh`、`uv`（推荐）或 `python3.12`、首次安装需联网（遵循 `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`） | 在仓库目录直接执行：`./contrib/setup-argos.sh`（或 `./contrib/setup-argos.sh --upgrade`） |
| [`contrib/argos-translate.sh`](contrib/argos-translate.sh) | 本地 Argos Translate 的 `command` provider 包装脚本（`ARGOS_CHUNK_TYPE=MINISBD`、`OMP_NUM_THREADS=4`、`CT2_INTER_THREADS=1`、`TRANS_ARGOS_PYTHON` 覆盖） | Argos venv（由 `setup-argos.sh` 安装）或 `argostranslate` Python / CLI | 由 `setup-argos.sh` 安装至 `~/.config/trans-tui/scripts/argos-translate.sh`，在 `[provider.command]` 或 `[provider.fallback.command]` 中引用 |
| [`contrib/trans-env.sh`](contrib/trans-env.sh) | Wayland 脚本共用的辅助文件：将 `~/go/bin` 加入 `PATH`、按需加载 `${XDG_CONFIG_HOME:-$HOME/.config}/trans-tui/env`、提供 `notify_err()` | POSIX `sh`、可选 `notify-send` | 与下方 Wayland 脚本放在同一目录（通过 `dirname "$0"` 自动加载） |
| [`contrib/selection-translate.sh`](contrib/selection-translate.sh) | 读取 Wayland 主选区（`wl-paste --primary`）并发送给 `trans-tui`（已运行则走 IPC，否则打开 `footclient`） | `trans-env.sh`、`wl-paste`（`wl-clipboard`）、`footclient`、`trans-tui`、可选 `notify-send` | 绑定到合成器快捷键，如 `~/.config/trans-tui/scripts/selection-translate.sh` |
| [`contrib/input-translate.sh`](contrib/input-translate.sh) | 打开 `trans-tui -i` 交互输入（已运行则走 IPC，否则打开 `footclient`） | `trans-env.sh`、`footclient`、`trans-tui`、可选 `notify-send` | 绑定到合成器快捷键，如 `~/.config/trans-tui/scripts/input-translate.sh` |
| [`contrib/grim-ocr-translate.sh`](contrib/grim-ocr-translate.sh) | 区域截图 → `trans-ocr` → `trans-tui`（先完成 OCR 再弹窗；通过临时文件传递大段 OCR 文本） | `trans-env.sh`、`slurp`、`grim`、`trans-ocr`、`footclient`、`trans-tui`、可选 `notify-send` | 绑定到合成器快捷键，如 `~/.config/trans-tui/scripts/grim-ocr-translate.sh` |
| [`contrib/grim-ocr-display.sh`](contrib/grim-ocr-display.sh) | 区域截图 → `trans-ocr` → `trans-tui --display`（仅展示 OCR 文本，不翻译） | `trans-env.sh`、`slurp`、`grim`、`trans-ocr`、`footclient`、`trans-tui`、可选 `notify-send` | 绑定到合成器快捷键，如 `~/.config/trans-tui/scripts/grim-ocr-display.sh` |

**Wayland 脚本使用说明：**

1. 将 `trans-env.sh` 与需要用到的启动脚本复制到同一目录（例如 `~/.config/trans-tui/scripts/`），或直接从仓库检出目录调用。
2. 当合成器快捷键不会加载你的 shell 配置文件时，可按需创建 `~/.config/trans-tui/env`（POSIX `export` 格式，权限 `0600`，切勿提交到 Git）存放 API key 或代理变量：
   ```sh
   export OPENAI_API_KEY="..."
   export BAIDU_OCR_API_KEY="..."
   export BAIDU_OCR_SECRET_KEY="..."
   ```
3. 在 Wayland 合成器配置中绑定对应脚本（脚本使用 `footclient -E --override key-bindings.clipboard-copy=none --title=Translate` 启动独立窗口，使 `ctrl+shift+c` 能直达 `trans-tui` 而不影响普通终端窗口的复制快捷键）。

## 架构

```text
trans-tui
├── CLI (cmd/trans-tui)              — 参数解析、stdin 检测
├── config (internal/config)         — 严格 TOML 加载、默认值、IPC 配置指纹
├── runtime (internal/runtime)       — 单实例编排、IPC 服务器生命周期
├── IPC (internal/ipc)               — Unix socket 协议（长度前缀 JSON）
├── core (internal/core)             — 服务层、语言检测、与框架解耦的事件结构
├── translator (internal/translator) — 可插拔翻译后端与自动降级逻辑
├── tts (internal/tts)               — 可选外部 TTS 进程执行器
└── TUI (ui/tui)                     — Bubble Tea v2 界面

trans-ocr (cmd/trans-ocr)            — 独立 OCR CLI
└── OCR (internal/ocr)               — OCR Provider 实现
```

核心设计原则：

- **按需启动** — 无后台守护进程或 systemd 服务。TUI 进程在首次调用时启动，关闭时退出。
- **管道友好** — stdin/stdout 天然兼容 shell 管道。
- **解耦与模块化** — 纯 Go 最小核心配合完全可选的独立扩展（`trans-ocr`、`[tts]`、离线 Argos / 本地大模型、Wayland 脚本），不提供大而全的一键安装器。

## 许可证

尚未指定。
