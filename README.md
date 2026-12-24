# cappi

一个极简的终端编码智能体：读文件、改文件、跑命令，循环到任务完成。

## 构建

需要 Go 1.26+。三种方式任选其一，产物都叫 `cappi`，编译参数一致（`CGO_ENABLED=0`、`-s -w`）。版本号按以下规则注入：正好在 git tag 上编译时注入去掉 `v` 的版本号；偏离 tag 时注入 `git describe --tags --always --dirty` 的结果（带提交数和短哈希，有未提交改动时带 `-dirty`）。直接用 `go build`（不加 ldflags）编译时版本显示 `dev`；用 `go install github.com/LiuBodong/cappi/cmd/cappi@latest` 安装时会自动从 Go 构建信息读取对应模块版本。

**直接编译**（产物在仓库根目录）

```bash
go build -o cappi ./cmd/cappi
```

**用 Make**（产物在仓库根目录）

```bash
make          # 编译
make test     # 跑测试
make clean    # 清理
```

**用 CMake**（产物在 `build/cappi`，不改动源码目录）

```bash
cmake -B build
cmake --build build          # 编译
cmake --build build -t test  # 跑测试
cmake --install build        # 可选：装到 ~/.local/bin（--prefix 可改）
```

想指定版本号，Make 用 `make VERSION=1.2.3`，CMake 用 `cmake -B build -DCAPPI_VERSION=1.2.3`。

## 配置模型

模型目录放在 `~/.cappi/models.json`：

```json
{
  "default": "local/qwen",
  "providers": {
    "local": {
      "baseUrl": "http://localhost:3001/v1",
      "apiKey": "$CAPPI_API_KEY",
      "api": "openai-completions",
      "models": [
        {
          "id": "qwen",
          "reasoning": true,
          "thinkingLevelMap": {
            "off": "none",
            "low": "low",
            "high": "high"
          },
          "input": ["text", "image"],
          "contextWindow": 262144,
          "maxTokens": 16384,
          "cost": { "input": 0.4, "output": 1.2, "cacheRead": 0.1 }
        }
      ]
    }
  }
}
```

`apiKey` 可以是字面值，也可以是 `$NAME` 环境变量。`default` 决定默认模型；也可以用 `--model provider/model` 或 `CAPPI_MODEL` 覆盖。`cost` 是每百万 token 的美元单价，只用于底栏成本估算，可省略。

运行时行为放在 `~/.cappi/config.json`，例如：

```json
{
  "thinkingLevel": "low",
  "steeringMode": "all",
  "followUpMode": "one-at-a-time",
  "compaction": {
    "enabled": true,
    "reserveTokens": 16384,
    "keepRecentTokens": 20000,
    "triggerRatio": 0.75
  },
  "branchSummary": {
    "enabled": true,
    "skipPrompt": false
  },
  "checkpoint": {
    "enabled": true
  }
}
```

上下文压缩在每一轮请求前检查：当估算的上下文 token 超过「`contextWindow * triggerRatio`」与「`contextWindow - reserveTokens`」两者中较小的那个时触发（先到为准）。`triggerRatio` 默认 `0.75`，可填 `0<ratio<1` 的小数。

### 请求参数与兼容配置

`models.json` 的 provider 和 model 都可以配置下面这些请求参数，优先级是 **model > provider > `config.json` 的 `model` 段 > 内置默认**：

- `temperature`：只有显式配置才会发送。不写就不发送（由服务端用默认值，推理模型通常要求这样）；写 `0` 会原样发送 0。
- `stream`：默认 `true`；设为 `false` 时使用非流式请求。
- `extraBody`：对象，原样合并进请求体，适合放 `top_k`、`chat_template_kwargs` 等非标准参数。provider 与 model 的 `extraBody` 会递归合并。
- `thinkingParam`：解决思考强度参数与 OpenAI 不一致的问题。
  - `name` 是参数名，支持点号路径（如 `chat_template_kwargs.thinking`），缺省是 `reasoning_effort`。
  - `values` 把思考等级映射到任意 JSON 值（字符串、数字、布尔），例如 `{"off": 0, "low": 1024, "high": 8192}`。
  - 只配置 `thinkingLevelMap` 时行为不变（发送字符串给 `reasoning_effort`）；两个都配时，`thinkingParam.values` 覆盖同名等级并补充额外等级。
- `headers`：额外请求头，值支持 `$NAME` 环境变量。

`config.json` 的 `model` 段是全局默认值，可配置的字段有：

- `id`、`baseUrl`、`apiKeyEnv`：旧式单模型配置，被 `models.json` 取代；`baseUrl` 默认 `https://api.openai.com/v1`，`apiKeyEnv` 默认 `OPENAI_API_KEY`。
- `contextWindow`（默认 128000）、`maxOutputTokens`（默认 16384）、`supportsImages`。
- `temperature`、`stream`：同上面的语义，默认不发送 / `true`。
- `maxTokensField`：默认 `max_completion_tokens`，老端点改 `max_tokens`。
- `streamUsage`：默认 `true`，流式请求附带 `stream_options.include_usage`。
- `reasoningContent`：默认 `true`，解析并回传响应里的 `reasoning_content` / `reasoning`。
- `nonNullAssistantContent`：默认 `false`，端点不接受 assistant `content: null` 时打开。
- `toolResultName`：默认 `false`，端点要求 tool 消息带 `name` 时打开。
- `extraHeaders`：额外请求头，值支持 `$NAME` 环境变量。

`api` 字段支持 `openai-completions` 和 `openai-compatible`，两者等价，都走 `/chat/completions`。

思考强度参数不一致的三种常见配置。数值型 `thinking_budget`：

```json
{
  "providers": {
    "local": {
      "baseUrl": "http://localhost:8000/v1",
      "thinkingParam": {
        "name": "thinking_budget",
        "values": { "off": 0, "low": 1024, "high": 8192 }
      },
      "models": [{ "id": "qwen", "reasoning": true }]
    }
  }
}
```

参数藏在嵌套对象里时用点号路径：

```json
{
  "id": "qwen",
  "reasoning": true,
  "thinkingParam": {
    "name": "chat_template_kwargs.thinking",
    "values": { "off": false, "low": true }
  },
  "extraBody": { "top_k": 40 }
}
```

只有"开 / 关"两态的模型（比如 Xiaomi MiMo）用 `on` / `off` 两个等级，分别映射到它要求的 `enabled` / `disabled`。这里的值是 JSON 字符串，所以在配置文件里要写成带引号的 `"\"enabled\""`。选 `on` 时发出 `{"thinking":{"type":"enabled"}}`，选 `off` 时发出 `{"thinking":{"type":"disabled"}}`；默认落在 `on`，跟模型默认开启思考一致，界面里用 `Shift+Tab` 切换。

```json
{
  "default": "mimo/mimo-v2.6-pro",
  "providers": {
    "mimo": {
      "baseUrl": "https://api.xiaomimimo.com/v1",
      "apiKeyEnv": "MIMO_API_KEY",
      "models": [
        {
          "id": "mimo-v2.6-pro",
          "reasoning": true,
          "maxTokens": 32768,
          "thinkingParam": {
            "name": "thinking.type",
            "values": {
              "off": "\"disabled\"",
              "on":  "\"enabled\""
            }
          }
        }
      ]
    }
  }
}
```

MiMo 开启深度思考后，`temperature` 和 `top_p` 会被服务端强制成默认值，所以这里不要配 `temperature`（cappi 默认也不发送）。`max_completion_tokens` 把思考过程也算在总长度里，因此 `maxTokens` 给大一些，避免回答被截断。

## 使用

```bash
./cappi                          # 交互模式
./cappi "解释这个仓库"            # 交互模式，先执行一句
./cappi -p "列出文件"             # 一次性输出最终文本
./cappi --mode json "列出文件"    # 一次性输出 JSONL 事件
./cappi --continue               # 继续当前目录最近的会话
./cappi --session <id>           # 继续指定会话
./cappi --session-id <id>        # 同上
./cappi --fork                   # 把当前/最近会话分叉成新会话
./cappi --resume                 # 上下键选择要恢复的会话
./cappi --no-session             # 不落盘
```

交互模式是参照 pi 与 `pi-open-tui` 的全屏 TUI：顶部欢迎面板，滚动转写区，圆角输入框，两行底栏（可改成内嵌边框）。

- 底栏第一行：工作目录或运行状态、git 分支与暂存/修改/删除/重命名/未跟踪/冲突/stash 计数、ahead/behind、右侧上下文条。
- 底栏第二行：会话名、运行时与版本、provider/模型、思考等级、累计 token 与缓存命中率、成本。
- 工具行默认紧凑两行：行首彩色圆点（绿=完成、红=失败、黄=运行中且闪烁）加 `bash(ls)`，第二行 `  └  Done · 12 lines · 496ms`；运行中显示 `Running · 3s` 动态计时和最后 3 行输出；`edit`/`write` 显示行级 diff（语法高亮，未修改的上下文行折叠，8 行上限）；点击该行或 `Ctrl+O` 展开/收起，折叠时末行提示“点击或 ctrl+o 可展开”；输出没有超过预览行数时块不可折叠，点击无响应。
- 输入框以 `!` 开头直接执行 shell 命令：`!cmd` 的命令与输出记入对话历史发给模型，`!!cmd` 只执行并展示、不进入上下文；`!`/`!!` 后面的命令支持 Tab 补全（命令名与文件路径，遵循 PATH、`~`、引号与转义，支持 `|`、`;`、`&&` 后的新命令）。
- 助手回复在流式输出时约每 150ms 增量排版一次 Markdown，定稿后立即重排；围栏代码块用圆角框包住，定稿后上边框带可点击的 `[Copy]`（鼠标左键复制原文），流式期间不显示。
- LaTeX 公式会排成 Unicode：行内 `$...$` 压成一行（如 `$a=\frac{F}{m}$` → `a = F/m`），独立 `$$...$$` 用正文色单独成块（不套代码框），按分式/上下限展开成多行，过宽时在关系符处折行；代码块和行内代码里的 `$` 原样保留。设置里的「渲染公式」可以整体关闭，关闭后公式按源码显示。
- 思考块首行是 `⠋ think`：思考中行首是旋转的 `⠋`，完成后变成实心圆 `●`，标题用正常前景色而不是灰色；正文默认展开，单击折叠为末行预览并提示“已折叠，点击或 ctrl+t 可展开”；内容少到折叠不能省空间时保持展开（全局隐藏也豁免）；也可以在设置里全局隐藏，此时单击单个思考块可重新展开。
- 模型、思考等级、会话、命令面板和设置列表：选中项整行高亮并在行首显示 `->`，未选中行用等宽空白对齐。
- 鼠标滚轮滚动、点击工具行或思考块展开/收起、拖选转写区或输入框文本松开即复制、双击单词选中并复制；`Ctrl+Shift+F` 搜索转写，`Ctrl+Shift+↑/↓` 跳用户消息。
- 复制、粘贴、模型切换等临时提示显示在右上角浮层：信息紫、成功绿、警告黄、错误红；信息/成功约 3 秒消失，警告 5 秒，错误 6 秒并保留在转写区。
- 回合结束底栏冻结 `✓ done 1m23s`，下次输入时清除。

运行中不再拒绝输入：`Enter` 把内容排进 steering（下一轮模型调用前注入），`Alt+Enter` 排进 follow-up（本轮结束后自动继续），状态行显示 `steer 2 · follow-up 1`；`Alt+Up` 取回最后一条排队内容。

按键（可在 `~/.cappi/keybindings.json` 覆盖）：

- `Enter` 发送，`Ctrl+J` / `Shift+Enter` 换行
- `Esc` 关闭面板；运行中中断（保留 steering，丢弃 follow-up），并在对话里留一条「用户取消」提示
- 空闲且输入框为空时，500ms 内连按两次 `Esc`：打开对话树；选中节点回退到该分支，选中用户消息则把它放回输入框供编辑重发。若磁盘文件与目标位置快照有差异，会先询问是否连文件一起还原（见下文「回退时的文件快照」）
- `Ctrl+C` 第一次取消当前操作，空闲时只提示。1 秒内连续按第二次才退出，按其他键会撤销退出确认。
- `Tab` 补全命令，`↑↓` 选择面板项
- `Shift+Tab` 循环思考等级，`Ctrl+T` 展开/收起思考块
- `Ctrl+L` 模型选择器，`Ctrl+P` / `Ctrl+Shift+P` 上一个/下一个模型
- 模型选择器和 `/think` 的思考等级选择器里按 `Ctrl+S`：应用当前项并写成默认（模型写 `models.json` 的 `default`，思考等级写 `config.json` 的 `thinkingLevel`）
- `↑/↓` 历史输入（多行输入时先在多行内移动光标，到首行/末行再翻历史），`PgUp/PgDn` 滚动
- `Ctrl+G` 外部编辑器，`Ctrl+X` 复制最后一条回复，`Ctrl+V` 粘贴剪贴板图片
- `Ctrl+D` 空输入时退出，`Ctrl+Z` 挂起
- `Ctrl+Shift+F` 搜索，`Ctrl+Shift+↑/↓` 用户消息跳转

键位文件是 `action → 键或键数组`，空数组表示禁用：

```json
{
  "send": "ctrl+enter",
  "history_prev": ["up"],
  "model_next": ["ctrl+p"],
  "dequeue": []
}
```

斜杠命令：`/help`、`/new`（`/clear`）、`/model`、`/think`、`/session`、`/resume`、`/tree`、`/fork <id>`、`/compact`、`/mcp`、`/skills`、`/skill:<name>`、`/reload`、`/name`、`/copy`、`/settings`、`/export [path]`、`/import <path>`、`/clone`、`/hotkeys`、`/quit`（`/exit`）。

`/reload` 把磁盘上的状态整个重新加载一遍：`config.json`、`models.json`、`tui.json`、`keybindings.json`、AGENTS.md、技能，以及 MCP 配置（重新连接所有服务）。当前模型保持不变，只刷新它的参数；每个来源出错时会保留旧值并给出警告。回合运行中不能重载，先按 `Esc` 中断。

## MCP 服务

MCP 服务可以给模型提供额外的工具和资源。cappi 支持通过 stdio 启动本机程序，也支持连接 Streamable HTTP 地址。以文件系统服务为例，先安装 Node.js 和 pnpm，在打算提供给模型的目录运行以下命令。

```bash
./cappi mcp add files -- pnpm dlx @modelcontextprotocol/server-filesystem .
./cappi mcp list
./cappi -p '用 files 的工具列出当前目录的文件'
```

`add` 保存配置，`list` 实际连接并显示模型可以调用的工具。两条管理命令都可以在配置模型之前使用。在 TUI 里输入 `/mcp`，用 ↑/↓ 选中服务，按 Enter 切换启用或停用。也可以输入 `/mcp enable files` 或 `/mcp disable files`。启用会重新连接服务并加载它的工具和资源，停用会断开连接并撤下它们。切换在当前会话生效，并将 `enabled` 写回 `/mcp list` 中该服务旁显示的配置文件。

用户配置位于 `~/.cappi/mcp.json`，设置 `CAPPI_HOME` 后则位于 `$CAPPI_HOME/mcp.json`。将已有服务的 `mcpServers` 条目复制到这个文件也可以使用。例如，将下列 `url` 换成你的服务地址，并在运行 cappi 的环境里设置 `DOCS_TOKEN`。

```json
{
  "mcpServers": {
    "docs": {
      "url": "https://example.com/mcp",
      "headers": { "Authorization": "Bearer ${DOCS_TOKEN}" },
      "timeout": 30
    }
  }
}
```

- stdio 配置使用 `command`、`args`、`cwd` 和 `env`。相对 `cwd` 从启动 cappi 的目录解析。`env` 和 HTTP `headers` 都支持 `${NAME}` 环境变量。
- `mcp add -l` 和 `mcp remove -l` 编辑当前目录的 `.cappi/mcp.json`。`./cappi` 和 `./cappi mcp list` 默认加载项目配置（当前目录的 `.mcp.json` 和 `.cappi/mcp.json`，后者优先），并启动其中已启用的服务。项目里的同名服务覆盖用户配置。只写 `{"enabled": false}` 可以在该项目禁用已有服务。在陌生项目中可以用 `./cappi --no-mcp` 跳过本次会话的所有 MCP 连接。
- 启动时并行连接各服务，默认超时 60 秒。单个服务失败时，其他服务和内置工具仍可使用。TUI、`-p` 和 `--mode json` 共用这一套工具。
- 工具默认以 `mcp__服务名__工具名` 直接提供给模型。`exposure: "hidden"` 隐藏整个服务的工具和资源，`toolExposure` 可按工具原名指定 `direct` 或 `hidden`。有资源的服务还提供 `list_mcp_resources`、`list_mcp_resource_templates` 和 `read_mcp_resource`。

## 外观配置

`~/.cappi/tui.json` 与运行配置分文件，省略的字段自动用默认值：

```json
{
  "inlineFooter": false,
  "hideThinking": false,
  "modelNameInPrompt": false,
  "icons": { "mode": "auto" },
  "footerCwdFormat": "auto",
  "thinkingPeek": { "lines": 1 },
  "toolView": { "mode": "compact" },
  "footerSegments": {
    "cwd": true, "hostname": false, "sessionName": false,
    "gitBranch": true, "gitStatus": true, "gitCommit": false,
    "runtime": true, "context": true, "contextBar": true,
    "tokens": true, "cost": true, "liveTps": true,
    "capitalizeProviderName": true, "nerdIconSpacing": false
  },
  "telemetry": {
    "enabled": true, "tps": true, "ttft": true, "duration": true,
    "tokens": true, "stalls": true, "cost": true
  }
}
```

`/settings` 打开四页设置面板（常规 / 外观 / 底栏 / 遥测），改完立即写入 `tui.json` 并生效；文件损坏或字段类型错误时回退默认并在启动时提示。

图标 `auto` 只探测环境：stdout 非 TTY、`TERM=dumb` 或 locale 非 UTF-8 时用 ASCII；SSH 用 Unicode；本地用 Nerd Font。不会探测字体。

## 会话

- `/export [path]` 默认导出 HTML（按扩展名 `.jsonl` 或 `--jsonl` 导出 JSONL）。
- `/import <path>` 校验会话头；原工作目录不存在时可选 Continue / Fork / Cancel。
- `/clone` 在当前叶子复制为新会话；`--fork` 在命令行做同样的事。
- `/resume` 支持按名称/ID/路径搜索，`Ctrl+S` 切换排序，`Ctrl+F` 只看已命名，`Ctrl+R` 重命名，`Ctrl+D` 删除（有 `trash` 命令时优先用它）。
- `/fork <id>` 切换分支时可选择把离开的分支压缩成 `branch_summary` 条目，摘要请求与上下文压缩共用同一套提示词；文件处理规则与对话树一致（见下节）。

### 回退时的文件快照

「对话回退了，但文件还停在后来的修改状态」会让模型误以为某些改动没发生过。为避免这种错位，cappi 在 git 仓库里会为对话记录文件快照，并在回退时让磁盘状态和模型上下文保持一致：

- **什么时候记录**：每轮用户消息执行前、每批工具执行完成后，以及输入框 `!` shell 命令执行前后。快照需要当前目录在 git 工作区内（非 git 目录自动降级，见下文）。在 `/settings` 的「常规 → 回退与文件 → 自动记录文件快照」里切换（直接写入 `config.json` 并立即生效，不用重开会话），也可以手动改 `~/.cappi/config.json` 的 `"checkpoint": { "enabled": false }`。关闭自动快照后，回退时的差异提示仍会保留。
- **快照存在哪里、不动什么**：快照通过临时 index 文件写入 git 对象库，commit 挂在内部引用 `refs/cappi/checkpoints/<会话ID>` 下。整个过程**不会改动你的暂存区（git add 状态）、分支、HEAD 或 stash**。被 `.gitignore` 忽略的文件（如 `node_modules`、构建产物）不进快照，还原时也不会被删除。
- **回退时怎么选**：当目标快照与当前磁盘存在文件差异时，面板会给出明确选项（若开启了分支摘要询问，会合并成同一个面板，不用连点两次）：
  - **仅切换对话**：磁盘文件保持不动；cappi 会把与目标位置快照不同的文件列表写进一条 `<workspace_state>` 上下文消息告知模型（同时持久化到会话，`/resume` 或重开后模型依然知道），要求模型修改前先 `read` 或 `git diff` 确认现状。转写区只显示一条「文件未随对话回退」提示，不会伪造用户消息。
  - **对话和文件一起切换**：先把当前磁盘状态自动留一张「保险快照」，再把有差异的非忽略文件还原到目标位置的快照（包括撤销该分支新增的未忽略文件）。之后还能通过 `/tree` 切到更晚的分支节点选「一起切换」把文件恢复回去。
  - 若目标位置的文件本来就和快照一致，不弹文件选择，也不会往上下文里塞多余提示。
- **非 git 目录或旧会话没有快照时**：安全降级为「仅切换对话」。只要离开的分支里执行过 `edit`/`write`/`bash`，cappi 会把这些工具改过的文件路径（以及执行过 shell 命令的事实）写入 `<workspace_state>` 告知模型，避免模型沿用旧印象乱改文件。
- **不需要快照时怎么清理**：快照只是 git 内部引用和对象，删掉引用后会在 git 正常垃圾回收时被清掉，不影响任何分支。清理当前仓库所有 cappi 快照引用可执行（在仓库目录下运行）：

  ```bash
  git for-each-ref --format='delete %(refname)' refs/cappi/checkpoints | git update-ref --stdin
  ```


## 图片

模型声明 `input: ["text","image"]` 时：

- `Ctrl+V` 读取剪贴板图片（Linux：`wl-paste` / `xclip`；macOS：`pngpaste`，否则用 `osascript` 读 PNG），缩放后随下一条消息发出。在文件管理器里复制图片文件（剪贴板为 `text/uri-list`）也能直接粘贴，会按 URI 读取本地文件。
- 输入里的 `@图片路径` 同样会读取并附加；其他 `@文件` 仍作为路径提示，让模型用 `read` 查看。
- 终端内联图片渲染暂不做，模型收到的是图片块。

## 项目指令

`AGENTS.md` 会被读进系统提示词。加载顺序是先全局、后项目，越靠后越具体：

1. `~/.agents/AGENTS.md`：跨工具的全局规则
2. `~/.cappi/AGENTS.md`：cappi 自己的全局规则（设置 `CAPPI_HOME` 后为 `$CAPPI_HOME/AGENTS.md`）
3. 从根目录逐级向下到当前工作目录，每层若有 `AGENTS.md` 都读入

单个文件最多 32 KiB，全部合计最多 64 KiB，超出的部分会截断并标记 `[truncated]`。改完文件后运行 `/reload` 重新加载。

## 技能

技能是含 `SKILL.md` 的目录，遵循 [Agent Skills](https://agentskills.io/specification) 规范。启动时从项目 `<cwd>/.agents/skills`（逐级向上到 git 仓库根）和用户 `~/.agents/skills` 发现技能，把名称、描述和路径放进系统提示词；模型需要时用 `read` 读取全文。TUI 里还可以用 `/skills` 列出技能、`/skill:<name> [说明]` 强制加载；改完技能文件后运行 `/reload` 重新扫描。

启动时 stderr 会显示加载了哪些技能。

## 安全

工具以当前用户权限运行，**没有沙箱**。不要让它跑不可信仓库里的危险命令。

`models.json` 允许字面 API Key（和 pi 一样），建议 `chmod 600`；更安全的做法是写 `$CAPPI_API_KEY`，把 key 放在环境变量里。

## 测试

```bash
gofmt -l .
go vet ./...
go test -race ./...
```

## 发布

发布和持续集成由 GitHub Actions 自动完成，无需本地执行正式发布命令，也不需要额外配置个人 Token：

- **CI**（`.github/workflows/ci.yml`）：推送到 `main` 或发起 PR 时自动运行 `gofmt` 检查、`go vet`、`go test -race ./...`，交叉编译全部四个发布目标，并验证 Makefile 与 CMake 的版本注入和测试入口。
- **Release**（`.github/workflows/release.yml`）：推送 `v` 开头的 tag 时先跑测试门禁，通过后由 GoReleaser 自动创建 GitHub Release 并上传产物。工作流已声明 `permissions: contents: write`，用仓库自带的 `GITHUB_TOKEN` 即可。

发布一个新版本的步骤（在本仓库 `main` 分支且本地代码已推送到 GitHub 的前提下）：

```bash
# 版本号不要带 v 以外的拼写差异，工作流用 ldflags 注入去掉 v 后的版本号
git tag -a v0.4.0 -m "release: v0.4.0"
git push origin v0.4.0
```

推送后打开 GitHub 仓库的 **Actions → Release** 页面查看进度，产物出现在 **Releases** 页面。

产物是 linux/darwin × amd64/arm64 四个平台的 `cappi_<版本>_<os>_<arch>.tar.gz`（单文件二进制 `cappi`）和 `checksums.txt`。

想发版前在本地预览四个平台的打包结果（不创建 Release、不联网上传，需要本机装有 GoReleaser v2），运行：

```bash
goreleaser release --snapshot --clean
# 或者用 Makefile 封装好的入口：
make snapshot
```

产物在 `dist/` 目录下，预览完用 `make clean` 清理（会连同根目录 `cappi` 和 `build/` 一起删除）。
