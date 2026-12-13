# cappi 功能补齐计划

> 对照基线：pi 1.10.0、pi-open-tui 0.4.10（2026-12-13 核对）。
> 本文是可修改的工作稿：勾选框表示待办，`D*` 是需要拍板的决策点。
> 目标不是复刻 pi 的生态，而是把"日常手感"和"TUI 信息密度"补到同一水平，同时保持 cappi 的极简内核。

## 0. 原则与约束

- 每项功能必须能回答："用户每天会感知到它吗？" 感知不到的不做。
- 依赖选型顺序：官方组件/框架能力 → 活跃开源库（Apache-2.0/MIT）→ 自研（注释说明原因）。
- 不修改第三方库源码；新依赖优先选择已在依赖树里的（如 chroma、goldmark）。
- 会话格式、`config.json` 保持向后兼容；新字段一律有默认值。
- 每个阶段完成后跑：`gofmt -l .`、`go vet ./...`、`go test ./...`，并同步 README / DESIGN / 本文件进度。
- DESIGN.md 第 18 节的"不进 v1"清单不自动推翻，涉及项集中在第 6 节等待决策。

## 1. 阶段总览

| 阶段 | 主题 | 优先级 | 规模 | 依赖 |
|---|---|---|---|---|
| P1 | 输入与运行中交互 | 最高 | M | 无 |
| P2 | TUI 信息密度（对齐 pi-open-tui） | 高 | L | P1.2 的配置基建可复用 |
| P3 | 设置与可配置 | 高 | L | P2 的字段先存在 |
| P4 | 会话能力 | 中 | L | 无 |
| P5 | 工具与上下文 | 中 | M-L | 无 |
| P6 | 机器接口与生态 | 待决策 | XL | — |

排序理由：P1 是"用起来像不像 pi"的最大差距；P2/P3 是"看起来像不像 pi-open-tui"；P4/P5 是能力补全；P6 大多是 DESIGN.md 明确不做的项。

---

## 2. P1 输入与运行中交互

### 2.1 steering / follow-up 队列（规模 M）

运行中不再拒绝输入：`Enter` 把内容排进 steering，`Alt+Enter` 排进 follow-up。

- [x] Agent 增加队列：steering（在下一轮模型调用前、工具结果之后注入）与 follow-up（本轮结束时作为新 prompt 继续）。
- [x] `steeringMode` / `followUpMode` 配置：`all`（默认）/ `one-at-a-time`。
- [x] 队列消费时写入会话 JSONL（与普通 user 消息一致），恢复会话可回放。
- [x] TUI：运行中允许编辑与提交；状态行显示队列计数（如 `steer 2 · follow-up 1`）。
- [x] `Alt+Up` 把最后一条排队内容取回输入框（dequeue）。
- [x] 事件：新增队列变化事件；JSON 模式输出 `queue_update`（字段与 pi 对齐可后置）。
- [x] 测试：假 provider 下验证注入时机、顺序、one-at-a-time 模式、中断后队列行为。

涉及：`internal/agent/agent.go`、`internal/agent/event.go`、新增 `internal/agent/queue.go`、`internal/ui/tui/tui.go`、`internal/ui/json.go`。

验收：长任务运行中追加"改一下刚才的判断"，模型在下一轮看到它；回合结束后 follow-up 自动开跑；Esc 中断行为符合 D1。

### 2.2 键位系统与默认键位（规模 M）

- [x] 新增 `~/.cappi/keybindings.json`，action → 键或键数组，空数组表示禁用，缺省用内置表。
- [x] `keymap.go` 统一在 textarea 之前拦截按键，解决当前"哪些键被 TUI 截走"散落在 `handleKey` 的问题。
- [x] `/hotkeys` 改为从当前键位表生成。
- [x] 默认键位补齐：
  - `shift+tab` 循环思考等级（对齐 pi）
  - `ctrl+t` 显示/隐藏思考块
  - `ctrl+l` 打开模型选择器
  - `ctrl+shift+p` / `ctrl+p` 模型循环（见 D2）
  - `ctrl+g` 外部编辑器（`$VISUAL` / `$EDITOR` / nano）
  - `ctrl+x` 复制最后一条助手消息
  - `alt+enter` follow-up、`alt+up` dequeue（来自 P1.1）
  - `ctrl+d` 空输入时退出（非空时保留 textarea 的删除后字符）
  - `ctrl+z` 挂起进程（Unix）
- [ ] 撤销 / kill-ring（`ctrl+-`、`ctrl+y`）：textarea 不自带，见 D3。
- [x] 冲突处理：`ctrl+p/n` 目前是历史输入，与 pi 的模型循环冲突，见 D2。
- [x] 测试：键位解析、覆盖、禁用、与 textarea 的优先级。

涉及：新增 `internal/ui/tui/keymap.go`、`internal/ui/tui/tui.go`、`internal/config/config.go`（或独立键位文件）、`commands.go`。

### 2.3 鼠标、转录搜索与消息跳转（规模 M-L）

- [x] 打开鼠标滚轮：`viewport.MouseWheelEnabled = true`，滚轮翻转录区。
- [x] 点击工具行展开/收起：为每个 block 记录渲染行区间，做命中测试。
- [x] 搜索：`ctrl+shift+f` 打开增量搜索条，`Enter`/`Shift+Enter` 上/下一个匹配，`Esc` 关闭，命中行高亮并滚动到位。搜索对象是块渲染后的纯文本。
- [x] 上/下一条用户消息跳转：`ctrl+shift+up/down`（与 pi 一致）。
- [x] 选区复制：鼠标拖选，松开即复制；反显高亮保留语法色。

涉及：`internal/ui/tui/tui.go`、`internal/ui/tui/blocks.go`、新增 `internal/ui/tui/search.go`。

验收：50 轮的会话里能靠鼠标和搜索快速定位；点击工具行能展开；`go test` 覆盖搜索匹配与跳转。

---

## 3. P2 TUI 信息密度

### 3.1 思考折叠与 peek（规模 S-M）

- [x] 配置：`hideThinking`（默认 false）；隐藏时显示 peek。
- [x] peek 形态：`💡 think ⠋ 最后一行`（1 行，默认）/ 2 行模式；回答开始或消息结束时冻结为 `✓`。
- [x] `ctrl+t` 临时切换全量/隐藏；`shift+tab` 循环等级（P1.2）。
- [x] 渲染沿用现有 thinking 块，增加折叠态。

涉及：`internal/ui/tui/blocks.go`、`tui.go`、`config`。

### 3.2 工具视图增强（规模 L）

- [x] 运行中输出：bash 工具边执行边上报最后 3 行非空输出 + 已运行时长；事件经 `ToolProgress` 传给 TUI，节流重绘（约 100ms）。
- [x] 状态点脉动：运行中每 1s 在 accent/dim 间切换。
- [x] 结果摘要细化：read（行数/图片/truncated）、bash（行数/no output/耗时）、edit（`+a -r`）、write（行数）。
- [x] edit/write diff 预览：语法高亮 + 16 行上限 + `ctrl+o` 展开。词级 diff 库选型见 D5。
- [x] 截断提示：read/bash 的截断原因（行数、字节、limit）从工具 Details 透出到摘要。
- [x] `toolView.mode`：`native`（展开卡片风格，近似 pi）/ `compact`（当前两行风格），默认 compact 还是 native 见 D6。

涉及：`internal/tools/bash.go`、`internal/agent/event.go`、`internal/ui/tui/blocks.go`、新增 `internal/ui/tui/diff.go`、`go.mod`（chroma 已是间接依赖，可转直接依赖）。

### 3.3 头部与底栏打磨（规模 M）

- [ ] 头部：保留 cappi 欢迎面板；可选加方块 logo 与随机命令提示（纯装饰，见 D7）。
- [x] 底栏新增字段：hostname（默认关）、缓存命中率（`CacheRead/Input`）、成本（需要模型价格配置，见 D8）、git stash 数、detached HEAD 短哈希 + exact tag。
- [x] git 统计细化：删除/重命名/冲突分类（porcelain v2 已有 XY，可扩展）。
- [x] `footerCwdFormat`：`auto` / `basename` / `full`。
- [x] inline footer：把两行底栏嵌进输入框上下边框（pi-open-tui 的 `inlineFooter`），见 D7。
- [x] working → done 计时：回合结束冻结 `✓ done 1m23s`，下次输入时清除。
- [x] 语义配色：上下文 ≥70% warning、≥90% error；缓存命中率 <30% error、<70% warning；provider / effort 配色。
- [x] 宽度收缩测试补充新字段。

涉及：`internal/ui/tui/tui.go`、`project.go`、`blocks.go`、`go.mod`（无新依赖）。

### 3.4 图标模式（规模 S）

- [x] 图标抽象 `icons.mode`：`auto` / `nerd` / `unicode` / `ascii`。
- [x] auto 判定：stdout 非 TTY / `TERM=dumb` / locale 非 UTF-8 → ascii；SSH → unicode；本地 → nerd。只探测环境，不探测字体。
- [x] 图标槽位与 pi-open-tui 对齐：cwd/host/session/git/working/done/context/model/input/output/cache/cost/speed/latency/stall/tool 等。
- [x] 全部硬编码符号改为走 icons 表。

涉及：新增 `internal/ui/tui/icons.go`，替换 `blocks.go` / `tui.go` / `project.go` 中的符号。

### 3.5 运行时探测扩展（规模 M）

- [x] 从 pi-open-tui `runtime.ts` 移植 53 种定义（文件/目录/扩展名/env + 版本命令，2.5s 超时）。
- [x] 结果缓存：cwd + 指纹（版本文件 mtime、目录项、相关 env），上限 32 条。
- [x] Python 特例：项目 `.venv` 优先，读 `pyvenv.cfg` 的 version，不执行 venv 解释器。
- [x] 失败仍显示运行时图标（不带版本）。

涉及：`internal/ui/tui/project.go`。

---

## 4. P3 设置与配置

### 4.1 TUI 配置文件（规模 M）

- [x] 新增 `~/.cappi/tui.json`（与 `config.json` 分文件，见 D9），deep-merge 默认值。
- [x] 字段：底栏 16 个开关、遥测 7 个开关、`thinkingPeek.lines`、`toolView.mode`、`icons.mode`、`cursorStyle`、`inlineFooter`、`footerCwdFormat`。
- [x] 类型错误回退默认并给出提示；JSON 解析失败整体回退 + warning。
- [x] `CAPPI_HOME` 生效时读写同目录。

涉及：`internal/config/tui.go`、`internal/ui/tui/*`。

### 4.2 `/settings` 面板（规模 L）

- [x] overlay 面板，4 页：常规（启用项）/ 外观（图标、光标）/ 底栏（各段开关）/ 遥测（指标开关）。
- [x] 操作：`Tab`/`←→` 翻页，`↑↓` 选择，`Enter`/`Space` 切换，`Esc` 关闭；改动立即保存并生效（少数项注明"下次会话生效"）。
- [x] 打开命令：`/settings`（可选别名 `/open-tui`，见 D10）。
- [x] 底栏/遥测字段由配置驱动，不再硬编码。

涉及：新增 `internal/ui/tui/settings.go`、`commands.go`、`tui.go`。

验收：`tui.json` 里每个键都能在面板里切换；改完马上看到底栏变化；改坏文件能回退。

---

## 5. P4 会话能力

### 5.1 导出 / 导入 / 复制（规模 M）

- [x] `/export [path]`：默认 HTML（用已有的 goldmark），`--jsonl` 或按扩展名导出 JSONL。
- [x] `/import <path>`：校验 session header，保留原 ID 与工作目录提示；缺失目录时让用户选择 Continue / Fork / Cancel。
- [x] `/clone`：在当前叶子复制为新会话（同目录、新 ID）。
- [x] CLI `--fork`：把当前会话分叉到当前目录的新会话。
- [x] CLI `--session-id <id>`：指定 ID 继续/创建。
- [ ] `/share`、`/bug` 见 D11。

涉及：`internal/session/*`、`internal/ui/tui/commands.go`、`cmd/cappi/main.go`。

### 5.2 会话选择器增强（规模 M）

- [x] 搜索（按名称/ID/路径）、只显示已命名、排序切换。
- [x] 重命名（写 `session_info`）、删除（优先 `trash`，否则确认后删除）。
- [x] 展示消息数、修改时间、名称、路径。

涉及：`internal/session/list.go`、`internal/ui/tui/commands.go`、`picker.go`。

### 5.3 树分支摘要（规模 M）

- [x] `/tree` 切换分支时可选把离开的分支压缩成 branch summary 条目（复用压缩的摘要请求）。
- [x] 配置 `branchSummary.enabled`（默认 true）/ `skipPrompt`。
- [x] 会话条目新增 `branch_summary` 类型（含迁移兼容，见 D12）。

涉及：`internal/session/session.go`、`internal/compact/compact.go`、`internal/agent/agent.go`。

---

## 6. P5 工具与上下文

### 6.4 图片输入与渲染（规模 L，见 D15）

- [x] 粘贴图片（`ctrl+v`）：Linux（wl-paste/xclip）、macOS（osascript）分支。
- [x] `@图片路径`（`@file` 语法本身也可顺带支持）。
- [ ] 拖拽图片 / `@file` 内容展开。
- [x] 发送前 resize/限制（模型级 `inputLimits`）。
- [ ] 终端内联图片渲染（kitty/iterm2 协议）；当前降级为图片块。

---

## 7. P6 机器接口与生态（待决策，默认不做）

| 项 | 价值 | 成本 | 建议 |
|---|---|---|---|
| RPC 模式（双向 JSONL） | 可被编辑器/脚本驱动 | L | 暂缓，等有明确外部消费者 |
| TS SDK | 进程内嵌入 | XL | 不做（Go 可用二进制 + JSON） |
| 扩展体系（TS/JS 进程内） | 生态入口 | XL | 不做；若做，需先设计 Go 侧插件协议 |
| MCP | 接外部工具 | L | 暂缓 |
| codemode / tool_search | 省 token、批量调用 | L | 不做 |
| 多 provider + OAuth/订阅 | 覆盖面 | XL | 不做；保留 OpenAI 兼容入口 |
| 虚拟模型 / 非聊天模型 | 高级路由 | L | 不做 |
| 成本配置（每模型单价） | 底栏 `$`、遥测 `$/M` | S-M | 可随 P2.3 做（只做手动单价） |
| 主题（JSON 热重载） | 外观定制 | M | 暂缓；先做 P3 的深/浅色自动 |
| 项目信任 / `/trust` | 加载项目扩展前把关 | M | 不做（无扩展可加载） |
| `/share`、`/bug` | 分享与反馈 | M | 不做（涉及网络与凭据） |
| 图片粘贴/内联渲染 | 多模态 | L | 见 D15 |

---

## 8. 待决策清单

- **D1 Esc 语义**：运行中 Esc 中断后，已排队的 steering/follow-up 保留还是清空？建议：保留 steering，清空 follow-up。
- **D2 ctrl+p 冲突**：pi 用 `ctrl+p/shift+ctrl+p` 循环模型；cappi 现在用 `ctrl+p/n` 翻历史。建议：历史改为 `ctrl+up/down`，`ctrl+p` 让给模型循环（更贴近 pi）；也可反过来，保持现状。
- **D3 撤销/kill-ring**：textarea 不自带 undo。建议：第一版不做，记录在 P2 之后；若要做，用包裹层实现最少 undo + `ctrl+y`。
- **D4 选区复制**：pi 有 copy-on-select。建议：第一版只做滚轮 + 点击 + 搜索，选区复制后置。
- **D5 diff 词级库**：`sergi/go-diff`（diff-match-patch 移植）vs `aymanbagabas/go-udiff` vs 自己写 Myers。建议 `go-udiff`（轻、活跃）或先用 chroma 语法高亮 + 行级 diff，词级后置。
- **D6 toolView 默认模式**：`compact`（cappi 现状）还是 `native`（pi 默认卡片）。建议默认 `compact`，保留切换。
- **D7 装饰项**：logo、随机命令提示、inline footer 是否要。建议：logo/随机提示不做；inline footer 做（信息密度更高）。
- **D8 成本统计**：是否在 `models.json` 增加 `cost.input/output/cacheRead`（每百万 token）。建议：加，纯本地计算。
- **D9 配置位置**：TUI 配置独立 `tui.json` 还是并入 `config.json`。建议：独立，避免运行配置膨胀。
- **D10 命令名**：`/settings` 还是 `/open-tui` 还是两者都留。建议：`/settings`（cappi 自己的命名），不兼容 pi-open-tui 的命令名。
- **D11 `/share`、`/bug`**：建议不做。
- **D12 会话新条目**：`branch_summary` 是否需要迁移旧版本；建议新条目可选读取，旧工具读到未知类型时跳过（已经是这样）。
- **D13 grep/find 实现**：纯 Go（新依赖 `doublestar`）vs 调 `rg`/`fd`（速度快但依赖环境）。建议纯 Go + `doublestar/v4`，保底可跑。
- **D14 模板目录**：`~/.cappi/prompts` + `.cappi/prompts`（cappi 命名，推荐）还是 `.agents/prompts`（跨工具可移植，和技能目录一致）还是复用 `.pi/prompts`（兼容现有 pi 项目）。建议：采用 `.agents/prompts` + `~/.agents/prompts`，与技能的发现逻辑统一。
- **D15 图片**：粘贴/拖拽/内联渲染是否值得做。建议：先支持 `@图片路径` 与 read 图片（已有），粘贴后置。

第一轮实现采用的决策：

- D1：中断保留 steering、清空 follow-up。
- D2：历史输入改为 `ctrl+up/down`；`ctrl+p` / `ctrl+shift+p` 循环模型。
- D3：暂不做 undo/kill-ring。
- D4：已做鼠标拖选复制（copy-on-select）。
- D5：行级 diff + chroma 语法高亮，词级 diff 后置。
- D6：`toolView.mode` 默认 `compact`。
- D7：不做 logo/随机提示；inline footer 已实现，默认关闭。
- D8：`models.json` 增加 `cost.input/output/cacheRead`。
- D9：TUI 配置独立为 `tui.json`。
- D10：命令名为 `/settings`。
- D11：`/share`、`/bug` 不做。
- D12：`branch_summary` 为可选新条目，旧文件可安全读取。
- D13：本轮无 grep/find 工具，沿用 read/bash。
- D14：暂未引入模板目录。
- D15：`@图片路径` 与 `ctrl+v` 粘贴都已做，终端内联渲染后置。

---

## 9. 参考实现索引

- pi 1.10.0：`pnpm root -g` 下的 `@earendil-works/pi-coding-agent`（符号链接进 pnpm store，升级后路径变化）。
  - 关键文档：`docs/keybindings.md`、`docs/slash-commands.md`、`docs/sessions.md`、`docs/compaction.md`、`docs/settings.md`、`docs/rpc.md`、`docs/cli.md`。
- pi-open-tui 0.4.10：`~/.pi/agent/npm/node_modules/pi-open-tui`。
  - 关键实现：`extensions/open-tui/{footer,footer-segments,editor,peek,tool-view,tool-preview,telemetry,settings-command,git,runtime,icons}.ts`。
  - 配置与文档：`README.md`、`docs/configuration.md`、`docs/footer-segments.md`。
- cappi 现状：`internal/ui/tui/*`、`internal/agent/*`、`internal/session/*`、`internal/tools/*`、`internal/prompt/*`。

## 10. 质量门与文档同步

- 每个阶段结束：`gofmt -l .`、`go vet ./...`、`go test ./...` 全绿；TUI 行为变更补对应的 frame/footer/blocks 测试。
- 同步更新：`README.md`（用户可见行为）、`DESIGN.md`（架构性变更）、本文件勾选进度。
- 会话格式若变：写入 `session-format` 说明，并保证旧文件可读、新文件被旧版本读取时不崩溃。

---

## 备注（留给修改者）

- P1 和 P2 有交叉：键位表（P1.2）会先落地，P2 的设置面板（P3.2）再把它暴露到 UI；如果希望少改两轮，可把 P3.1 的配置文件提前到 P1.2。
- 每个 P 阶段都可以独立发布一个小版本，不必一次做完。