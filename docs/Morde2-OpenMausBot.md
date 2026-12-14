# Morde2：OpenMausBot 接入现状

> **2026-12-15 阅读入口**　以下是历史快照。查看[实施总结与当前范围](Morde2对接OpenMausBot后端实施任务todo清单文档.md#delivery-plan)、[目标架构](Morde2-全项目架构重设计.md)和[交付全景](Morde2-交付全景.html)。委派、计划运行和设置已有后续实现，旧记录中的未接入项以当前验收记录为准。

> **2026-12-14 更新：**本页保留较早的分阶段记录，最新风险、当前验证和未完成事项以[实施 TODO](Morde2对接OpenMausBot后端实施任务todo清单文档.md)及[全项目架构重设计](Morde2-全项目架构重设计.md)为准。PC 错误反馈已改为优先在对应表单、卡片和资源区域显示；未知错误会隐藏内部信息，结果不确定的写操作提供核对/安全重试提示。Portal 全量测试 1,560/1,560、typecheck、lint 和 PC production build 已通过；Vite 仍提示存在超过 500 KB 的 bundle。本地浏览器核对了服务连接错误页和登录表单的网络失败提示；真实 Electron 合成服务 smoke 验证了条件监控/任务侧栏错误位置、安全文案和恢复重试，窄窗布局及真实支撑服务下的错误恢复仍待 T16 验收。此前真实 PostgreSQL 曾复现 Bot 模型调用被拒，本轮已修复并通过真实 Bot + 隔离数据库 + 合成模型的基本链路；长任务、恢复与完整撤权仍未完成。受管实例当前仅开放 Morde 模型网关，其他 driver 暂时关闭。刘海待处理入口已通过重新构建原生辅助程序后的真实 Electron 合成数据 smoke：图标点击、两 Bot 计数、列表、断连/恢复和精确请求深链均通过；多显示器、辅助功能和真实服务场景仍待验收。

> 2026-12-13 用户明确只使用 OpenMausBot 后端、客户端基于 Morde2。目标设计见 [Morde2 客户端对接 OpenMausBot 后端设计](Morde2客户端对接OpenMausBot后端设计.md)。T08 委派、T11 计划和 T12 设置摘要均有只读接口及 PC/iOS 局部展示；T11 另有启用/暂停的版本校验写入切片，真实页面启停尚未验收；T12 PC 摘要动态字段已通过 Electron 合成 UI 核验。T09 个人 Bot 的 OpenAI-compatible 模型请求已接入 Morde 网关、逐次 capability 和用户级额度/用量账本；新增真实本地 OpenMausBot 子进程到 Morde 合成模型 API 的 E2E，并完成合成工具问答、重试与 Electron 模型选择验收。项目级预算、未知结果持久恢复、其他 driver/CLI 与真实模型联调仍未完成。T10 Morde 托管实例的本机文件和原生云电脑工具保持 fail-closed；资源策略 API 与 per-send 凭据持久签发、runtime turn 内存传递已本地实现和定向验证，只读快照 broker、资源操作生命周期审计及有效 per-send 授权拒绝审计已实现并定向验证；Host 副作用 admission、在途撤权控制与 OS 隔离仍缺。T13 Portal/iOS 项目 Bot 动作均 fail-closed；T14 transcript 消息字段现经 allowlist 投影以移除未知字段和附件本机路径，附件流程仍未接入；T15 新 Bot 旧入口审计与 Mac arm64 目录包/DMG 内容扫描已完成，DMG 未签名/公证；非 Bot Task/DSH 流程保留。

更新时间：2026-12-14。Morde2 是 Morde 的独立副本；Bot 使用随项目保存的 OpenMausBot 0.1.198。以下是目前实际实现的范围，不代表整套产品已完成验收。

## 架构与功能对应

```text
Morde PC / iOS 外壳
    └─ Morde 服务端登录与用户授权
         └─ Morde Bot/会话/消息业务 API 与 PostgreSQL 映射
              └─ 按 Morde 用户选择隔离运行时
                   └─ Morde 内部受限 Gateway 与逐实例 capability
                        └─ 每用户独立 OpenMausBot 进程、数据和 HOME
```

| 功能 | 当前状态 |
| --- | --- |
| PC 外壳与非 Bot 页面 | `/assistant` 使用 Morde 原生 `BotAssistant`，保留 Morde shell 和其他非 Bot 路由。`make pc` 启动的真实 Electron 窗口已用本机合成服务完成 Bot 创建、切换、多个会话及消息收发，并点击 Allow 审批、提交追问、请求停止后核对状态回显；本轮又打开定时计划页，观察到 OpenMausBot 只读区、Bot 分组和 Beta 空计划提示。fixture 的 Alpha 合成计划 API 返回有效数据，但无障碍树未读到条目正文，故没有将条目内容显示验收记为通过。断线恢复、错误呈现、完整无障碍和构建产物清理未验收。 |
| 多 Bot | PC 接入 Morde Bot/会话/消息业务 API；合成界面验收覆盖 Alpha、Beta 和新建 Bot、多个会话及各自消息回执。该验收未运行 OpenMausBot 模型或真实上游。 |
| iOS | 原生代码通过 Morde 业务 API 列出/创建 Bot 与会话、读写消息；Keychain outbox 按账号作用域隔离并沿用原请求 ID 重试。T07 普通审批、追问和停止代码已接入，特殊/未知请求只读；T08 委派任务只读；T11 计划摘要支持启用/暂停并在写入结果不确定时重读。T08 合同测试 8/8、T11 合同测试 14/14，iPhone 18 Pro Simulator 构建通过；设备 UI、真实账号和 PC/iOS 同请求结果尚未实测。 |
| 多 Bot 委派 | 新增 `GET /api/bots/{id}/conversations/{conversation_id}/delegated-tasks`，Portal 与 iOS 显示 owner-scoped 只读任务摘要和有限工具回执元数据。`result_verified`、`can_stop` 固定为 false，不把 Bot 报告当作验证。没有真实/合成双子 Bot 并行派活、失败恢复、断线重连或指定委派停止验收。 |
| OpenMausBot 计划 | 新增 `GET /api/bots/{id}/routines`；Portal 定时计划页和 iOS Bot 页显示计划状态/时间摘要，不返回提示词、附件、输出或错误正文。服务端/runtime/Portal/iOS 已接入启用/暂停写切片，带 Bot 归属校验、版本 CAS 和幂等重试。创建、手动触发、运行回执/通知对账、推送及断线重启仍未接入。定向 Go、runtime 与 Portal 检查通过；iOS 合同测试 14/14 与 iPhone 18 Pro Simulator build 通过；真实页面启停未验收。 |
| Bot 设置摘要 | 新增 owner-scoped `GET /api/bots/{id}/settings-summary`，只返回显示名、安全模型 ID、Bot 自有 Skills 摘要、Memory 索引字节数及工具权限依赖。Memory 正文、密钥和连接器命令不返回；完整技能/记忆管理、工具授权与写接口未接入。后端 race/build、OpenAPI 检查、Portal 24/24 + typecheck/lint 通过。真实 Electron 合成 UI 已读到 `synthetic-model`、`synthetic-summary-skill · 已启用`、`2,048 B` 和工具未接入说明。
| 旧会话与数据 | 不导入、不读取旧 Bot 数据；客户端使用新的应用标识与本地存储。服务端必须配置新的数据库和密钥，不能指向旧 Morde 的数据库。旧数据没有被删除。 |
| 原 Morde 模型网关、额度和计费 | OpenMausBot managed `openai-compat` provider 已强制走 Morde loopback Chat Completions 网关；Morde 仅接受绑定个人 Bot/会话/发送消息的逐轮 capability，模型 ID 来自 owner-scoped 且文本能力已验证的目录。每次上游模型调用有独立 `Idempotency-Key`，同一请求重试复用；沿用 Morde 用户级额度、用量账本和模型授权。项目 Bot 仍关闭，尚无项目预算或 Bot 级账单；其他 OpenMausBot provider/CLI 不受该适配约束。已 dispatch 后结果可能未知，没有跨 Portal 重启的持久响应回放；真实模型和 Portal 账号链路未验收。 |
| 原 Bot 对话与其他任务工作流 | Morde 个人/项目旧对话的发送、重试和变体 POST 被拒绝；新 Bot 页面与 PC/iOS 只调用 `/api/bots/*`。Morde 通用 `/api/tasks` 和项目 work-item Task 提交仍保留为非 Bot Task/Build 工作流，不声称已改由 OpenMausBot 执行。项目 Bot 操作只有服务端明确声明 `openmausbot_project_conversation_v1` 后才会开放；当前未声明，Portal 项目页的 Bot 对话能力保持只读。OpenMausBot 计划摘要已显示，但项目级执行和目标/监控/定时触发仍未接入。 |
| 云电脑、工作区及 MCP | Morde 原有非 Bot 代码保留。Morde 托管的 OpenMausBot 实例不再挂载本机绝对路径文件工具，也不会列出或执行 OpenMausBot 自带的云电脑/VPS 工具；未授权的 Morde MCP file.*、shell.exec 保持拒绝。Morde 只读快照 broker、grant service、撤权租约 fencing、生命周期与有效凭据拒绝审计已接入；Host 副作用 admission、在途操作控制和 OS 隔离仍缺；用户已确认 Bot 默认无权限、只访问选定 Host/Workspace，权限分为读取、写入、终端、界面操作四类。自定义 MCP/CLI 仍受该运行时 OS 账号边界影响，不能称为项目隔离。 |
| 附件、产物与语音 | 新 Bot PC/iOS 消息和 outbox 目前只有文本。服务端 transcript 投影只保留允许字段并剔除附件路径/未知元数据；上传仍需上游附件合同与消息幂等绑定，生成产物需要受限元数据和授权下载 API，Bot 工作区文件操作依赖 T10。语音转文本的本机处理边界也尚未核实，因此 Bot composer 暂不暴露这些能力。 |
| 通知与决策 | PC/iOS 对普通 permission/question 请求使用 Morde 卡片与本地业务 API；未知/特殊卡片只读。真实上游处理、PC/iOS 同一请求结果、Morde 通知中心与移动推送仍未贯通验收。 |
| 账号隔离 | Portal 按登录用户启动/复用独立 OpenMausBot 实例；每个实例有独立进程、数据、HOME、回环端口和 capability。两个合成用户的本地运行时验收已通过。缺少 capability 的进程和拿到另一实例 capability 的请求会被拒绝。文件权限和进程隔离仍受同一 OS 账号边界限制；同一 OS 用户下的恶意进程不属于本机权限隔离范围，Portal/真实数据库联调也待验收。 |

## 本地运行前提

1. 为 Morde2 准备**全新的 PostgreSQL 数据库、配置和密钥**，不要复制旧的数据库地址或凭据。现有部署配置中的 `database.dsn`（单机模板为 `CH_DATABASE_DSN`）必须指向新库。原部署说明含旧 DSH 的设置，不应视为本接入已完成部署验收。
2. Portal 在 Bot 业务 API 首次需要该用户运行时时，按已认证的 Morde 用户 ID 启动或复用对应运行时。默认从 Portal 配置目录、工作目录或可执行文件目录向上查找项目根目录。部署目录不包含源码时，在**启动 Portal 服务的进程**设置：

   ```sh
   export MORDE_OPENMAUSBOT_PROJECT_ROOT="/绝对路径/morde2"
   export MORDE_OPENMAUSBOT_INSTANCE_ROOT="/绝对路径/新运行时根目录"
   # 可选：指定 Node.js 24+ 可执行文件
   export MORDE_OPENMAUSBOT_NODE="/绝对路径/node"
   ```

   默认运行时数据根为项目下 `.local/morde2/openmausbot-instances/`；每个 Morde 用户使用不可逆散列目录，实例数据与 HOME 权限为 `0700`，实例状态文件为 `0600`。运行时端口、webhook 端口和 bridge capability 由 Portal 管理，不再配置共享的 `MORDE_OPENMAUSBOT_URL` 或固定 owner。
3. 首次访问时，Portal 使用受限环境启动 `scripts/start-openmausbot.mjs`；用户关闭客户端或 Portal 重启后，已启动实例仍可继续运行，并能在 Portal 重启后复用状态。若没有 Node.js 24+、运行文件或隔离配置不可用，请求失败关闭，不回退到旧单实例目录。
4. PC 客户端可从项目根目录运行 `make pc`；它会先构建 PC 页面。iOS 使用 `clients/mobile/android/src/ios/Morde.xcodeproj` 的 `Morde` scheme，新包标识需要自行配置签名。

OpenMausBot 要求 Node.js 24 或更高。此本机副本已有依赖，`node_modules` 通常不会进入版本管理；换机器需要按 `runtime/openmausbot/package.json` 和锁文件重新安装依赖，本次未验证跨机器安装或安装包分发。Portal 启动时只向 Bot 子进程传递受限环境变量，不继承数据库、模型或客户端凭据。

**联网边界：**本次测试使用本机模型替身并限制网络为回环。正常启动脚本中的离线配置并非操作系统网络隔离；模型、工具或上游组件可能联网。配置任何真实模型或连接器前，应自行确认其数据去向与授权。

## 本次验证与缺口

- `make pc` 构建并启动真实 Electron `morde-pc`，使用隔离 `MORDE_TEST_USER_DATA` 和 loopback 合成登录/API fixture；在 Morde 页面创建 Bot、切换 Alpha/Beta、创建额外会话，并观察每个 Bot/会话独立的合成消息回执；又点击 Allow 审批、提交追问、请求停止活动消息并观察本机合成状态回显。定时计划页可见 OpenMausBot 只读分区及 Alpha/Beta 分组、Beta 空状态；Alpha 合成计划 API 有有效响应，但实际条目正文未由窗口无障碍树核验。没有使用真实账号、上游 OpenMausBot 服务、模型或业务数据；fixture 不验证 Portal 到上游的运行时链路。
- `go test -race ./internal/app ./internal/api ./internal/gateway -run '^TestOpenMausBot' -count=1`、Go API/Gateway/Portal build、PC `BotAssistant` 定向测试 10/10、Portal typecheck 通过；本地对话组件 smoke 10/10，但报告明确“真实对话尚未验收”。T07 options 投影与请求服务测试包含白名单泄漏、过期/变更及 unknown 结果检查；iOS 定向 Swift 测试 5/5、iPhone Simulator 构建通过。iOS 设备 UI、真实上游处理结果和 PC/iOS 跨端一致结果尚未验收。
- T08 委派与 T11 计划服务端定向 race/build 通过；T08 Portal/UI 测试和 T13 fail-closed 页面测试合计的专项集成验证 4 个测试文件、116 项通过，Portal typecheck 通过；T11 独立计划组件/路由测试 39/39、定向 lint 通过，iOS 合同测试 11/11、iPhone 18 Pro Simulator build 退出码 0。`make pc` 的实际 Electron 登录与 T11 只读区检查使用合成 fixture。T08 双子 Bot 完整流程和 T11 计划条目视觉呈现/写操作仍未完整验收；T13 capability 当前缺失，项目对话保持关闭。
- 本轮 T12：服务端 `go test -race ./internal/app ./internal/gateway ./internal/api -run 'OpenMausBot(Settings|Business|Routine)'`、`go build ./...`、OpenAPI/YAML、`gofmt` 与 whitespace 检查通过；Portal 三个定向测试文件 24/24、typecheck、ESLint 通过。真实 Electron `make pc` 登录 loopback 合成 fixture 后，Bot 设置弹窗显示并可读 `synthetic-model`、`synthetic-summary-skill · 已启用`、`2,048 B` 和工具依赖说明。未使用真实模型/API key、账号或文件；设置写入、工具/连接器授权等仍未接入，T12 不勾选。
- 本轮 T13：Portal 项目 Bot 操作继续按 `openmausbot_project_conversation_v1` 双重校验，定向 Projects 测试 60/60、typecheck 通过；iOS 对话、审批/追问/停止、分支、附件读取与项目 Task 执行路径加入同 capability fail-closed 门控，Swift 测试 119/119、iPhone 18 Pro Simulator build 退出码 0。当前服务端未声明 capability，也没有项目级实例/会话/成员审计合同，项目 Bot 操作保持关闭。
- 本轮 T15：公开 `/api/bot-engine/*` 通配访问、客户端凭据通配授权和 Portal WebSocket 代理已删除；保留内部 business API/SSE capability 撤权校验及旧 Bot 对话写入拒绝保护。Electron builder 排除上游 UI 资源，删除 Morde iframe bootstrap/worker 与未使用的 embed 配置。定向 Go API 测试、Desktop Portal 4/4、OpenAPI/schema 生成、`make pc` 和差异检查通过；后续目录包与 DMG 内容扫描已补齐。
- 本轮 T15 打包核验：electron-builder 生成 Mac arm64 解包目录包和 158 MB DMG；`hdiutil verify` checksum VALID。只读挂载 DMG 后扫描实际 app：Resources 没有 OpenMausBot 页面目录，app.asar/Portal bundle 未命中上游 Bot 页面、旧 bot-engine、Service Worker 或 iframe 入口，法律目录保留 OpenMausBot LICENSE/NOTICE。当前 DMG 未签名/公证。
- 本轮 T15 路由审计：PC/iOS 新 Bot 页面走 Morde `/api/bots/*`，Morde 的个人/项目旧 Bot 消息、重试、变体 POST 受 `OpenMausBotMode` 下的 410 保护；公开通配代理不存在。Morde 通用 `/api/tasks` 与项目 work-item Task 路径保留给非 Bot Task/Build；没有把它们描述为 OpenMausBot 对话。T15 完成其范围；其他旧对话读取/取消 API 及非 Bot DSH Task 流程未被批量删除。
- 本轮 T10 安全增量：Morde 启动脚本只为每用户托管实例设置 OMB_MORDE_MANAGED=1；该标记令本机 CUA adapter 移除 OMB_HOST_FILES，并让内部 computer MCP 的目录与调用路由 fail-closed（覆盖 cloud computer 和 VPS computer）。定向 OpenMausBot 测试 85 项通过、1 项平台测试跳过，server TypeScript 检查与差异检查通过。未授权的 Morde file.* / shell.exec 保护继续通过既有测试；授权 broker、custom MCP/CLI 限制和实际 Workspace 操作仍未实现，T10 不勾选。
- 本轮 T10 凭据增量（2026-12-13）：Go direct/queue dispatch 为每个 send 签发独立 opaque resource capability，摘要与 model turn、delivery、runtime Bot/thread 映射、有效队列 lease 原子绑定；读取时复验发送/停止/映射状态。忙碌重排和停止撤销旧凭据；runtime 仅在对应 turn 内存持有，不进 transcript/prompt/session bearer/子进程。Go 定向 race、PostgreSQL 16 全迁移 race 集成、runtime 70/70 Vitest、typecheck 和 lint 通过。没有操作 broker 或真实 Host 副作用链，托管资源工具仍 fail-closed；逐操作审计、撤权在途控制和 OS 隔离未完成，T10 不勾选。
- 本轮 T10 审计增量（2026-12-14）：资源操作准入、派发、成功/失败/取消/未知终态及 checkpoint 使用同事务 `audit_logs` 记录最小元数据；幂等重放不重复记账，详情不含工具参数、路径、内容或结果摘要。有效 per-send capability 下发现 Bot/会话目标失效、grant 缺失/撤销/权限不足或当前用户无权委托时另记拒绝事件；无效凭据不归因，审计故障时请求保持拒绝。`go test -race ./internal/app -run '^TestOpenMausBotResource' -count=1`、Postgres resource 相关测试通过。真实 Host admission、在途撤权取消/排空及 OS 隔离仍未实现，副作用工具保持关闭，T10 不勾选。
- 本轮撤权竞态复验（2026-12-14）：真实合成 Workspace 读取期间撤销 grant 后，最终授权复核阻止已读内容返回给模型，操作账本记为失败；`go test -race ./internal/app -run '^TestOpenMausBotResourceToolExecutionWithholdsReadWhenGrantIsRevokedMidOperation$' -count=1` 通过。该验证只覆盖只读快照，不能代表已派发的 Host 副作用可取消或排空。
- 本轮 T09：OpenMausBot managed `openai-compat` 的 Morde provider 只连 Portal 注入的 loopback 网关，不继承保存的 provider URL/key；Portal 将用户可用且文本能力已验证的模型连接 ID 同步到该用户运行时。Go 对 capability、owner-scoped 模型目录和现有用户额度/用量路径的定向 race 测试通过，`go build ./...` 通过；runtime 4 个定向 Vitest 文件 140/140、server typecheck/oxlint 通过；Portal 3 个定向测试文件 27/27、typecheck/ESLint 通过。新增 synthetic runtime 闭环验证了 ask_user 工具问题的流式调用、用户答复进入下一次请求、两次调用使用不同 key 且共享该发送 capability；重试测试确认相同请求复用 key。实际 `morde-pc` 连接 loopback fixture 后只列出已验证模型，选择 Qwen 并保存，fixture 收到 `instanceId=morde` 和对应连接 ID。未使用真实模型、用户密钥、账号或业务文件。用户级额度已接入；项目额度、Bot 级账单、其他 driver/CLI、dispatch 后未知结果持久恢复和真实 Portal/模型端到端尚未验证，T09 仍不勾选。
- T09 本轮新增跨进程合成验证：在 `MORDE_OPENMAUSBOT_MODEL_GATEWAY_E2E=1` 下启动实际本地 OpenMausBot 子进程，由其 managed `openai-compat` driver 访问 Go 本地模型 API；合成模型 stub 收到一条 owner/Bot/会话/send capability 绑定请求，回复出现在 OpenMausBot transcript。命令 `go test ./internal/gateway -run '^TestManagedOpenMausBotModelGatewayEndToEnd$' -count=1 -v` 通过。没有调用外部模型、API key 或真实文件。
- T14 本轮安全切片：transcript 消息由 allowlist 投影；未知字段、附件路径、`file://` 和网络 URL canary 不透传；`go test ./internal/app -run 'OpenMausBot.*Message|OpenMausBot.*Delivery' -count=1` 通过。附件上传/展示/下载仍未接通，T14 继续未完成。
- T11 本轮启停切片：`PATCH /api/bots/{botId}/routines/{routineId}/enabled` 只接收期望启用状态和 `updated_at` 版本；服务端映射 Bot 与 runtime 计划归属校验，runtime bridge capability、Bot/target 和严格字段校验，版本冲突返回拒绝，同状态重试幂等。Go 定向 race、runtime 本地子进程 E2E/typecheck、Portal 9/9/typecheck/lint、iOS 合同测试 14/14 与 iPhone 18 Pro Simulator build 通过。`make generate` 通过；当前分支 `make test race cover` 在 conversation turn gate 与 summary restore/coverage 用例失败，`make lint` 另有 12 项其他文件告警。隔离 Electron 已打开本地登录页；因无合成 Portal 会话/服务无法进入计划页，未做真实 UI 操作。创建、触发、通知及断线恢复仍未实现，T11 不勾选。
- Go 运行时隔离定向验收仍有效：两个合成用户获得不同端口与 capability；无 capability 及跨实例 capability 请求被拒绝，自有 capability 可用；撤权关闭既有事件流。隔离 PostgreSQL 16.15 上 Goose 全量迁移及 T03/T04 存储集成/race 测试通过。真实 Portal 登录、真实上游消息/审批和经 Morde API 的分阶段断线/重启仍待验收。
- 服务端 T03/T04 映射和消息存储已在隔离 PostgreSQL 16.15 上跑过 Goose 全量迁移、定向集成测试及 race 测试；API/app/gateway 定向 race 测试也通过。此前记录的 PostgreSQL 编译错误已修复，当前代码不再受该问题阻断。真实 Portal 登录、两个账号下创建 Bot/会话，以及真实 OpenMausBot 通过 Morde 业务 API 的分阶段断线/重启尚未验收；双实例 E2E 仅证明运行时和 capability 边界。
- 当前消息恢复只承诺复用稳定的客户端消息 ID 与上游 `sendId`，并对账；若上游在接受后、持久化 transcript/队列前进程崩溃，其去重无法证明。SSE 只是变化提示，重连或游标缺口时必须重新读取消息和状态；不能据此宣称端到端 exactly-once。
- iOS Simulator 编译及本地 T07 合同测试通过；未在手机上完成登录、发送、审批或推送验收，也未配置签名。
- 尚未以新 PostgreSQL、真实 Portal 配置及真实模型完成端到端联调，未构建或验收安装包。开发目录中的测试日志和数据仅供本机调试。
