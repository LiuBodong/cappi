# cappi 设计文档

> 一个极简的终端编码智能体。参照 pi 的骨架，只保留让智能体真正好用的最小内核。

调研对象：`@earendil-works/pi-coding-agent` 1.10.0（npm，MIT，作者 Mario Zechner）。
文中对 pi 的描述来自该版本随包发布的文档、类型声明和编译后的实现。

---

## 1. cappi 是什么

cappi 是一个跑在终端里的编码助手：

- 你给一个目标，它读文件、改文件、跑命令，循环到任务完成。
- 一个二进制，一个配置文件，一个 JSONL 会话文件。
- 只连 OpenAI 兼容的 `/v1/chat/completions`（流式）。
- 只有四个工具：`read`、`write`、`edit`、`bash`。
- 没有插件，没有 MCP，没有子智能体，没有计划模式。

一句话：**把 pi 的内核抽出来，去掉所有外围，做成一个能读懂、能改、能发布的小工具。**

### 1.1 目标

| 目标 | 判断标准 |
|---|---|
| 极简 | 核心代码（不含 UI）控制在 3000 行以内；新增一个概念前先问能不能删掉另一个 |
| 可用 | 能完成"读代码 → 改代码 → 跑测试 → 修错"的完整闭环 |
| 可读 | 一个熟悉 Go 的工程师半天能读完核心代码 |
| 不丢上下文 | 长会话能自动压缩，继续工作不撞上下文上限 |
| 可恢复 | 进程退出后 `cappi --continue` 能接着干 |
| 单文件分发 | `go build` 得到一个静态二进制，无运行时依赖 |

### 1.2 非目标（明确不做）

- 多 provider。只做 OpenAI 兼容协议，其它协议以后再说。
- 扩展系统。没有 TypeScript 插件、主题包、包分发；技能只按 Agent Skills 规范加载（见 8.2），不提供扩展点。
- MCP、codemode、tool search、子智能体、计划模式。
- OAuth 登录。只认 API Key。
- 内置模型目录。模型名、上下文长度、价格全部由用户配置。
- 沙箱。工具以当前进程权限运行，这一点与 pi 相同。
- 用户粘贴图片、附件、剪贴板。`read` 能读磁盘上的图片文件，但输入框只收文本。

> 极简不是"功能少"，而是"每个保留下来的功能都不可再删"。
> 判断一个新功能该不该进 v1：删掉它，智能体还能不能完成编码闭环？能，就不进。

---

## 2. 调研：pi 的骨架

### 2.1 定位与设计哲学

pi 自称 "a minimal, extensible agent harness that you can make your own"。
它的做法是：内核很小，能力通过扩展长出来。

几个明确的设计选择：

- **默认只开四个工具**：`read`、`bash`、`edit`、`write`。`grep`、`find`、`ls` 存在但默认不启用，因为 shell 已经能做。
- **不做子智能体和计划模式**，让用户自己用扩展实现。
- **会话是树，不是线性记录**。回到任意节点就能开新分支，旧分支不删除。
- **同一个内核，五种前端**：交互式 TUI、print 一次性输出、JSON 事件流、RPC、进程内 SDK。
- **提示词按节组织**，每一节可以独立替换，而不是拼一个大字符串。

这套哲学值得抄。cappi 只抄内核，不抄扩展。

### 2.2 功能地图

| 能力 | pi 的做法 | cappi v1 |
|---|---|---|
| 交互式终端 | 全屏 TUI，转写区 + 编辑器 + 状态栏 | 全屏 TUI（欢迎面板 + 转写区 + 命令面板 + 框式编辑器 + 两行底栏） |
| 一次性执行 | `pi -p "..."` 输出最终文本 | 保留 |
| 机器可读输出 | `--mode json` 输出 JSONL 事件 | 保留（事件子集） |
| 外部控制 | `--mode rpc` 双向 JSONL | 不做 |
| 进程内嵌入 | TypeScript SDK | 不做 |
| 内置工具 | 8 个 | 4 个 |
| 图片 | 粘贴/拖拽输入 + read 返回附件 | read 返回附件，不做粘贴 |
| 会话 | JSONL 树 + 分支 + 恢复 | JSONL 树 + 恢复 |
| 上下文压缩 | 自动阈值 + 手动 `/compact` | 自动 + 手动 |
| 扩展 | TS 模块，注册工具/命令/UI | 不做 |
| 技能/提示模板/主题 | 文件发现 + 包分发 | 技能：按 Agent Skills 规范从 `.agents/skills` 加载；提示模板、主题不做 |
| 模型 | 几十个 provider，含 OAuth | 一个 OpenAI 兼容端点 |
| MCP / codemode | 内置扩展 | 不做 |
| 成本统计 | 按模型价格算钱 | 只统计 token |

### 2.3 代码分层

pi 拆成四个包，依赖方向是单向的：

```
pi-tui            终端组件（渲染、输入、主题）
   ↑
pi-coding-agent   产品层：工具、会话、压缩、提示词、CLI/TUI/SDK/RPC
   ↑
pi-agent-core     循环层：agent loop、工具执行、事件、队列
   ↑
pi-ai             接入层：统一消息、provider 流、usage、重试、模型目录
```

关键点：**循环层不认识任何具体 provider，也不认识任何具体工具**。
它只依赖 `Provider` 和 `Tool` 两个接口。产品层才把 OpenAI、read、bash 装进去。

cappi 照这个方向拆，但包更少：

```
ui           行模式 / TUI，只消费事件
   ↑
agent        循环、工具执行、事件
   ↑
ai           消息类型、Provider 接口、OpenAI 实现
tools        工具实现（被 agent 注入）
session      会话存储与上下文重建
compact      压缩（依赖 ai 和 session）
prompt       系统提示词、项目指令与技能
```

### 2.4 Agent 循环

这是整个项目最核心的一百行。pi 的行为可以概括为：

```
收到用户消息
  ↓
构建请求（系统提示词 + 当前分支历史 + 工具声明）
  ↓
流式请求模型 ──→ 边收边显示
  ↓
把 assistant 消息写进会话
  ↓
有 tool call?
  ├─ 没有 → 本轮结束；有排队消息就继续，否则退出
  └─ 有   → 执行工具（默认并行）→ 结果写进会话 → 回到"构建请求"
```

细节：

- **一轮（turn）= 一次 assistant 回复 + 它触发的全部工具调用及结果。**
- 同一批工具默认并行；只要有一个工具声明 `executionMode: sequential`，整批串行。
- 工具结果按调用顺序返回，即使执行完成顺序不同。
- 如果 assistant 因为输出长度限制被截断（`stopReason: "length"`），这批工具调用全部标记为失败，不执行——参数可能不完整。
- 支持"边跑边插话"：steering 消息在当前回合结束后插入；follow-up 消息等整个任务结束后插入。
- 中止会杀掉工具进程树，并把排队消息退回编辑器。

cappi v1 保留：循环、并行、按序返回、length 保护、中止。
v1 不做：steering / follow-up 队列（交互体验增强，后续再加）。

### 2.5 工具系统

每个工具由五部分组成：

1. **名字**
2. **给模型看的描述**
3. **JSON Schema 参数**
4. **给系统提示词用的一句话摘要**（snippet）
5. **给系统提示词用的行为准则**（guidelines）

pi 的系统提示词里，工具部分不是把 JSON Schema 全塞进去，而是每个人类可读的一句话：

```
- read: Read file contents
- bash: Execute bash commands (ls, grep, find, etc.)
- edit: Make precise file edits with exact text replacement...
- write: Create or overwrite files
```

Schema 通过 API 的 `tools` 字段单独传给模型。这个分工很聪明：提示词保持短，结构信息走协议字段。

工具的输出约定：

| 工具 | 成功输出 | 失败 |
|---|---|---|
| read | 文本内容 + 截断提示；图片返回说明文字 + 图片块 | 错误文本 |
| write | `Successfully wrote to <path>` | 错误文本 |
| edit | `Successfully edited <path> (N replacements)` | 错误文本 |
| bash | 合并的 stdout/stderr | 非零退出码时附 `Command exited with code N`，并标记为错误 |

**所有文本输出都有硬上限**：2000 行或 50KB，先到先算。
超出部分写到临时文件，结果里告诉模型文件路径。这条规则防止一次 `cat` 把上下文打爆。
图片是二进制，走另一套上限（长边 2000px、base64 后 4.5MB），见 6.1。

### 2.6 系统提示词

pi 把提示词切成有名字的节，用 XML 标签包起来：

```
<preamble>你是...</preamble>
<tools>- read: ...</tools>
<rules>- ...</rules>
<project_context><project_instructions path="...">...</project_instructions></project_context>
<skills>...</skills>
<model>...</model>
<cwd>/path/to/project</cwd>
```

好处：

- 节可以单独替换、追加、删除。
- 会话里可以只存"节的差异"，恢复时按顺序重放。
- 调试时一眼能看出是哪一节出了问题。

cappi 用同样的结构，保留五节：preamble、tools、rules、project_context、skills。

### 2.7 会话：JSONL 树

pi 的会话文件是 JSONL，每行一个条目：

```json
{"type":"session","version":3,"id":"...","timestamp":"...","cwd":"/path"}
{"type":"message","id":"a0b1c2d3","parentId":null,"timestamp":"...","message":{"role":"user","content":"...","timestamp":1733234401000}}
{"type":"message","id":"b2c3d4e5","parentId":"a0b1c2d3","timestamp":"...","message":{"role":"assistant","content":[...],"usage":{...},"stopReason":"toolUse","timestamp":1733234402000}}
{"type":"message","id":"c3d4e5f6","parentId":"b2c3d4e5","timestamp":"...","message":{"role":"toolResult","toolCallId":"call_123","toolName":"bash","content":[...],"isError":false,"timestamp":1733234403000}}
```

要点：

- `id` / `parentId` 构成树；当前叶子节点决定"活跃分支"。
- 分支只是从旧节点再挂一个子节点，不复制文件、不删除旧内容。
- 模型上下文 = 从叶子回溯到根的那条路径。
- 压缩不是删除，而是追加一条 `compaction` 条目，记录摘要和"从哪条开始保留"。

为什么值得学：线性历史只能"重来"，树可以"回到刚才那个岔路口试试另一条路"，而且不丢原来的工作。

cappi 保留树结构，支持 `--continue`、`/tree`、`/fork`。
保留结构几乎不花成本，事后加却要迁移文件格式。

### 2.8 压缩

触发条件：

```
当前上下文 token > 模型上下文窗口 - reserveTokens（默认 16384）
```

做法：

1. 从最新消息往回走，累计到 `keepRecentTokens`（默认 20000）为止，找到切点。
2. 切点只能落在 user 消息、assistant 消息等边界上，**不能落在 tool result 上**（它必须跟对应的 tool call 在一起）。
3. 把切点之前的消息序列化成文本，交给模型生成结构化摘要。
4. 追加一条 `compaction` 条目：摘要 + `firstKeptEntryId` + 压缩前 token 数。
5. 下次构建上下文时：系统提示词 + 摘要（作为 user 消息）+ 从 `firstKeptEntryId` 开始的消息。

摘要格式固定为：Goal / Constraints & Preferences / Progress / Key Decisions / Next Steps / Critical Context，外加读过的文件和改过的文件。

序列化时把 tool result 截断到 2000 字符，图片块只留一行占位符（不发送 base64），避免"摘要请求本身比被摘要的内容还大"。

cappi 完整保留这套机制。它不复杂，但没有它，长任务一定失败。

### 2.9 接口形态

pi 的同一套内核有五种用法：

| 形态 | 入口 | 适合 |
|---|---|---|
| 交互式 | `pi` | 人用 |
| print | `pi -p "..."` | 脚本、一次性任务 |
| JSON | `pi --mode json "..."` | 程序消费事件 |
| RPC | `pi --mode rpc` | 别的进程控制它 |
| SDK | `createAgentSession()` | 嵌进 Node 应用 |

共同点：**都走同一个 agent loop 和同一个 session manager**。UI 只是事件的消费者。

cappi v1 做前三种。RPC 和 SDK 不做，但事件类型按可序列化设计，以后加不难。

### 2.10 从 pi 值得抄的十条

1. 内核只做循环，UI 只消费事件。
2. 工具少而正交，其余交给 shell。
3. 会话用树，不用线性数组。
4. 压缩是必需品，不是优化项。
5. 工具输出必须有硬上限，完整内容落盘。
6. 流式增量是体验的核心，不是锦上添花。
7. 中断要杀进程组，不能只杀 shell。
8. 提示词分节，便于替换和调试。
9. 会话文件要人能读懂，出问题能手工修。
10. 兼容性靠小开关，不靠到处写 if。

---

## 3. cappi 总体设计

### 3.1 设计原则

1. **一个循环，多种前端。** 交互、print、json 共用同一个 `Agent.Run`。
2. **接口在边界，不在中间。** 只有 provider、tool、UI 三处抽象；业务代码直接调用。
3. **状态只有三份。** 内存里的消息、磁盘上的 JSONL、配置。没有隐藏的全局状态。
4. **失败要可解释。** 每个错误都带上下文：哪个工具、哪条命令、哪个文件、哪个 HTTP 状态码。
5. **不做"可能有用"的抽象。** 没有插件系统，没有事件总线，没有依赖注入容器。

### 3.2 数据流

```
                    ┌──────────────────────────────┐
                    │            ui                │
                    │  行模式 / TUI / JSON 输出     │
                    └──────────────▲───────────────┘
                                   │ Event
┌──────────┐   Prompt   ┌──────────┴───────────┐   ToolCall   ┌──────────────┐
│   CLI    │───────────▶│       agent          │─────────────▶│    tools     │
└──────────┘            │  loop / 并行 / 中止   │◀─────────────│ read/write/  │
                        └──────┬────────▲──────┘   Result     │ edit/bash    │
                               │        │                     └──────┬───────┘
                        Message│        │Context                     │
                               ▼        │                            │
                        ┌───────────────┴──────┐                     │
                        │       session        │◀────────────────────┘
                        │ JSONL 树 / 重建上下文 │        (工具不直接写会话)
                        └──────────┬───────────┘
                                   │ append
                                   ▼
                          ~/.cappi/sessions/*.jsonl
```

规则：**只有 agent 写会话**。工具返回结果，由 agent 决定怎么记录。
这样工具可以单独测试，也不会出现"工具偷偷改了历史"。

### 3.3 目录结构

```
cappi/
├── cmd/cappi/main.go          程序入口，只做参数解析和装配
├── internal/
│   ├── ai/
│   │   ├── types.go           Message / Block / ToolCall / Usage
│   │   ├── provider.go        Provider 接口、Request、Delta
│   │   ├── model.go           Model 配置与 token 估算
│   │   └── openai/
│   │       ├── client.go      请求构造、流式读取、错误映射
│   │       └── convert.go     内部消息 ↔ OpenAI 消息
│   ├── agent/
│   │   ├── agent.go           Run 循环
│   │   ├── event.go           事件类型
│   │   └── batch.go           并行工具执行与顺序收敛
│   ├── tools/
│   │   ├── registry.go        工具接口与注册表
│   │   ├── read.go
│   │   ├── image.go           图片嗅探、缩放、编码
│   │   ├── write.go
│   │   ├── edit.go
│   │   ├── bash.go
│   │   ├── truncate.go        行/字节双上限
│   │   └── paths.go           路径解析、按文件加锁
│   ├── prompt/
│   │   ├── prompt.go          分节构建
│   │   ├── agents.go          AGENTS.md 发现与加载
│   │   └── skills.go          Agent Skills 发现与加载
│   ├── session/
│   │   ├── session.go         JSONL 条目、读写、上下文
│   │   ├── memory.go          --no-session 的内存会话
│   │   └── list.go            会话列表（只读扫描）
│   ├── compact/
│   │   └── compact.go         阈值、切点、摘要、重建
│   ├── config/
│   │   ├── config.go          配置加载与优先级
│   │   └── models.go          models.json 与模型选择
│   └── ui/
│       ├── line.go            行模式 REPL（非 TTY 回退）
│       ├── render.go          行模式的流式渲染与代码块
│       ├── json.go            JSONL 事件输出
│       └── tui/
│           ├── tui.go         全屏 TUI 模型、事件循环、布局、底栏
│           ├── blocks.go      转写块渲染（欢迎面板/用户/助手/工具/遥测）
│           ├── frame.go       圆角面板（欢迎页与编辑器框）
│           ├── project.go     git 状态与运行时探测
│           ├── palette.go     命令面板与模糊匹配
│           ├── picker.go      通用选择器
│           ├── commands.go    斜杠命令
│           ├── markdown.go    glamour 渲染
│           └── theme.go       pi 风格配色
├── go.mod
└── DESIGN.md
```

---

## 4. 核心数据结构

### 4.1 消息

内部消息格式与 provider 无关。工具调用是 assistant 内容块的一种，工具结果是独立角色。

```go
package ai

type Role string

const (
    RoleSystem    Role = "system"
    RoleUser      Role = "user"
    RoleAssistant Role = "assistant"
    RoleTool      Role = "tool"
)

type BlockType string

const (
    BlockText     BlockType = "text"
    BlockThinking BlockType = "thinking"
    BlockToolCall BlockType = "tool_call"
    BlockImage    BlockType = "image"
)

type Block struct {
    Type     BlockType `json:"type"`
    Text     string    `json:"text,omitempty"`
    ToolCall *ToolCall `json:"tool_call,omitempty"`
    Image    *Image    `json:"image,omitempty"`
}

// Image 是 base64 编码的图片内容，不带 data: 前缀。
type Image struct {
    MIMEType string `json:"mimeType"` // image/png、image/jpeg
    Data     string `json:"data"`
}

type ToolCall struct {
    ID        string          `json:"id"`
    Name      string          `json:"name"`
    Arguments json.RawMessage `json:"arguments"`
}

type Message struct {
    Role       Role    `json:"role"`
    Content    []Block `json:"content"`
    ToolCallID string  `json:"toolCallId,omitempty"`
    ToolName   string  `json:"toolName,omitempty"`
    IsError    bool    `json:"isError,omitempty"`
    Usage      Usage   `json:"usage,omitempty"`
    StopReason string  `json:"stopReason,omitempty"`
    Timestamp  int64   `json:"timestamp"` // Unix 毫秒
}

type Usage struct {
    Input      int `json:"input"`
    Output     int `json:"output"`
    CacheRead  int `json:"cacheRead"`
    Total      int `json:"total"`
}
```

压缩摘要用一条 `RoleUser` 消息表示，内容用 `<conversation_summary>` 包起来。
不新增角色，provider 适配层就不用处理特殊情况。

图片按 base64 存进会话，不存路径：会话是唯一真相，路径可能被删改，回放不能依赖磁盘现状。
代价是会话文件变大，但只有模型真正读过图片时才会变大。

### 4.2 工具接口

```go
package tools

type Tool interface {
    Name() string
    Description() string
    Schema() json.RawMessage   // JSON Schema，只用于告诉模型
    Snippet() string           // 系统提示词里的一句话
    Guidelines() []string      // 系统提示词里的行为准则
    Sequential() bool           // 是否要求整批串行
    Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error)
}

type Result struct {
    Content []ai.Block
    IsError bool
    Details map[string]any
}

type Partial struct {
    Text string
}
```

参数校验不引入 JSON Schema 库：每个工具把 `call.Arguments` 解码到自己的参数 struct，再手写必填检查。
Schema 是给模型的契约，运行时的真相在 Go 代码里。这样少一个依赖，错误信息也更友好。

### 4.3 事件

```go
type Event interface{ event() }

type AgentStart struct{}
type TurnStart struct{}
type MessageStart struct{ Message ai.Message }
type MessageUpdate struct{ Delta Delta }   // 文本/思考/工具参数增量
type MessageEnd struct{ Message ai.Message }
type ToolStart struct{ Call ai.ToolCall }
type ToolUpdate struct{ ID, Text string }
type ToolEnd struct {
    Call     ai.ToolCall
    Result   tools.Result
    Err      error
    Duration time.Duration
}
type TurnEnd struct {
    Message     ai.Message
    ToolResults []ai.Message
}
type AgentEnd struct {
    Messages []ai.Message
    Err      error
}
type Notice struct{ Text string }          // 压缩、重试等提示
```

事件是单向的：agent 发，UI 收。
UI 不向 agent 传状态，所有控制通过 `context.Context` 和 `Agent.Prompt`。

---

## 5. Agent 循环

```go
func (a *Agent) Run(ctx context.Context, prompt string) error {
    a.emit(AgentStart{})
    defer a.emit(AgentEnd{})

    user := ai.UserMessage(prompt)
    if err := a.sess.AppendMessage(user); err != nil {
        return err
    }

    for turn := 0; turn < a.maxTurns; turn++ {
        if err := a.maybeCompact(ctx); err != nil {
            return err
        }

        msgs, err := a.sess.Context()      // 已应用压缩
        if err != nil {
            return err
        }

        a.emit(TurnStart{})
        reply, err := a.provider.Chat(ctx, ai.Request{
            System:    a.systemPrompt,
            Messages:  msgs,
            Tools:     a.registry.Declarations(),
            MaxTokens: a.model.MaxOutputTokens,
        }, a.onDelta)
        if err != nil {
            return a.failTurn(err)
        }

        if err := a.sess.AppendMessage(reply); err != nil {
            return err
        }
        a.emit(MessageEnd{reply})

        calls := reply.ToolCalls()
        if len(calls) == 0 {
            a.emit(TurnEnd{Message: reply})
            return nil
        }

        // 输出被 token 上限截断时，参数可能不完整，全部拒绝。
        if reply.StopReason == "length" {
            results := a.registry.RejectTruncated(calls)
            return a.recordAndContinue(results)
        }

        results := a.registry.RunBatch(ctx, calls) // 默认并行，按调用顺序返回
        for i, r := range results {
            a.sess.AppendToolResult(calls[i], r)
        }
        a.emit(TurnEnd{Message: reply, ToolResults: results})
    }
    return fmt.Errorf("reached max turns (%d)", a.maxTurns)
}
```

几个不变量：

1. **一轮最多一次模型请求。** 工具结果全部落盘后才进入下一轮。
2. **只要有 tool call 就继续**，不看 `finish_reason` 是不是 `stop`。
3. **工具结果顺序 = 调用顺序**，与完成顺序无关。
4. **任何一条消息写盘失败都终止运行。** 会话是唯一真相，不能容忍半截状态。
5. **中止用 context**，不设"停止标志位"。所有阻塞点都接受 ctx。

### 5.1 并行工具执行

```go
func (r *Registry) RunBatch(ctx context.Context, calls []ai.ToolCall) []CallResult {
    results := make([]CallResult, len(calls))
    if r.anySequential(calls) {
        for i, c := range calls {
            results[i] = r.runOne(ctx, c)
        }
        return results
    }
    var wg sync.WaitGroup
    for i, c := range calls {
        wg.Add(1)
        go func(i int, c ai.ToolCall) {
            defer wg.Done()
            results[i] = r.runOne(ctx, c)
        }(i, c)
    }
    wg.Wait()
    return results
}
```

`runOne` 做四件事：查工具、校验参数、执行、把 panic 变成错误结果。
任何工具 panic 都不能拖垮进程。
`CallResult` 带 tool 结果消息、`Result`、错误和耗时；消息由 agent 写进历史，其余给 UI 事件用。

### 5.2 中止

- 第一次 `Ctrl+C`：取消当前 context。模型请求断开，bash 杀进程组。
- 第二次 `Ctrl+C`：直接退出进程。
- 中断后会话保留已经完成的部分；未完成的 assistant 消息不落盘。

---

## 6. 工具实现

四个工具，不多不少。

### 6.1 read

Schema：

```json
{
  "type": "object",
  "properties": {
    "path":   {"type": "string", "description": "Path to the file to read (relative or absolute)"},
    "offset": {"type": "integer", "description": "Line number to start reading from (1-indexed)"},
    "limit":  {"type": "integer", "description": "Maximum number of lines to read"}
  },
  "required": ["path"]
}
```

行为：

- 相对路径基于工作目录解析。
- **先嗅探，再分支。** 读文件头 512 字节比对魔数（png、jpeg、gif、webp、bmp），命中就走图片分支；不看扩展名，扩展名会骗人。
- 文本分支输出纯文本，**不加行号**（与 pi 一致；edit 用精确文本匹配，不需要行号）。
- 超过 2000 行或 50KB 时截断，末尾附：
  ```
  [Showing lines 1-2000 of 5000. Use offset=2001 to continue.]
  ```
- 单行超过 50KB 时，不返回内容，只告诉模型这一行多大、建议用什么命令看。
- 用 `bufio.Reader` 而不是 `bufio.Scanner`：Scanner 默认 64KB 的行长度限制会在压缩文件、minified JS 上直接报错。
- 文本分支的二进制检测：前 8KB 含 `\x00` 则拒绝，提示用 bash 的 `file` 或 `xxd`。图片也是二进制，但嗅探先命中，不会走到这里。

`Description()` 里明确写出支持图片和格式，模型才知道可以对截图调用 read。

#### 图片分支

- `offset` / `limit` 对图片没有意义，忽略。
- 支持 png、jpeg、gif、webp、bmp。动图（gif / apng）只取第一帧；svg 是文本，走文本分支。
- 先用 `DecodeConfig` 读尺寸，再决定是否完整解码：文件超过 32MB，或任一边超过 12000px，直接拒绝。防止一张解压炸弹把进程打爆。
- 上限：长边 2000px，base64 后 4.5MB。
  - 原图在上限内且格式可直接发送（png / jpeg / webp）：原样发送，不重编码，不损失画质。gif、bmp、动图会解码后重编码。
  - 超限：按比例缩小（`golang.org/x/image/draw` 的 CatmullRom），同时试 PNG 和 JPEG（质量 80），取能放进上限的更小者；都放不进就继续降尺寸，JPEG 质量依次降到 70 / 55 / 40。
  - 缩完仍然超限：返回文本说明，不返回图片。
- 成功时返回两个块：说明文字 + 图片块。
  ```
  Read image file screenshots/login.png [image/png] (1280x720, 340KB)
  ```
  如果缩放过，说明文字再补一行坐标换算提示：
  ```
  [Image: original 4000x3000, displayed at 2000x1500. Multiply coordinates by 2.00 to map to original image.]
  ```
- `model.supportsImages` 为 false 时只返回说明文字，末尾加 `Current model does not accept image input.`，不解码、不缩放。此时 `Description()` 也不提图片，避免模型做无用调用。

### 6.2 write

Schema：`{ path, content }`。

行为：

- 父目录不存在就递归创建。
- 已存在则整体覆盖。
- 不做"先读再写"检查。模型要覆盖是它的决定。
- 返回 `Successfully wrote to <path>`。

### 6.3 edit

Schema：

```json
{
  "type": "object",
  "properties": {
    "path": {"type": "string"},
    "edits": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "oldText": {"type": "string"},
          "newText": {"type": "string"}
        },
        "required": ["oldText", "newText"]
      }
    }
  },
  "required": ["path", "edits"]
}
```

规则：

- 每个 `oldText` 必须在原文中**恰好出现一次**。0 次报"没找到"，多次报"找到 N 处，请给更多上下文"。
- 多个编辑都针对原始文件匹配，互不重叠。先校验全部，再一次性替换。
- 替换从后往前做，避免前面的替换改变后面的偏移。
- **保留文件原有的行尾风格**：检测是否含 `\r\n`，匹配前统一成 `\n`，写回时还原。
- 保留 BOM。
- 返回 `Successfully edited <path> (N replacements)`，替换数同时放进 `Result.Details`，UI 用一行结果说明改了什么。

### 6.4 bash

Schema：

```json
{
  "type": "object",
  "properties": {
    "command": {"type": "string", "description": "Shell command to execute"},
    "timeout": {"type": "number", "description": "Timeout in seconds (optional)"}
  },
  "required": ["command"]
}
```

行为：

- Unix 用 `/bin/bash -lc <command>`，这样 `.bashrc` 里的 PATH 能生效。
- `cmd.Dir = cwd`。
- 系统提示词引导优先用 `rg` / `fd`；工具本身不检查命令，缺失时模型自行回退到 `grep` / `find`。
- stdout 和 stderr 合并成一条流（与 pi 一致），模型看到的是真实终端顺序。
- 独立进程组：`SysProcAttr{Setpgid: true}`。超时或取消时 `kill(-pgid, SIGKILL)`，连子进程一起杀。
- 无默认超时。模型可以传 `timeout`。UI 的 `Ctrl+C` 随时可中断。
- 退出码非 0 时：结果标记 `IsError = true`，正文末尾加 `\n\nCommand exited with code N`。
- 输出超限时，完整内容写到 `os.TempDir()/cappi-bash-*.log`，结果里给出路径。

### 6.5 截断

统一的截断器，read 和 bash 共用：

```go
const (
    MaxLines = 2000
    MaxBytes = 50 * 1024
)

func Truncate(s string) (out string, info Info)
```

规则：

1. 先按字节算，超过 50KB 就切。
2. 再按行算，超过 2000 行就切。
3. 两者取更小者。
4. 截断提示必须告诉模型"怎么继续看"，而不只是"被截断了"。

截断器只处理文本。图片走自己的上限：

```go
const (
    MaxImageDimension = 2000
    MaxImageBase64    = 4.5 * 1024 * 1024 // base64 之后的长度
)
```

### 6.6 路径与并发

- `Resolve(path)`：`~` 展开 → 相对路径拼 cwd → `filepath.Abs` → `filepath.Clean`。
- 不限制必须待在 cwd 内。模型可以用绝对路径。这是编码智能体的正常需求。
- 每个绝对路径一把 `sync.Mutex`（`sync.Map` 存），保证同一文件的 edit/write 不交叉。
- 不同文件之间完全并行。

### 6.7 为什么只有四个工具

`grep`、`find`、`ls` 都能用 bash 代替（提示词引导优先用 `rg` / `fd`）。多一个工具就多一份 schema、多一段提示词、多一组边界情况。
pi 默认也只开四个，说明这四个覆盖了绝大多数编码任务。

什么时候加：当评测显示模型频繁用 bash 拼出低效的搜索命令，且失败率明显时，再加专用工具。没有数据就不加。

---

## 7. 模型接入

### 7.1 配置

模型目录放在 `~/.cappi/models.json`，字段名和 pi 对齐；运行时行为放在 `~/.cappi/config.json`。

`~/.cappi/models.json`：

```json
{
  "default": "gpt-load/local-proxy/Qwen4-35B-A3B",
  "providers": {
    "gpt-load": {
      "name": "GPT-load",
      "baseUrl": "http://localhost:3001/v1",
      "apiKey": "$CAPPI_API_KEY",
      "api": "openai-completions",
      "models": [
        {
          "id": "local-proxy/Qwen4-35B-A3B",
          "name": "Qwen4 35B A3B",
          "reasoning": true,
          "thinkingLevelMap": {
            "off": "none",
            "minimal": null,
            "low": "low",
            "medium": null,
            "high": "high",
            "xhigh": "xhigh",
            "max": null
          },
          "input": ["text", "image"],
          "contextWindow": 262144,
          "maxTokens": 16384
        }
      ]
    }
  }
}
```

规则：

- `apiKey` 可以是字面值，也可以是 `$NAME` 环境变量插值；`apiKeyEnv` 是显式写法，二者取先有值的那个。
- `api` 省略时默认 `openai-completions`，其它值报错。
- 模型选择：`--model` > `CAPPI_MODEL` > `default` > 唯一的模型。
- `--model` 和 `CAPPI_MODEL` 接受 `provider/model` 或裸 model id；裸 id 命中多个 provider 时报错。
- `input` 含 `image` 时该模型支持图片，read 才会把图片送进上下文。
- `thinkingLevelMap` 把等级映射到端点接受的值；`null` 表示该等级不可用。`off` 映射到 `"none"` 时真正关闭思考。
- 思考等级：`config.json` 的 `thinkingLevel` 是默认值，`/think` 在运行时覆盖；只有 map 里非 null 的等级可选。
- 没有 `models.json` 时退回下面的单模型配置。

`~/.cappi/config.json`（运行时行为，可只写需要覆盖的项）：

```json
{
  "model": {
    "id": "gpt-4o",
    "baseUrl": "https://api.openai.com/v1",
    "apiKeyEnv": "OPENAI_API_KEY",
    "supportsImages": true,
    "contextWindow": 128000,
    "maxOutputTokens": 16384,
    "temperature": 0,
    "maxTokensField": "max_completion_tokens"
  },
  "thinkingLevel": "low",
  "compaction": {
    "enabled": true,
    "reserveTokens": 16384,
    "keepRecentTokens": 20000
  },
  "maxTurns": 100
}
```

`model` 对象里的 `id` / `baseUrl` / `apiKeyEnv` / `supportsImages` / `contextWindow` / `maxOutputTokens` 只在没有 `models.json` 时使用；`temperature`、`maxTokensField`、`streamUsage`、`reasoningContent`、`extraHeaders` 始终作为运行时开关生效。`thinkingLevel` 是默认思考等级，`/think` 在运行时覆盖。

优先级：命令行参数 > 环境变量 > 配置文件 > 默认值。模型选择单独一条：`--model` > `CAPPI_MODEL` > `models.json` 的 `default` > 唯一的模型。

环境变量：

| 变量 | 作用 |
|---|---|
| `CAPPI_API_KEY` | 覆盖当前模型的 API Key |
| `OPENAI_API_KEY` | 没有 `models.json` 时的默认 `apiKeyEnv` |
| `CAPPI_BASE_URL` | 覆盖当前模型的端点 |
| `OPENAI_BASE_URL` | 没有 `models.json` 时的默认端点 |
| `CAPPI_MODEL` | 模型选择器（provider/model 或 model id） |
| `CAPPI_HOME` | 配置与会话根目录，默认 `~/.cappi` |

`CAPPI_API_KEY` 会覆盖 `models.json` 里的 `apiKey`。`models.json` 允许字面 key（和 pi 一样），文件权限设为 0600；不想落盘就写 `$CAPPI_API_KEY`。

`supportsImages` / `input` 不含 `image` 时，read 仍能识别图片文件，只是返回文字说明。端点其实不支持图片却打开它，会在请求时得到 400。

### 7.2 消息映射

| 内部 | OpenAI Chat Completions |
|---|---|
| `RoleSystem` | `{"role":"system","content":...}` |
| `RoleUser` | `{"role":"user","content":...}` |
| `RoleAssistant` + text | `{"role":"assistant","content":"..."}` |
| `RoleAssistant` + tool calls | `{"role":"assistant","content":null,"tool_calls":[...]}` |
| `RoleTool` | `{"role":"tool","tool_call_id":"...","content":"..."}` |
| `RoleUser` + image | `{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:<mime>;base64,..."}}]}` |
| `RoleTool` + image | tool 消息只发文本；图片块搬到紧随其后的一条 user 消息 |

注意：

- assistant 只有工具调用、没有文本时，`content` 发 `null` 还是 `""` 因端点而异。默认 `null`，配置项 `nonNullAssistantContent` 可切成 `""`。
- 部分兼容端点要求 tool 消息带 `name`。配置项 `toolResultName` 控制。
- thinking 内容（DeepSeek 的 `reasoning_content`）v1 只解析、显示，不回放。回放规则各家不同，等有明确需求再做。

#### 工具结果里的图片

Chat Completions 的 tool 消息只接受文本片段，这是协议限制。所以 tool 结果里的图片块在构造请求时被"搬"到紧随其后的一条 user 消息：

```json
{"role":"tool","tool_call_id":"call_1","content":"Read image file login.png [image/png] (1280x720, 340KB)"}
{"role":"user","content":[
  {"type":"text","text":"[Image from the read tool result above]"},
  {"type":"image_url","image_url":{"url":"data:image/png;base64,iVBOR..."}}
]}
```

规则：

- 一次工具批次里的所有图片，按调用顺序放进同一条 user 消息。
- 会话里图片仍留在 tool 结果上（provider 无关的真相）；搬移只发生在请求构造时，所以重放同一会话得到完全相同的请求。
- tool 消息的文本已经写了文件名、尺寸，模型靠它把图片和路径对上。
- user 消息同时有文本和图片时，`content` 用数组；只有文本时仍发字符串，兼容老端点。
- SDK 的 tool 消息只支持文本片段，所以这里一律搬移；等端点确实支持、且需要省掉这条 user 消息时，再考虑手写 wire。

### 7.3 请求

```json
{
  "model": "gpt-4o",
  "messages": [...],
  "tools": [
    {
      "type": "function",
      "function": {
        "name": "read",
        "description": "Read the contents of a file...",
        "parameters": { "type": "object", "...": "..." }
      }
    }
  ],
  "tool_choice": "auto",
  "stream": true,
  "stream_options": { "include_usage": true },
  "max_completion_tokens": 16384,
  "temperature": 0,
  "reasoning_effort": "low"
}
```

`reasoning_effort` 只在当前思考等级在 `thinkingLevelMap` 里映射到字符串时发送。

### 7.4 流式解析

用官方 `openai-go/v3` SDK 的流式接口，核心循环：

```go
stream := client.Chat.Completions.NewStreaming(ctx, params)
defer stream.Close()

var text strings.Builder
var thinking strings.Builder
calls := map[int64]*toolCallAcc{}

for stream.Next() {
    chunk := stream.Current()
    if len(chunk.Choices) > 0 {
        d := chunk.Choices[0].Delta
        if d.Content != "" {
            text.WriteString(d.Content)
            onDelta(Delta{Kind: Text, Text: d.Content})
        }
        // reasoning_content（DeepSeek）和 reasoning（vLLM 系）都是非标准字段，
        // v3 把它们放在 ExtraFields 里。ExtraFields 的 Valid() 为 false，但 Raw() 可读。
        for _, key := range []string{"reasoning_content", "reasoning"} {
            f, ok := d.JSON.ExtraFields[key]
            if !ok {
                continue
            }
            var s string
            if json.Unmarshal([]byte(f.Raw()), &s) == nil && s != "" {
                thinking.WriteString(s)
                onDelta(Delta{Kind: Thinking, Text: s})
                break
            }
        }
        for _, tc := range d.ToolCalls {
            acc := calls[tc.Index]
            if acc == nil { acc = &toolCallAcc{Index: tc.Index}; calls[tc.Index] = acc }
            if tc.ID != "" { acc.ID = tc.ID }
            if tc.Function.Name != "" { acc.Name += tc.Function.Name }
            acc.Args.WriteString(tc.Function.Arguments)
            onDelta(Delta{Kind: ToolArgs, Index: int(tc.Index), Text: tc.Function.Arguments})
        }
    }
    if chunk.Usage.TotalTokens > 0 {
        usage = fromSDKUsage(chunk.Usage)
    }
}
if err := stream.Err(); err != nil { ... }
```

工具调用必须按 `index` 累积：流式分片里，第一片带 id 和函数名，后续片只有参数片段。

停止原因映射：

| OpenAI `finish_reason` | 内部 `StopReason` | 行为 |
|---|---|---|
| `stop` | `stop` | 正常结束 |
| `tool_calls` | `tool_calls` | 执行工具 |
| `length` | `length` | 有工具调用则全部拒绝，否则提示输出被截断 |
| `content_filter` | `error` | 报错 |
| 缺失 | 按有无工具调用推断 | 兼容端点常见 |

### 7.5 兼容性开关

真实世界的"OpenAI 兼容"差异很大。把这些差异集中成配置，不要散落在代码里：

| 开关 | 默认 | 解决什么 |
|---|---|---|
| `maxTokensField` | `max_completion_tokens` | 老端点只认 `max_tokens` |
| `streamUsage` | `true` | 端点不支持 `stream_options` 时关掉 |
| `nonNullAssistantContent` | `false` | 要求空 assistant 内容为 `""` |
| `toolResultName` | `false` | tool 消息需要 `name` |
| `reasoningContent` | `true` | 是否解析 `reasoning_content` / `reasoning` |
| `extraHeaders` | 空 | 网关需要的自定义头 |

第一次遇到 400 且错误信息提到未知字段时，自动去掉对应字段重试一次，并把建议写进错误信息。
用户不用读源码就知道该改哪个开关。

### 7.6 错误与重试

| 情况 | 处理 |
|---|---|
| 网络错误、连接重置 | 指数退避重试，最多 3 次，基数 2s，上限 60s |
| HTTP 429 | 有 `Retry-After` 就按它等，否则退避 |
| HTTP 5xx | 重试 |
| HTTP 401/403 | 立即失败，提示检查 Key |
| HTTP 400 | 不重试；尝试识别未知字段并给出配置建议 |
| 上下文超限 | 压缩一次后重试；再失败则报错 |
| 流中途断开 | 已收到的部分保留；已经输出过增量时不自动重试，避免重复内容 |
| 用户取消 | 不重试，返回 `context.Canceled` |

重试期间 UI 显示 `retry 2/3 in 4s: 529 overloaded`，不要静默等待。

### 7.7 为什么用官方 SDK

项目规则要求优先官方组件。`openai-go/v3` 是官方维护、活跃、许可证兼容的选择，处理了 HTTP、SSE、错误类型和重试。导入路径是 `github.com/openai/openai-go/v3`，包名仍是 `openai`。

它有两个已知限制：

1. 非标准字段不会映射成结构体字段，要从 `JSON.ExtraFields` 手动取（`reasoning_content` 已经这么做）。
2. 严格类型不接受某些端点的怪异响应。

因此 `ai.Provider` 是接口，`ai/openai` 是它的一个实现。
如果某个目标端点确实无法用 SDK 跑通，就在同目录加一个手写 wire 实现（约 200 行），上层一行不改。
这个退路保留，但不提前实现。

---

## 8. 系统提示词

每次运行开始时构建一次。结构照 pi，五节：

```text
You are cappi, a coding assistant running in the terminal. Help users inspect
files, run commands, and modify code.

<tools>
- read: Read file contents
- write: Create or overwrite files
- edit: Make precise file edits with exact text replacement
- bash: Execute bash commands (rg, fd, etc.)
</tools>

<rules>
- Use read to examine files instead of cat or sed.
- Use write only for new files or complete rewrites.
- Use edit for targeted changes. Batch changes to one file in a single call.
- Prefer rg (ripgrep) over grep and fd/fdfind over find when searching or listing files.
- Use bash for shell work such as running tests and other commands.
- Prefer dedicated tools over shell equivalents when they exist.
- Be concise in your responses.
- Show file paths clearly when working with files.
</rules>

<project_context>
<project_instructions path="AGENTS.md">
...项目自己的规则...
</project_instructions>
</project_context>

<skills>
The following skills provide specialized instructions for specific tasks.
Use the read tool to load a skill's file when the task matches its description.
Resolve relative paths against the skill's directory (parent of SKILL.md). Use absolute paths in tool calls.

<available_skills>
  <skill>
    <name>skyrim-mod</name>
    <description>处理《上古卷轴5》MOD 的汉化与数据编辑。汉化 MOD 或修改插件数据时使用。</description>
    <location>/home/you/.agents/skills/skyrim-mod/SKILL.md</location>
  </skill>
</available_skills>
</skills>
```

设计要点：

- **工具摘要不是 schema。** 一句话说清"什么时候用它"，参数细节走 API 字段。
- **规则来自工具。** 每个工具的 `Guidelines()` 自动并入 rules，加工具不用改提示词。
- **项目指令单独成节。** 出问题能一眼看出是项目规则还是系统规则导致的。
- **技能按需加载。** 提示词只放名称、描述和 SKILL.md 路径，完整指令由模型用 read 读取，不常驻上下文。
- **不写 cwd。** 工作目录是进程的隐式状态，模型需要时自己跑 `pwd`。
- **不写"你必须先计划再行动"之类的流程话术。** 循环本身就是流程。

### 8.1 AGENTS.md 发现

从 cwd 向上走到根目录，收集每一层的 `AGENTS.md`。
越靠近 cwd 的文件越靠后（优先级越高，模型更倾向遵守后面的）。

限制：

- 单个文件最大 32KB，超出截断并提示。
- 总大小最大 64KB。
- 文件读取失败只警告，不中断。

不读 `CLAUDE.md`、`.cursorrules` 等。一个约定，减少猜测。

### 8.2 Skills 发现

技能遵循 [Agent Skills 规范](https://agentskills.io/specification)：一个含 `SKILL.md` 的目录就是一个技能。frontmatter 是 YAML，`name` 和 `description` 必填，正文是完整指令；技能目录里的脚本和参考资料按相对路径引用。

加载位置，项目优先：

1. `<cwd>/.agents/skills`，再逐级向上直到 git 仓库根（含）；没有 git 仓库就走到文件系统根。
2. `~/.agents/skills`。

规则：

- 目录里有 `SKILL.md` 就当作技能根，不再向子目录递归；否则递归子目录寻找。点开头目录和 `node_modules` 跳过。
- `description` 缺失或为空：告警并跳过；超过 1024 字符：告警但仍加载。
- `name` 缺省取目录名；必须是 `a-z0-9-`、最长 64 字符、不允许首尾或连续连字符。违规告警但仍加载。
- 同名技能保留最先发现的（项目优先于用户），后来的告警。
- 提示词只注入 `name`、`description`、`SKILL.md` 绝对路径；模型匹配到任务时用 `read` 加载全文，相对路径按技能目录解析。
- 启动时把加载了哪些技能和告警打到 stderr，与 AGENTS.md 一致。
- TUI 提供 `/skill:<name>` 显式调用；`disable-model-invocation` 字段暂不支持，所有技能都会展示给模型。

---

## 9. 会话与上下文

### 9.1 文件位置

```
~/.cappi/sessions/--data-Code-Go-cappi--/20261212T143000_<uuid>.jsonl
```

目录名由 cwd 转义而来：去掉开头的 `/`，把 `/`、`\`、`:` 换成 `-`，两端加 `--`。
这样同一个项目天然分到一组，也不会因为目录名里的特殊字符出问题。

### 9.2 条目格式

第一行是头，其余每行一个树节点：

```json
{"type":"session","version":1,"id":"019...","timestamp":"2026-12-12T14:30:00.000Z","cwd":"/data/Code/Go/cappi"}
{"type":"message","id":"a0b1c2d3","parentId":null,"timestamp":"2026-12-12T14:30:05.000Z","message":{"role":"user","content":[{"type":"text","text":"看看这个项目"}],"timestamp":1765549805000}}
{"type":"message","id":"b2c3d4e5","parentId":"a0b1c2d3","timestamp":"2026-12-12T14:30:09.000Z","message":{"role":"assistant","content":[{"type":"tool_call","tool_call":{"id":"call_1","name":"read","arguments":{"path":"README.md"}}}],"stopReason":"tool_calls","usage":{"input":1200,"output":30,"total":1230},"timestamp":1765549809000}}
{"type":"compaction","id":"c3d4e5f6","parentId":"b2c3d4e5","timestamp":"2026-12-12T15:00:00.000Z","summary":"## Goal\n...","firstKeptEntryId":"b2c3d4e5","tokensBefore":142000}
```

条目类型：

| type | 作用 | 进模型上下文 |
|---|---|---|
| `session` | 文件头 | 否 |
| `message` | 对话消息 | 是 |
| `compaction` | 压缩摘要 | 是（摘要） |
| `branch_summary` | 离开分支时的摘要 | 是（摘要） |
| `model_change` | 模型切换 | 否（但影响后续请求） |
| `session_info` | 会话名 | 否 |
| `label` | 节点标签（`targetId` + `label`） | 否 |

v1 写 `session`、`message`、`compaction`、`branch_summary`、`model_change`、`session_info`、`label`。旧版本读到不认识的类型会保留在树里但不放进上下文，所以新增条目不会破坏已有会话。

用户中断回合时追加一条 `message` 条目，内容是 `<user_interrupt>用户取消了本次回答，请等待用户的下一条指示。</user_interrupt>`，角色是 user，因此会进入下一轮请求的上下文，模型能看出上一轮是被打断的。界面重放和会话树把这条消息显示成「用户取消」，不展示标签原文。

### 9.3 构建上下文

```
1. 从当前叶子沿 parentId 回溯到根，得到路径
2. 找路径上最后一条 compaction
   - 没有：全部 message
   - 有： compaction 摘要 + 从 firstKeptEntryId 到叶子之间的 message
3. 丢掉 system 消息（系统提示词每次重新构建）
4. 转成内部 Message
```

为什么系统提示词不落盘：它由配置和 AGENTS.md 决定，每次启动都可能变。
落盘会让"改了 AGENTS.md 但旧会话还在用旧规则"变成隐形的坑。
代价是无法精确回放历史请求，但我们不需要回放。

### 9.4 写入

- 每条消息处理完立即 `Append`：序列化 → 写一行 → `Flush`。
- 进程崩溃最多丢最后一条不完整的行。
- 读取时遇到解析失败的行：跳过、记录警告、继续。不要因为一行坏掉就拒绝整个会话。
- 单进程独占写。打开会话时用 `flock` 加锁，第二个进程报错退出。

### 9.5 恢复

```bash
cappi --continue          # 当前目录最近的会话
cappi --session <id>      # 指定会话
```

恢复时：

- 校验 header 里的 cwd 是否存在。不存在就报错，不自动切换目录（避免工具跑错地方）。
- 重建上下文，显示历史消息（可选，默认只显示最后几条）。
- 新消息接在当前叶子后面。

---

## 10. 压缩

### 10.1 触发

```
estimatedTokens(context) > contextWindow - reserveTokens
```

估算：

- 优先用上一次请求返回的 `usage.input`，它最准。恢复会话时，从最后一条带 `usage` 的 assistant 消息恢复这个基准，之后只估算尾部新增消息。
- 没有 usage 时按字符估算：ASCII 字符算 0.25 token，CJK 字符算 1 token。
  纯 `len(bytes)/4` 会严重低估中文。
- 图片块按固定 1200 token 估算（pi 用 4800 字符 / 4）。不按 base64 长度算，否则一张图会被当成几十万 token。

检查时机：每轮工具结果写完后、下一次模型请求前。
另外，provider 返回上下文超限错误时，强制压缩一次再重试。

### 10.2 切点

从最新消息往前累计 token，达到 `keepRecentTokens` 时停。
切点只能落在 user / assistant 消息上，不能落在 tool 结果上。

如果一条 user 消息后面跟了很长的工具链，整体超过保留预算，就在这条链中间的 assistant 消息处切。
被切掉的链前缀单独摘要，和更早的历史摘要合并。

### 10.3 摘要请求

系统提示词：

```text
You summarize a coding session so another assistant can continue the work.
Be concrete. Preserve decisions, file paths, commands, and open problems.
Do not invent facts. Do not continue the conversation.
```

用户内容：序列化后的对话 + 固定模板：

```markdown
## Goal
[用户想完成什么]

## Constraints & Preferences
- [用户提出的要求]

## Progress
### Done
- [x] [已完成]

### In Progress
- [ ] [进行中]

### Blocked
- [阻塞点]

## Key Decisions
- **[决定]**: [理由]

## Next Steps
1. [下一步]

## Critical Context
- [继续工作所需的数据]

<read-files>
path/to/file
</read-files>

<modified-files>
path/to/changed
</modified-files>
```

消息序列化格式：

```text
[User]: ...
[Assistant]: ...
[Assistant tool calls]: read(path="foo.ts"); bash(command="go test ./...")
[Tool result]: ...
```

tool result 截断到 2000 字符；图片块写成一行 `[image: image/png]`，不发送 base64。thinking 不参与摘要。有上一次压缩时，把它的摘要作为 `[Previous summary]` 放在最前面。

### 10.4 写入与重建

摘要成功后追加 `compaction` 条目：

```json
{
  "type": "compaction",
  "id": "f6g7h8i9",
  "parentId": "e5f6g7h8",
  "timestamp": "...",
  "summary": "...",
  "firstKeptEntryId": "c3d4e5f6",
  "tokensBefore": 142000,
  "details": {
    "readFiles": ["..."],
    "modifiedFiles": ["..."]
  }
}
```

重建时，摘要作为一条 user 消息插入最前面：

```text
<conversation_summary>
...摘要...
</conversation_summary>
```

### 10.5 失败处理

- 摘要请求失败：不写 compaction，保留原上下文，继续当前任务；UI 警告。
- 摘要结果为空：视为失败。
- 压缩后仍然超限：报错，建议用户 `/new` 或换更大上下文的模型。
- 连续两次压缩没有降低估算 token：停止自动压缩，避免死循环；no-gain 的那次不写 compaction 条目。

### 10.6 手动压缩

`/compact` 立即压缩，可带一段说明：

```text
/compact 重点保留数据库迁移的方案
```

这段说明追加到摘要请求里，作为额外要求。

---

## 11. 命令行与交互

### 11.1 命令

```bash
cappi                          # 交互模式
cappi "修复登录测试"            # 交互模式，先执行这条
cappi -p "解释这个仓库"         # 一次性，输出最终文本
cappi --mode json "列出文件"    # 一次性，输出 JSONL 事件
cappi --continue               # 继续当前目录最近的会话
cappi --session <id>           # 继续指定会话
cappi --session-id <id>        # 同上
cappi --fork                   # 把当前/最近会话分叉成新会话
cappi --resume                 # 编号选择会话
cappi --no-session             # 不落盘
cappi --model gpt-4o           # 覆盖模型（provider/model 或 model id）
cappi --base-url <url>         # 覆盖端点
cappi --version
```

标准输入不是 TTY 且没有参数时，读 stdin 作为 prompt：

```bash
git diff | cappi -p "审查这个改动"
```

退出码：`0` 成功，`1` 错误，`130` 用户中断。

### 11.2 交互模式（TUI）

stdin 和 stdout 都是终端时启动全屏 TUI（bubbletea v2），布局参照 pi 与 `pi-open-tui` 插件：

```text
 cappi 0.1.0  / 查看命令 · ctrl+j 换行 · esc 中断
 ╭─ cappi 0.1.0 ────────────────────────────────────────────╮
 │ 终端编码智能体                              Commands       │
 │                                             /help 命令     │
 │ qwen · think high                           /skills 技能   │
 │ ~/code/cappi                                /model 模型    │
 │                                             /reload 重载   │
 │                                             /quit 退出     │
 │                                                            │
 │ [Context] ~/code/cappi/AGENTS.md                           │
 │ [Skills] esp-idf-iot-config, skyrim-mod                    │
 ╰───────────────────────────────────────────────────────────╯

 › 给 read 工具加上图片支持
 ● read(internal/tools/read.go)
   └  running
 ✓ read(internal/tools/read.go)
   └  Done · 842 lines · 12ms
   读文件……（Markdown 渲染，代码块带底色）
 ✓ 12.4s · ↑1200 ↓240 · 58 tok/s · ttft 0.8s
╭───────────────────────────────────────────────────────────╮
│ › 给 cappi 一个任务，/ 查看命令                            │
╰──────────────── enter 发送 · ctrl+j 换行 · / 命令 · esc 中断 ╯
 ~/code/cappi  ⎇ main +1 ~2 ?3 ⇡1⇣2        ▰▰▱▱▱▱▱▱ 18% · 24k/128k
 main · qwen · think high                  ↑24k (U 2k + R 22k) ↓3.1k
```

规则（对应用户的 UI 偏好：让界面自己说话，不堆小字）：

- 欢迎面板常驻转写区顶部：品牌框、模型与思考等级、cwd、`Commands` 快捷入口、`[Context]` / `[Skills]` 加载结果；告警以提示行接在后面。
- 用户消息是整行背景条；助手文本流式显示，消息结束后按 Markdown 渲染（glamour，按宽度折行，跟随终端明暗切换 dark/light 配色）；标题层级由粗体和颜色区分，不保留 `#`/`##`/`###` 语法标记；思考内容暗色斜体。
- 工具行紧凑：`● name(args)`，结束时补 `  └  Done/Failed · 明细 · 耗时`；`edit` 显示 `+N -M`、`write` 显示行数、`read` 显示行数。输出预览 4 行，`Ctrl+O` 展开全文。
- 每个回合结束追加遥测行：总耗时、`↑输入 ↓输出`、生成速度（输出 token / 生成秒数，不含工具时间）、`ttft`（回合开始到首个增量）、`stall`（输出中 ≥1s 的空档）。
- 临时通知（复制、粘贴、模型切换、设置保存等）以浮层显示在屏幕右上角，约 3 秒后消失；错误同时写入转写区，避免重要信息被错过。
- 每次提交分配一个运行代次，AgentEnd 与 turnDone 都带代次；旧运行迟到的事件直接丢弃，不能清掉新一轮的 running/cancel，否则 Esc 会失效。
- 事件通道压满时 emit 随 ctx 取消立即退出；Esc 当场结束本回合并让在途事件过期，不必等 turnDone 排到队尾。一次订阅把积压事件批量取完，避免上千条 delta 把按键挤出消息循环。
- 用户取消后在转写区留一条「用户取消」提示（右上角也闪一次），会话里同时追加对应的中断消息；重新打开会话或查看会话树时，这条消息仍显示为提示而不是原始标签。
- 思考块按原始文本渲染（不做 Markdown），逐行丢掉空白行并分别套样式，模型输出的长串换行不会留下大片空白，也不会被多行样式对齐补成整行空格。
- 流式输出期间整屏重排限制在 50ms 一次，思考块也按 150ms 缓存重排；转写很长时不会因为每个 token 都全量刷新而卡住按键。
- 输入框是圆角框，命令面板嵌在框内，底部边框内嵌按键提示；窄终端自动缩短提示。
- 编辑器用终端真实光标，`cursorStyle` 对应 block / bar / underline；每帧把 textarea 的内部坐标加上面板边框偏移后写进 `tea.View.Cursor`。选择器、搜索和提示输入占用键盘时隐藏光标，避免它停在不可输入的输入框里。
- 两行底栏，字段随宽度按优先级收缩：
  - 第一行：cwd（超长折叠）或运行状态（spinner、阶段、耗时、近 2s 的实时 tok/s）、git 段（分支、`+暂存 ~修改 ?未跟踪 !冲突`、`⇡ahead⇣behind`，非仓库时省略）、右侧上下文条（8 格进度、百分比、`已用/窗口`）。
  - 第二行：会话名、运行时（go.mod / package.json / pyproject.toml 等探测）、模型、思考等级、token 累计（有缓存时拆成 `U 未缓存 + R 缓存`）。
  - 收缩顺序：cwd 变 basename → 去掉 git 明细 → 上下文只留百分比 → 去掉运行时/思考/会话名；右侧 token 变成 `↑in ↓out` 再变成 `↑in`。
- git 状态用 `git status --porcelain=v2 --branch` 读取（2s 超时，`GIT_OPTIONAL_LOCKS=0`），启动时加载，工具结束与回合结束时刷新（500ms 节流），失败时静默省略。
- 上下文条与 token 数来自 agent 的 `LastInputTokens()` / `Usage()`；没有窗口信息时只显示已用 token。进度条用实心 `█` 和淡色轨道 `░`，颜色按占用连续渐变：0% 绿 → 70% 黄 → 90% 红，填充、轨道和百分比共用同一个插值色。请求被 Esc 取消或失败时上下文没有变化，保留上一次的 token 数；压缩、换模型、回退后按当前历史重新估算上下文大小，底栏不会掉回 0%。不足 1% 时显示 `0.5%` 而不是四舍五入成 `0%`。

输入（键位可用 `~/.cappi/keybindings.json` 覆盖，空数组禁用）：

- `Enter` 发送；运行中改为排队 steering。`Alt+Enter` 排 follow-up，`Alt+Up` 取回最后一条排队内容。
- `Ctrl+J` 或 `Shift+Enter` 换行。
- `Esc` 关闭命令面板或选择器；运行中中断当前回合（保留 steering、清空 follow-up，D1）。
- 空闲且输入框为空时，500ms 内连按两次 `Esc` 打开对话树选择器；选中助手等节点即回退到该分支，选中用户消息则把原文放回输入框、leaf 移到该消息之前，可直接编辑重发（照 pi 的双击语义，单击取消不延迟）。两种回退都会先问一次是否把离开的分支压缩成摘要（`branchSummary.enabled`，`skipPrompt` 可跳过询问）；摘要只覆盖分叉点之后被放弃的消息。
  - 面板占满整屏，照 pi 的 Session Tree 排版：顶部是标题、键位提示、搜索行和两条分隔线；中间用 `├` / `└` / `│` 画分支，单链保持同一缩进，只有分叉才多一层；当前行整行高亮，底部显示 `(当前位置/总数)`。
  - `↑↓` 移动，`←→` 翻页，`Ctrl+←/→` 折叠当前分支或跳到父/子节点，`Ctrl+X` 复制选中内容；输入文字即模糊搜索。
  - 过滤：`Ctrl+D` 默认（隐藏模型切换、会话名和只有工具调用的助手消息）、`Ctrl+T` 隐藏工具结果、`Ctrl+U` 只看用户消息、`Ctrl+L` 只看带标签的节点、`Ctrl+A` 全部；`Ctrl+O` / `Ctrl+Shift+O` 循环切换。
  - `Shift+L` 给选中节点打标签，`Shift+T` 显示标签时间。标签作为 `label` 条目追加到会话末尾，不改写历史，也不进入模型上下文。
- `Ctrl+C` 第一次取消当前操作或关闭面板，空闲时只提示。1 秒内连续按第二次才退出，按其他键会撤销退出确认。
- `↑/↓` 历史输入（多行输入时先移动光标，到首/末行再翻历史）；`PgUp/PgDn` 滚动；`Ctrl+O` 展开工具输出。
- `Shift+Tab` 循环思考等级；`Ctrl+T` 显示/隐藏思考块；`Ctrl+L` 模型选择器；`Ctrl+P` / `Ctrl+Shift+P` 模型循环。
- `Ctrl+G` 外部编辑器；`Ctrl+X` 复制最后回复；`Ctrl+V` 粘贴剪贴板图片；`Ctrl+D` 空输入退出；`Ctrl+Z` 挂起。
- `Ctrl+Shift+F` 增量搜索转写；`Ctrl+Shift+↑/↓` 上下一条用户消息；鼠标滚轮滚动，点击工具行展开，拖选文本松开即复制。
- 输入 `/` 弹出命令面板，模糊搜索；`↑↓` 选择，`Tab` 补全，`Enter` 执行。`/model `、`/think ` 会补全参数。

斜杠命令：

| 命令 | 作用 |
|---|---|
| `/help` | 显示命令 |
| `/new`（`/clear`） | 开新会话 |
| `/model [selector]` | 查看/切换模型 |
| `/think [level]` | 查看/切换思考等级 |
| `/session` | 当前会话信息 |
| `/sessions` | 列出当前目录的会话 |
| `/resume` | 选择会话恢复 |
| `/tree` | 显示会话树 |
| `/fork <id>` | 从指定条目开新分支 |
| `/compact [说明]` | 手动压缩 |
| `/skills` | 列出已加载技能 |
| `/skill:<name> [说明]` | 显式加载技能：SKILL.md 全文作为用户消息注入当前回合 |
| `/reload` | 重新加载 AGENTS.md 与技能，重建系统提示词 |
| `/name [name]` | 查看/设置会话名（写 `session_info` 条目） |
| `/copy` | 复制最后一条回复到剪贴板（`tea.SetClipboard`） |
| `/settings` | 打开四页设置面板，改动立即写 `tui.json` |
| `/export [path]` | 导出 HTML（`.jsonl` 或 `--jsonl` 时导出 JSONL） |
| `/import <path>` | 导入会话；原目录不可用时选择 Continue / Fork / Cancel |
| `/clone` | 在当前叶子复制为新会话 |
| `/hotkeys` | 从当前键位表生成快捷键说明 |
| `/quit` | 退出 |

命令面板和 `/skill:*` 都从同一张注册表生成，`/skills` 与 `/skill:*` 随 `/reload` 更新。

### 11.3 print 模式

只输出最后一条 assistant 的文本内容，末尾一个换行。
工具调用过程不输出。加 `--verbose` 时把工具事件写到 stderr，stdout 保持干净。

### 11.4 JSON 模式

每行一个 JSON 对象，事件名用 camelCase：

```json
{"type":"session","id":"...","cwd":"/path","model":"gpt-4o"}
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_update","delta":{"kind":"thinking","text":"..."}}
{"type":"message_update","delta":{"kind":"text","text":"Hello"}}
{"type":"tool_execution_start","toolCallId":"call_1","toolName":"read","args":{"path":"README.md"}}
{"type":"tool_execution_end","toolCallId":"call_1","toolName":"read","isError":false,"durationMs":12}
{"type":"message_end","message":{"role":"assistant","...":"..."}}
{"type":"turn_end","message":{"role":"assistant","...":"..."}}
{"type":"agent_end","messages":[...]}
{"type":"queue_update","steering":1,"followUp":0,"kind":"steering","text":"改一下刚才的判断"}
{"type":"user_message","message":{"role":"user","...":"..."},"queued":true}
{"type":"tool_execution_update","toolCallId":"call_1","text":"最后几行输出"}
```

stdout 只放 JSONL，日志全部走 stderr。`delta.kind` 可以是 `text`、`thinking` 或 `tool_args`；压缩等提示以 `notice` 事件出现。
`agent_end` 里如果带图片块，会包含 base64 数据；消费方要按需过滤，别直接往日志里倒。

### 11.5 非 TTY 回退（行模式）

stdin 或 stdout 不是终端时（管道、重定向、CI），退回纯文本行模式 REPL：不用 alt-screen，不加 ANSI 配色，工具行仍是一行一条 `● / ✓ / ✗`。适合 `cappi "..." | tee` 这类脚本用法。

行模式保留基础命令（`/new`、`/model`、`/think`、`/session`、`/sessions`、`/resume`、`/tree`、`/fork`、`/compact`、`/help`、`/quit`）；完整命令集（技能、重载、命名、复制、快捷键）在 TUI 中。print/json 模式不经过任何交互层。

两个交互层共用同一个 agent 循环、会话和工具实现，只是渲染方式不同。

---

## 12. 配置

### 12.1 文件

```
~/.cappi/models.json      模型目录（含可选的每百万 token 单价 cost）
~/.cappi/config.json      运行时配置
~/.cappi/tui.json         TUI 外观/底栏/遥测配置（独立文件，D9）
~/.cappi/keybindings.json 键位覆盖（action → 键或键数组，空数组禁用）
<project>/.cappi/config.json   项目配置（可选）
```

项目配置只允许覆盖少数安全项：`model.id`、`compaction`、`maxTurns`。
**不允许**项目配置设置 `baseUrl`、`apiKeyEnv`、`extraHeaders`——防止克隆一个仓库就把它变成代理。

### 12.2 默认值

| 项 | 默认 |
|---|---|
| `model.id` | 无，必须配置 |
| `model.baseUrl` | `https://api.openai.com/v1` |
| `model.apiKeyEnv` | `OPENAI_API_KEY` |
| `model.supportsImages` | false |
| `model.contextWindow` | 128000 |
| `model.maxOutputTokens` | 16384 |
| `model.temperature` | 0 |
| `thinkingLevel` | `low` |
| `steeringMode` | `all`（或 `one-at-a-time`） |
| `followUpMode` | `all`（或 `one-at-a-time`） |
| `branchSummary.enabled` | true |
| `branchSummary.skipPrompt` | false |
| `compaction.enabled` | true |
| `compaction.reserveTokens` | 16384 |
| `compaction.keepRecentTokens` | 20000 |
| `maxTurns` | 100 |

`models.json` 里省略 `contextWindow` / `maxTokens` 时，分别取 128000 / 16384。`model.*` 这一组默认值只在没有 `models.json` 时决定模型。

### 12.3 首次运行

没有配置文件时：

- 不弹交互式向导（极简）。
- 打印一段可直接复制的 `models.json` 示例，然后退出。
- 如果环境变量齐全，直接开始，不强制写文件。

---

## 13. 安全

工具以当前用户权限运行。没有沙箱，这一点必须写在 README 和 `--help` 里。

具体措施：

1. **密钥优先走环境变量。** `models.json` 允许 pi 风格的字面 `apiKey`，也可以写 `$ENV`；文件权限 0600，日志里永远不打印。
2. **项目配置不能改端点。** 防止供应链式的请求劫持。
3. **AGENTS.md 是提示词注入面。** 来自不可信仓库的指令可能让模型执行危险命令。文档提醒用户；v1 不做自动信任确认（极简），但启动时显示加载了哪些 AGENTS.md。
4. **技能也是提示词注入面。** `~/.agents/skills` 和项目 `.agents/skills` 下的技能会被模型读取并执行其中的指令。启动时显示加载了哪些技能；项目技能建议审查后再运行。
5. **图片也是不可信输入。** 截图里的文字会原样进入模型上下文，read 不做 OCR 过滤或内容审查。
6. **bash 不经过 shell 转义处理。** 命令就是命令。这是设计，不是漏洞。
7. **临时文件权限 0600。** 里面可能包含命令输出和文件内容。
8. **不在结果里回显 API Key。** 错误信息过一遍脱敏。

不做：权限确认弹窗、命令白名单、只读模式。这些会显著改变交互节奏，等有人真的需要再加。

---

## 14. 测试

### 14.1 单元测试

| 模块 | 用例 |
|---|---|
| `tools/edit` | 唯一匹配、0 匹配、多匹配、多个非重叠编辑、重叠编辑报错、CRLF 保留、BOM 保留 |
| `tools/truncate` | 按行截断、按字节截断、单行超限、正好等于上限 |
| `tools/read` | offset/limit、文件不存在、二进制拒绝、空文件、图片嗅探、模型不支持图片时的降级 |
| `tools/image` | 魔数嗅探、缩放上限、JPEG 降级、超大图拒绝、动图取第一帧 |
| `tools/bash` | 退出码、stderr 合并、超时杀进程组、输出截断 |
| `ai/openai` | 文本流、工具调用分片、usage、缺少 finish_reason、400/429/500、reasoning_effort |
| `agent` | 工具循环、length 拒绝、思考等级映射、usage 累计、max turns |
| `session` | 追加、读取、坏行跳过、compaction 重建、列表、叶子回溯 |
| `compact` | 切点不落在 tool 结果、保留预算、摘要格式、失败不破坏会话 |
| `prompt` | 分节顺序、AGENTS.md 从近到远、大小上限 |
| `prompt/skills` | SKILL.md 发现、frontmatter 校验、冲突优先级、XML 转义 |
| `ui/render` | 代码块围栏、缩进、颜色、未闭合代码块 |
| `ui/tui` | 命令面板过滤、提交与事件循环、工具块预览与展开、Markdown 回退、流式 Markdown 与宽度重排、转写行缓存一致性、通知分层配色、选择行箭头与对齐、代码框与 [Copy] 命中、面板宽度、git 解析、运行时探测、两行底栏收缩、token 格式化 |
| `ui/json` | 事件字段、工具参数、durationMs、并发 Emit 的行完整性 |
| `config` | 默认模型/思考等级写回只改目标字段、保留未知字段、文件不存在时创建 |

### 14.2 假 provider

agent 的测试不碰网络。定义一个 `scriptedProvider`：按顺序返回预设的 assistant 消息。

```go
type scripted struct{ replies []ai.Message }
func (s *scripted) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
    m := s.replies[0]
    s.replies = s.replies[1:]
    return m, nil
}
```

用它验证：

- 无工具调用时一轮结束
- 有工具调用时继续
- 多个工具并行但结果顺序稳定
- `length` 截断时工具全部拒绝
- 思考等级映射到 `reasoning_effort`
- 自动压缩触发、no-gain 停止
- 取消后不再请求

### 14.3 HTTP 测试

`ai/openai` 用 `httptest.NewServer` 返回手写 SSE：

```text
data: {"choices":[{"delta":{"content":"你"}}]}

data: {"choices":[{"delta":{"content":"好"}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read","arguments":"{\"path\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"README.md\"}"}}]}}]}

data: {"choices":[{"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}

data: [DONE]
```

断言：文本拼接正确、工具参数完整、usage 正确、请求体字段符合预期。
再补一个含图片 tool 结果的用例：断言 tool 消息只有文本，图片出现在紧随其后的 user 消息里，`url` 以 `data:image/png;base64,` 开头。

### 14.4 端到端

```bash
go test ./... -run E2E
```

启动 mock server，跑 `cappi -p`，验证 stdout 只有最终文本、退出码为 0。
再跑一个失败场景，验证退出码为 1 且 stderr 有可读错误。

### 14.5 质量门

```bash
gofmt -l .          # 必须为空
go vet ./...
go test -race ./...
```

CI 跑这三条；`-race` 必须打开，事件会从并行工具 goroutine 进入输出与 TUI。不加 golangci-lint，减少工具链负担；需要时再加。

---

## 15. 实现里程碑

每个里程碑都以"能跑"为验收标准，不做纯脚手架。

### M0 骨架（可对话）

- `cmd/cappi` + config + ai 类型
- OpenAI 兼容 provider，流式文本
- `cappi -p "你好"` 能返回模型输出

验收：对着任意兼容端点，单轮问答成功；错误信息可读。

### M1 工具循环

- read（文本 + 图片）/ write / edit / bash
- 工具注册表、并行执行、截断
- 系统提示词 + 工具声明
- 多轮循环、length 保护、Ctrl+C

验收：能完成"读文件 → 改文件 → 跑测试"三步任务。

### M2 会话与压缩

- JSONL 会话、`--continue`
- 上下文重建
- 自动压缩 + `/compact`

验收：连续对话 50 轮不超上下文；重启后能接着干。

### M3 交互体验

- 全屏 TUI、流式渲染、工具背景行、spinner
- 命令面板与斜杠命令
- Markdown 渲染与状态栏

验收：日常使用不觉得别扭；不需要每次看日志才能知道它在干什么。

### M4 机器接口

- `--mode json`
- `--no-session`、`--model` 等参数
- 稳定的事件字段

验收：写一个脚本消费 JSONL，能统计每轮的工具调用和 token。

### M5 打磨与发布

- 重试、错误分类、兼容开关
- 会话列表：`/session`、`/sessions`、`/resume`、`--resume`
- goreleaser：linux/darwin × amd64/arm64
- README、配置示例、演示 GIF

验收：陌生人按 README 五分钟能跑起来。

### 之后（不进 v1）

- 用户图片输入（粘贴、拖拽、剪贴板）
- steering / follow-up 队列
- `grep` / `find` / `ls` 专用工具
- RPC 模式
- 成本计算

---

## 16. 依赖

运行环境：Go 1.26 及以上（开发环境为 1.27）。`openai-go/v3` 和 `golang.org/x/*` 的最新版都要求 Go 1.26，最低版本跟着它们走。标准库覆盖 HTTP、JSON、进程和信号处理，只有下面这些确实省事的库才引入。

版本是 2026-12-12 的最新稳定版，写进 `go.mod` 后不自动升级。

| 依赖 | 版本 | 用途 | 为什么选它 |
|---|---|---|---|
| `github.com/spf13/cobra` | v1.10.2 | 命令行 | 事实标准，子命令和帮助信息免费 |
| `github.com/openai/openai-go/v3` | v3.111.0 | 模型接入 | 官方 SDK，流式和错误处理成熟 |
| `github.com/google/uuid` | v1.6.0 | 会话 ID | 简单可靠，支持 UUIDv7 |
| `go.yaml.in/yaml/v3` | v3.0.6 | SKILL.md frontmatter | YAML 官方维护版，frontmatter 是 YAML |
| `golang.org/x/term` | v0.49.0 | 终端检测 | 官方扩展库 |
| `golang.org/x/image` | v0.49.0 | 图片解码与缩放 | 官方扩展库，补齐 bmp/webp 解码和 CatmullRom 缩放 |
| `charm.land/bubbletea/v2` | v2.3.0 | 全屏 TUI | Go TUI 事实标准，v1 已标记弃用 |
| `charm.land/bubbles/v2` | v2.2.2 | 输入与滚动组件 | 与 bubbletea v2 配套 |
| `charm.land/glamour/v2` | v2.1.0 | Markdown 渲染 | 终端 Markdown 渲染成熟 |
| `charm.land/lipgloss/v2` | v2.1.1 | 样式 | 与 bubbletea v2 配套 |

v1 的直接依赖就这几行：

```go
module cappi

go 1.26.0

require (
    charm.land/bubbles/v2 v2.2.2
    charm.land/bubbletea/v2 v2.3.0
    charm.land/glamour/v2 v2.1.0
    charm.land/lipgloss/v2 v2.1.1
    github.com/google/uuid v1.6.0
    github.com/openai/openai-go/v3 v3.111.0
    github.com/spf13/cobra v1.10.2
    go.yaml.in/yaml/v3 v3.0.6
    golang.org/x/image v0.49.0
    golang.org/x/term v0.49.0
)
```

四个 charm 依赖只被 `internal/ui/tui` 引用，agent、工具、会话层不依赖任何 UI 库。间接依赖由 `go mod tidy` 补进 `go.mod` 和 `go.sum`。

刻意不引入：

- JSON Schema 校验库。Schema 只给模型看，运行时用手写检查。
- 配置库。标准库 `encoding/json` 够用，环境变量覆盖手写十几行。
- 日志库。`log/slog` 够用。
- 文件锁库。单进程写入，进程内 mutex 足够。
- diff 库。v1 不展示 diff，只在工具行显示替换数；真需要时再引入。
- 测试框架。标准库 `testing` 够用。

---

## 17. 与 pi 的对照

| 维度 | pi | cappi |
|---|---|---|
| 语言 | TypeScript / Node 22+ | Go |
| 代码规模 | 多包 monorepo | 单模块，核心约 3000 行 |
| 扩展 | 完整的 TS 扩展体系 | 无 |
| 工具 | 8 个内置 + 扩展工具 | 4 个 |
| 图片 | 粘贴/拖拽 + read 返回附件 | read 返回附件，无粘贴 |
| 会话 | JSONL 树 + 分支 + 分享 | JSONL 树 + 恢复 |
| 压缩 | 自动 + 分支摘要 + 扩展钩子 | 自动 + 手动 |
| 前端 | 全屏 TUI / print / JSON / RPC / SDK | 全屏 TUI / print / JSON |
| 模型 | 几十个 provider、OAuth、本地模型 | 一个 OpenAI 兼容端点 |
| 提示词 | 分节 + 技能 + 模型信息 | 分节 + 技能 + AGENTS.md |
| 权限 | 项目信任（为了扩展） | 无（没有扩展可加载） |
| 分发 | npm / 安装脚本 / 单文件二进制 | `go build` 单文件 |

保留的内核：循环、四个工具、会话树、压缩、分节提示词、流式事件。
去掉的外围：扩展、提示模板、包管理、MCP、codemode、多 provider、OAuth、RPC、SDK、主题、键位。

---

## 18. 待定问题

这些不影响 M0-M2 开工，先记录：

1. **Windows 支持。** v1 只保证 Linux/macOS。bash 工具在 Windows 上需要 PowerShell 版本，或者明确不支持。
2. **多模型切换。** `/model` 已支持，变更写入 `model_change` 条目；恢复会话时暂不自动应用，仍按配置默认模型启动。
3. **thinking 回放。** DeepSeek 等模型要求多轮工具调用时回传 `reasoning_content`。等实际接入时按端点验证。
4. **成本统计。** 价格表容易过时，v1 只统计 token。要算钱就让用户配单价。
5. **会话列表。** `/sessions`、`/resume` 和 `--resume` 都已提供编号列表。
6. **工具确认。** 是否给 bash 加"危险命令确认"？倾向不加，保持 pi 的节奏；需要时用外部沙箱。
7. **技能的显式控制。** TUI 已有 `/skill:<name>` 强制加载；`disable-model-invocation` 仍忽略，所有技能都会展示给模型。

---

## 19. 最后：什么情况下算成功

- 新同事看一遍 DESIGN.md，能说出 agent loop 的五步。
- 核心目录里没有"不知道谁在用"的文件。
- 加一个新工具只需要写一个文件、实现五个方法、注册一行。
- 长任务跑到上下文快满时，用户不需要干预。
- 出问题时，打开会话 JSONL 就能看懂发生了什么。

如果其中任何一条做不到，说明极简失败了，应该继续删。

---

## 20. PLAN 落地记录（2026-12-13）

本节记录 `PLAN.md` 第一轮实现的架构变化与决策结果，详细勾选进度见 PLAN.md。

### 20.1 输入与运行中交互

- Agent 增加 steering / follow-up 队列（`internal/agent/queue.go`）。steering 在每次模型调用前、工具结果之后注入；follow-up 在无工具调用的一轮结束后作为新用户消息继续。两种队列各有 `all` / `one-at-a-time` 模式（`steeringMode` / `followUpMode`）。
- 注入的消息写会话 JSONL 并触发 `UserPrompt` 事件；队列变化触发 `QueueUpdate`，JSON 模式输出 `queue_update`。
- 中断按 D1 处理：保留 steering，清空 follow-up。
- TUI 运行中 Enter 排队 steering、Alt+Enter 排队 follow-up、Alt+Up 取回；状态行显示计数。
- 键位集中在 `internal/ui/tui/keymap.go`，默认表覆盖 pi 常用键；`keybindings.json` 支持覆盖与空数组禁用，冲突时自定义绑定优先。
- 鼠标滚轮、工具行点击展开、拖选复制（copy-on-select）、`Ctrl+Shift+F` 搜索、`Ctrl+Shift+↑/↓` 用户消息跳转已落地。

### 20.2 信息密度

- `hideThinking` + `thinkingPeek.lines`（0/1/2）：隐藏时显示思考尾部预览，结束时冻结为对勾；`Ctrl+T` 临时切换。
- 工具视图：bash 通过 `Registry.OnProgress` 流式上报最后 3 行（100ms 节流），工具状态点每秒脉动；read/bash/edit/write 的摘要细化并透出截断原因；`edit`/`write` 提供行级 diff 与 chroma 语法高亮（16 行，`Ctrl+O` 展开）；`toolView.mode` 支持 compact / native（默认 compact，D6）。
- 底栏：hostname、缓存命中率、成本、stash、detached 短哈希与 tag、删除/重命名计数、`footerCwdFormat`、inline footer、`✓ done 1m23s`、上下文与缓存率语义配色均已接入；16 个 `footerSegments` 与 7 个 `telemetry` 开关驱动显示。
- 临时提示改为右上角浮层（`toast.go`），按显示宽度截断避免 CJK 换行；错误仍保留在转写区。
- 图标统一走 `internal/ui/tui/icons.go`，auto 只按 TTY/TERM/locale/SSH 选择，不探测字体。
- 运行时探测移植 pi-open-tui 的 53 种定义（`runtime.go`），缓存上限 32，Python 优先读 `.venv/pyvenv.cfg`，失败仍显示名称。

### 20.3 配置与设置

- 新增 `~/.cappi/tui.json`（D9），逐字段容错：类型错误只回退该字段并给出启动警告，JSON 整体损坏时回退全部默认。
- `/settings` 四页面板（常规/外观/底栏/遥测），改动立即保存；`Tab/←→` 翻页，`↑↓` 选择，`Enter/Space` 切换，`Esc` 关闭。
- 决策：`/settings` 而非 `/open-tui`（D10）；inline footer 已实现但默认关闭（D7）；成本用 `models.json` 的 `cost` 本地估算（D8）。

### 20.4 会话

- `/export`、`/import`、`/clone`、`--fork`、`--session-id` 已实现；HTML 导出复用 goldmark。
- 会话选择器支持搜索（名称/ID/路径）、`Ctrl+S` 排序、`Ctrl+F` 仅命名、`Ctrl+R` 重命名（追加 `session_info`）、`Ctrl+D` 删除（优先 `trash`）。
- 会话新增可选条目 `branch_summary`：离开分支时可复用压缩摘要请求生成摘要，按 D12 新条目可被旧文件安全跳过，读入时作为上下文摘要消息插入。
- `/share`、`/bug` 按 D11 不做。

### 20.5 工具与上下文

- 图片输入：模型声明支持 image 时，`Ctrl+V` 读取剪贴板图片（wl-paste / xclip / osascript），`@图片路径` 读取文件，二者缩放后附加到用户消息；终端内联渲染仍后置。
- 未新增 grep/find 工具；`read`/`bash` 的既有路径保持不变。

### 20.6 后续

未完成、按计划后置的项：undo/kill-ring（D3）、logo 与随机命令提示（D7）、拖拽图片 / `@file` 展开、终端内联图片（D15）、P6 机器接口（RPC/SDK/扩展/MCP 等）。

### 20.7 稳定性与性能修正（2026-12-13）

- **JSON 模式并发写**：工具进度来自 `Registry.RunBatch` 的并行 goroutine，`ui.JSON.Emit` 写入共享 `json.Encoder` 会产生数据竞争和交错行。`JSON` 增加互斥锁，并补 `-race` 下的并发回归测试。
- **用量统计**：`Agent.Usage()` 从“每次遍历全部会话条目”改为在消息落盘时增量累加；底栏每帧调用不再随会话变长而变慢，`Reset` / `AttachSession` 时重算。`usage` 与 `lastInput` 由 `statsMu` 保护，避免底栏在 TUI goroutine 读取时与 agent goroutine 写入竞争。
- **转写行缓存**：已定稿块切分后的行缓存在 `historyLines`，流式期间只重建当前块，避免每个 delta 重新切分整段转写。
- **流式 Markdown**：助手块在流式期间每 150ms 重排一次 Markdown，定稿时立即重排；宽度变化时按新宽度重排，不再只在回合结束时排版。
- **源码卫生**：`search.go` 中的裸 ESC 控制字符改为 `\x1b` 转义。
- **仓库**：初始化 git，`.gitignore` 排除构建产物与本地编辑器配置；质量门统一为 `go test -race ./...`。

### 20.8 选择器默认值（2026-12-13）

- 模型选择器（`Ctrl+L` / `/model`）与思考等级选择器（`/think`）支持 `Ctrl+S`：立即应用当前项并写成默认。
- 模型默认值只改 `models.json` 顶层的 `default`，思考等级只改 `config.json` 的 `thinkingLevel`；两者都用临时文件 + rename 原子写入，未知字段原样保留。
- 当前生效项在列表里用对勾标记，打开面板时直接把光标放在该项上，标题旁提示 `ctrl+s 设为默认`，避免把“选中高亮”误读成“当前值”。
- 所有选择列表统一行首：选中为 `-> `，未选中用四个空格对齐；选中行用 `SelectedBg` 铺满面板内宽。
- 保存动作通过 `tui.Config.SetDefaultModel` / `SetDefaultThinking` 回调交给 `main` 接线，TUI 不直接读写配置文件。

### 20.9 通知配色（2026-12-13）

- 通知按语义分四类：信息（紫 `Accent` + `Info` 图标）、成功（绿 `Green` + `Done`）、警告（黄 `Yellow` + `Stall`）、错误（红 `Red` + `Deleted`）。
- 之前所有通知都走警告样式：黄色图标配灰底，连“模型已切换”“已设为默认”这种成功提示也像警告；`toastSuccess` 定义了却从未使用。
- 成功类走 `addSuccess`（复制、导出、导入、恢复、重命名、切换模型/思考等级等），限制与失败提示走 `addWarn`，中性状态保留 `addNotice`。
- 停留时间：信息/成功 3 秒，警告 5 秒，错误 6 秒；错误同时保留在转写区。

### 20.10 代码块与复制按钮（2026-12-13）

- 围栏代码块改为 pi-open-tui 风格的圆角框：上边框 `╭─ lang ───── [Copy] ╮`，正文左右各留 2 列内边距，下边框 `╰────╯`；框宽贴合内容，最宽不超过转写列宽。
- 语法高亮走 chroma（`terminal16m`，深色 monokai / 浅色 github），与 diff 预览保持一致；制表符按 4 列展开后排版，复制时保留原文。
- 定稿后才显示 `[Copy]`；流式期间保留框但不显示标签，避免复制到未完成的代码。宽度不足时退回无框缩进，不会把边框挤爆。
- `renderMarkdown` 按围栏把内容切成 Markdown 片段与代码块，分别渲染后拼接；未闭合围栏按代码块处理，流式也能边写边套框。
- glamour 内置 dark/light 样式会给 H2~H6 补 `## ` 之类的前缀，且这几级样式完全相同；这里复制一份样式并清空前缀，按主题配色给每级不同的颜色，前三级加粗、后两级不加粗，层级依次变淡。助手块的渲染缓存按文本长度失效，流式期间每 150ms 重排一次，不会定格在第一次的结果上。
- 复制标签是鼠标命中区域：渲染时记录 `codeCopy{line,col,width,text}`，`rebuildHistory` 记录每个块的起始行，点击时用 `cellAt` 换算内容行/列并命中；命中后 `tea.SetClipboard` 复制原文并提示 `copied code`。

