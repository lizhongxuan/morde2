# Morde2 对接 OpenMausBot 后端实施任务 TODO

**2026-12-15 · PC 本地分层通过，尚未整体验收**　[交付全景](Morde2-交付全景.html) · [架构决策](Morde2-全项目架构重设计.md) · [逐页对照](Morde2客户端对接OpenMausBot后端设计.md#pc-design) · [PC 交互稿](Morde2-PC端功能设计稿.html#chat) · [接口](../server/openapi/portal.yaml) · [验证记录](#release-verification) · [历史](#evidence)

<a id="delivery-plan"></a>

## 实施总结与下一次交付

**先让用户离开电脑后仍能拿到一份有依据的报告。** [发布检查示例](Morde2-全项目架构重设计.md#demo)要求主 Bot 汇总两个助手的证据，缺回退演练回执时给出暂缓建议。只有目标、权限和内容全部匹配才可保存。用户拒绝时不写入，回执丢失时按原操作核对。当前可分段演示，尚未打通保存与核验全程。

**进度口径**　共 17 项，PC 和必要服务端占 16 项，其中 8 项在各自范围内通过，6 项仍需开发，1 项待实机专项，1 项待整体验收。T06 延期。8/16 是任务计数，不能当作工时或上线完成度。各编号下的复选框为状态依据，本表记录本次核对结果。当前代码 `140f3b18`，上次文档 `4afb6268`。

| 编号 | 状态 | 已有能力或边界 | 下一步与复验条件 |
| --- | --- | --- | --- |
| [T01](#t01) | 已验收 | 新库和专属目录启动 | 每次升级复核空库启动和旧数据隔离。 |
| [T02](#t02) | 待开发 | 按用户分实例、桥接凭据热轮换 | 先做空间身份和执行环境。跨实例、子进程、旧代次和未授权出站必须被拒绝。 |
| [T03](#t03) | 已验收 | 多 Bot 和多会话映射 | 保留双账号、双 Bot、四会话和对象越权复测。 |
| [T04](#t04) | 已验收 | 发送回执、重启和消息恢复 | 保留双窗口重试、断线和事件缺口复测。 |
| [T05](#t05) | 已验收 | PC 会话操作、偏好与分支 | 已验同机独立安装。物理跨设备列入 T16。 |
| [T06](#t06) | 延期 | 原生 iOS 单独排期 | 沿用同一服务端合同，独立验收真机、接续和凭据清除。 |
| [T07](#t07) | 已验收 | 待处理、审批、追问和指定停止 | 保持请求版本校验和已处理回查。 |
| [T07a](#t07a) | 待实测 | 内屏单图标、计数、深链和键盘 | 外接无刘海屏，实切多屏、断网、锁屏和 VoiceOver，验证旧账号不残留。 |
| [T08](#t08) | 已验收 | 双 Bot 委派、执行步骤和工具回执 | 保留单项停止、失败、重连及记录不完整分支。 |
| [T09](#t09) | 待开发 | 个人模型、在途切换、预算与结算 | 先验长期运行续签与中断对账。与 T13 共验项目预算，不得扣到个人。 |
| [T10](#t10) | 待开发 | 只读、撤权复查及拒绝审计 | 先验 Host 执行前撤权零次执行，再验单文件写入、终端和界面操作。 |
| [T11](#t11) | 已验收 | 实际时钟、重启补跑和站内去重 | 保留时区、错过触发和重复扫描用例。外部推送未验。 |
| [T12](#t12) | 待开发 | 模型、记忆开关、私有技能暂停与恢复 | 补技能导入审核、记忆正文操作和连接器授权撤销。许可与不可用项逐一列明。 |
| [T13](#t13) | 待开发 | 个人接口拒绝项目数据 | 独立项目实例、成员发言审计、授权和预算。验两名成员、一名非成员及撤权重入。 |
| [T14](#t14) | 待开发 | 工作区引用、文本预览和原生语音限制 | 补产物写入与读回、拒绝与撤权。独立验证本地麦克风、取消和草稿保留。 |
| [T15](#t15) | 已验收 | 移除旧 Bot 入口与上游客户端 | 每次打包检查依赖与许可，保留原平台业务。签名、公证另验。 |
| [T16](#t16) | 待联验 | PC、临时库和非 Bot 分层回归 | 同一构建串联真实隔离 Host、OpenSandbox、跨设备、故障恢复与非 Bot 回归。 |

### 按依赖交付

1. **立即推进 T02 与 T10。** 仓内已找到 Host [协议](../runtime/morde-runtime/contract/types.go)、[提交和执行](../runtime/morde-runtime/runtimecore/core.go)。先固定空间、轮次、目标、参数摘要及授权版本。用测试执行器让操作在提交后暂停，撤权后执行次数必须为零。没有隔离证明时不开放写入、终端或界面操作。
2. **个人交付 T14。** 仅允许在可丢弃测试目录新建指定报告。测一次成功、一次拒绝、一次撤权、一次丢回执。判据分别是摘要一致、无文件、无内容泄露、无第二份文件。终端与桌面操作各自验收，不能随文件写入同时开放。
3. **项目交付 T13 与 T09。** 在 T02 空间身份上先做成员与预算的只读核对，再允许项目发言。计划与委派不得借用个人额度。T09 的个人长任务续权可并行开发，不等待项目共享。
4. **并行与收尾。** T07a 多屏、T12 技能与连接器、T14 原生语音可并行。T16 全程保留已通过项，最终使用同一构建、真实 PC 和可丢弃环境复跑。受限项不靠隐藏入口结项。T06 不纳入本次 PC 签收。

**环境准备**　开发可先用仓内合同与本机替身。实测需要核对目标 Host 版本、隔离测试 Host 和工作区标识、OpenSandbox 的本机配置入口，以及外接无刘海屏和第二台设备。只记录资源标识与配置位置，不在文档中填写凭据。

**本轮核对**　2026-12-15 重新读取本地验证记录，并以 `go test -race` 在 `runtime/morde-runtime` 的 `runtimecore`、`runtimehttp` 选跑 8 项，全部通过。涉及租约过期、目标版本、操作重放、并发与取消。见 `.local/morde2-test/design-host-core.log`。尚未验证 Bot 在 Host 执行前的最新授权、真实操作和系统隔离。本轮不新增父任务勾选。

<a id="release-verification"></a>

## 2026-12-14 至 12-15 · release 本地验证

基线 `d5a32793`，本轮代码 `140f3b18`，直接提交至本地 `release`。仅改本仓 PC、必要服务端和仓内 OpenMausBot 后端适配。外部源码仓未改动。新库应用迁移 [00376](../server/migrations/00376_openmausbot_conversation_actions.sql)、[00377](../server/migrations/00377_openmausbot_coordination_turns.sql)、[00378](../server/migrations/00378_openmausbot_message_delegation.sql) 后启动同版 Portal 和受管进程。原偏好不自动授权，旧消息默认不允许委派。日志在本机 `.local/morde2-test/`，仅含本地合成测试证据。

| 场景 | 实测和判据 | 证据 |
| --- | --- | --- |
| 受管实例联调 | 临时 PostgreSQL、本地模型替身、真实 OpenMausBot 进程，Go 竞态检测下 15/15 通过，覆盖目录兼容、仅文本模型和执行期间撤销工具权限。桌面用同一 Mac 上 3 个独立安装目录、两个合成用户、两个 Bot 和四个会话，5 次受理对应 5 笔结算。断线、丢回执、重启、偏好和分支复查通过 | [桌面联调](../server/internal/gateway/openmausbot_model_gateway_e2e_test.go)、`release-connected.log` |
| 委派和额度 | 发送端离线后两子任务各自交回报告，主 Bot 收到唤醒。两次主调用、两次子调用及一次唤醒共 5 笔。移除协作者或归档后再恢复，旧消息仍无权调用。余额不足时 429，未派发、未扣费 | [委派测试](../server/internal/gateway/openmausbot_coordination_e2e_test.go)、`release-connected.log` |
| 指定停止与详情 | 另一组实机使用本地合成 CLI，成功、仅停止所选子任务、单项失败均通过。取消确认不执行，过期及重复停止被拒绝，另一子任务完成。重连后核对两条任务的工具记录与回执。过程展示限上游已持久化、能关联且允许展示的内容 | [委派实机](../server/internal/gateway/openmausbot_delegation_e2e_test.go)、`finish-pc-trace2.log` |
| 计划与恢复 | 实际时钟触发、上海时区日程、暂停、旧版本拒绝、手动请求重放、停机错过触发后无客户端冷恢复、重复扫描验证通过。一次运行仅有一笔结算、一条任务和一条站内通知。外部推送未测 | [时钟测试](../server/internal/gateway/openmausbot_routine_e2e_test.go)、`release-connected.log` |
| PC 与非 Bot | PC 构建、ESLint、96 个文件 1,691 项测试通过。构建仍提示较大分块。实际 Electron 加合成接口（`portal-CnU674ct.js`）通过 13 个视口、同意委派、文件引用及权限撤销。桌面 337 项、同步 55 项、平台 47 项通过，合计 439 项。未在第二台物理设备上验收 | `release-web-*.log`、`release-panel.log`、`t16-desktop-final.log`、`t16-sync.log`、`t16-platform.log` |
| 后端回归 | 最终迁移版临时 PostgreSQL 的 `OpenMausBot` 专项 39 项通过（含竞态检测）。上游技能和记忆 90 项、服务端 TypeScript 检查通过 | `final-bot-pg.log`、`release-skills.log`、`release-upstream-ts.log` |

服务端 `make lint` 无问题，`make test` 和 `make race` 各通过 48 个包，`make cover` 语句覆盖率 44.1%。`make generate` 和 `npm run generate:api` 再生成前后内容一致。见 `final-go-*.log` 和 `release-generated.log`。

**集成检查的版本范围**　开发期间首次编译遇到并行接线未完成，修正后重跑。迁移至 00376 的中间轮次中，PostgreSQL 包通过，Worker 的 `TestCloudDSHCompletionRaceRecoversPendingSteerOnSameSession` 在等待独立任务结束时超时。最终代码使用新临时库单独连续复验 3/3 通过，未放宽超时和断言。见 `finish-it.log`、`finish-it2.log`、`release-steer.log`。

另一次在权限修复前已启动的全库检查中，Worker 通过，PostgreSQL 包的 `TestOpenMausBotResourceProjectBoundary`、`TestOpenMausBotResourceCapabilityRequiresActiveOwnerAndProfile` 失败。补齐个人作用域、活动用户和 Bot 校验后，两项均在竞态专项和最终全库中通过。见 `finish-it3.log` 和 `final-bot-pg.log`。

**最终集成结果 · 2026-12-15 00:02（上海）**　在代码 `140f3b18` 上使用全新临时 PostgreSQL 和迁移至 00378 的结构执行 `make it`，退出码 0，48 个包通过。PostgreSQL 包 1,419.031 秒，Worker 包 595.475 秒。外部 OpenSandbox 未配置，自动跳过，不能据此验收 T10、T13 或 T16。见 `release-it.log`。

**驱动边界**　按[受管配置](../runtime/openmausbot/server/config.ts)和[上游目录](../runtime/openmausbot/server/instance-fleets.ts)核对。仅 `openai-compat` 的 `morde` 实例经本地模型网关验收。其余同名直连实例不启用。下列驱动均未接入受管计费，不能借用个人模型凭据。

- `antigravityAgent`、`claudeAgent`、`clineAgent`、`codex`、`commandCodeAgent`、`copilotAgent`、`deepseekAgent`、`devinAgent`、`droidAgent`、`grokAgent`、`grokBuild`、`hermesAgent`、`kimiAgent`、`kiroAgent`、`minimaxCodeAgent`、`mistralVibeAgent`、`museCode`、`ompAgent`、`opencodeGo`、`piAgent`、`qwenAgent`。
- `cerebras`、`greenference`、`grok`、`groq`、`meta`、`minimax`、`mistral`、`modelgo`。

<a id="pc-alignment"></a>

## 先把实机和设计稿放到同一个场景

在 HTML 顶部点「预览场景」，或用下表链接固定初始状态。切换场景会重置预览数据。`#chat` 为有数据的样例，不能拿它和接口失败的实机直接比较。用当前源码启动实际 `morde-pc`，确认加载的资源版本，再分别比较正常、空、错误与恢复。**下表区分已通过的局部回归和仍需验证的完整链路。P1–P8 对应设计方案第 2 节。**

| 优先级与归属 | 对照样例与当前差距 | 下一步与验收判据 |
| --- | --- | --- |
| 复验 · [T05](#t05) [T16](#t16) | P1–P8 [主界面](Morde2-PC端功能设计稿.html#chat)。实机已核对八个入口、计划子导航、单一新建入口、工作区和 13 个视口 | 协作与分支已通过桌面联调。继续检查输入法、字体缩放、长标题和冷启动。任务侧栏、会话列与消息列按设计方案第 3 节量取 |
| 复验 · [T03](#t03) [T05](#t05) | P1 [加载](Morde2-PC端功能设计稿.html#loading) / [首次创建](Morde2-PC端功能设计稿.html#empty) / [Bot 失败](Morde2-PC端功能设计稿.html#bot-error)。已区分空集合和错误，503 可就地恢复 | 新账号首登、创建和切换已实测。翻页及并发重试另有数据库用例，仍需在 PC 长列表复验 |
| 复验 · [T04](#t04) [T05](#t05) | P1 [发送未知](Morde2-PC端功能设计稿.html#send-unknown)。已验证回执常显、双 Bot 草稿和四个会话分别发送，重试沿用原消息身份 | 受理前断线、双窗口重试、回执丢失、退出和重启已联调。队列满、503 与事件缺口使用本机合成接口复验 |
| 联调 · [T07](#t07) [T08](#t08) | P2 [任务](Morde2-PC端功能设计稿.html#tasks) / [无权](Morde2-PC端功能设计稿.html#task-denied) / [旧快照](Morde2-PC端功能设计稿.html#task-stale) / P5 [待处理](Morde2-PC端功能设计稿.html#inbox)与[回查](Morde2-PC端功能设计稿.html#approval-unknown)。组件测试已覆盖运行中、已结束和待核实的 6/3/1 → 2/1/0 | 追问和按消息停止已通过受管实例验证。委派报告和回执已在 PC 回查，已分层验证受管子轮次授权及 PC 指定停止。403 清理旧数据，临时失败标注快照时间 |
| 联调 · [T11](#t11) [T16](#t16) | P6 [监控失败](Morde2-PC端功能设计稿.html#monitor-error) / [定时计划](Morde2-PC端功能设计稿.html#automation)。新建计划卡住的问题已修复，实机验证就地重试、创建、暂停、启用、手动运行与通知 | 实际时钟、时区、重启及站内通知去重已通过。外部推送待验 |
| 联调 · [T09](#t09) [T12](#t12) | [P3 Bot](Morde2-PC端功能设计稿.html#bots)、[P8 设置](Morde2-PC端功能设计稿.html#settings) 已补齐默认模型写入和读回。PC 实测切换后刷新、另一 Bot 不变、403 恢复原选择 | 新请求已逐笔核对模型和结算。已验证切换期间在途请求、个人预算及撤权。项目 Bot 预算待验。无写入能力时仍为只读 |
| 阻塞 · [T02](#t02) [T10](#t10) | P7 [授权](Morde2-PC端功能设计稿.html#permissions)。已有策略不等于工具具备执行条件 | 验证换用户、换 Bot、切换电脑与工作区、版本冲突、撤销期间的在途操作。只读路径按次校验。未隔离的写入、终端、界面操作前后端均拒绝 |
| 专项 · [T07a](#t07a) [T13](#t13) [T14](#t14) | P4、P5、P7 [刘海](Morde2-PC端功能设计稿.html#notch)、[项目](Morde2-PC端功能设计稿.html#projects)与[文件](Morde2-PC端功能设计稿.html#resources) | 真机验收单图标、角标、无刘海回退、断线与深链。共享、技能、附件、产物、语音等逐项检查能力门禁。未开放项清楚说明，不能靠禁用就勾选完整功能 |

### 回归方式和证据要求

- [桌面回归脚本](../clients/desktop/harness/desktop/scripts/smoke-portal-errors.cjs) 在本机实际 Electron 中使用独立目录、临时登录身份和本地合成 HTTP 服务，加载本轮 PC 构建。按「新建计划」按钮的可用状态操作，保持事件流长连接，离开后断言连接释放。计划、任务和通知回归已通过。单独的模型替身测试见 T04。
- 切换 Bot 曾丢失输入。根因是 [页面错误边界](../web/portal/src/app/PageErrorBoundary.tsx) 按每次导航的 key 重建了工作区。现在对话和任务保持同一个边界，用户、服务地址、Bot、会话隔离草稿。用输入后立即切换、来回发送及离开侧栏进入完整列表验证。无固定等待或悬停依赖。
- 桌面视口至少对照 1512×820、1280×800、1120×710、1024×768、980×720、720×680。补测 1251/1250、1101/1100、981/980、721/720 边界两侧，直接启动与拖动缩放结果一致。按方案第 3 节量取顶栏、导航、会话列、消息列与工作区。检查长中文、超长无空格标题、键盘、输入法、低高度和错误换行。排除原生窗口栏和预览专用控件。
- 每项在原编号下记录 **构建版本、视口与缩放、合成数据、操作、预期、实测、结果与本地证据、未覆盖范围**。同图不同行为或同功能不同布局都要登记。区分静态审阅、原型交互、真实 Electron 合成接口、真实服务链与真机能力。仅当对应验收都满足才勾选，不新增平行进度表。

### 本次交互稿检查记录

2026-12-14 在本机 Chrome 打开 HTML，使用内存示例，未连接业务服务。18 个场景在 1512、1280、1024、981、980、721、720、540 八种宽度下检查主区域溢出、可见栏位和相应状态。另行操作 Bot 切换与草稿、任务筛选与返回、审批回查、刘海计数、监控重试、单次计划时间校验。**本段只记录交互稿**，当时没有重跑 Electron 或服务端，T05、T11、T16 仍需分别验收。

<a id="local-verification"></a>

<a id="task-timeline"></a>

### 2026-12-14 · T08 任务执行过程（此前验证）

- 打开「任务」或对话工作区中的任务列表，选择任务进入「执行过程」。默认展示最近 12 条，展开更早记录可回看到本次任务起点。「仅看工具」显示可见调用次数，展开单条查看结果、时间、可用的操作对象和片段大小。运行中每 10 秒刷新，可手动重新读取。
- [上游分页](../runtime/openmausbot/server/host/message-pages.ts) 每页最多 200 条。[服务端](../server/internal/app/openmausbot_task_timeline.go) 从当前账号的任务列表反查 Bot 和线程，沿当前分支回溯最多 10 页。缺页或委派起点不明时标记记录不完整。无关联线程的计划只列已知起止信息。工具无回执时保留未知结果。时间线不展示原始参数、输出或未落库的实时片段。
- PC 使用本地 `morde-pc` 与 `portal-BH8dLoa5.js`。`trace-panel.log` 记录 13 种布局回归，另在任务侧栏核对 13 次工具调用、展开较早记录、长名称换行和权限收回后立即隐藏。`trace-pc.log` 记录 96 个文件 1,676 项通过，`trace-lint.log`、`trace-build.log` 记录静态检查和 PC 构建成功，仍有大文件警告。
- [委派联调](../server/internal/gateway/openmausbot_delegation_e2e_test.go) 使用上游本地验证服务与临时 SQLite，合成 CLI、账号和登录桥接。实机分别打开两个子任务，筛选 `Bash`，用 Enter 展开回执，切回全部并刷新。一次重复运行中列表返回 500，强制使五秒缓存过期后复现测试管理器的空客户端错误。已补齐测试客户端并保留强制复查，三种场景连续两轮 6/6 通过。原始结果在本机 `.local/morde2-test/trace-desktop-initial.log`、`trace-health-before.log` 和 `trace-desktop.log`。未修改 OpenMausBot 源码，未使用外部模型。
- 将旧版委派报告和工具回执限定在上游返回的活动分支后，按下节委派命令再跑成功、停止及失败，3/3 通过，见 `trace-final-desktop.log`。`go test -race -count=1 -v ./internal/app ./internal/api -run 'OpenMausBot(Task|Delegat)'` 共 19 项通过，覆盖跨页、重复游标、同名调用、分支隔离、委派边界、操作对象筛选和未授权读取。见 `trace-go.log`。
- Go 最终 `make lint` 为 0 个问题，`make test` 和 `make race` 各 48 个包通过，`make cover` 语句覆盖率 44.1%，`make generate` 后 SQL 生成文件无变化。详见 `trace-final-lint.log`、`trace-final-test.log`、`trace-final-race.log`、`trace-cover.log`、`trace-generate.log`。本次未改数据库，未启用 PostgreSQL 和外部 OpenSandbox 专项。T08 的受管模型授权和从 PC 发起委派停止仍待独立验收。

<a id="priority-verification"></a>

### 2026-12-14 早期四项优先任务复验（迁移至 00375 时）

本地 `release` 从 `2edf8d2c` 开始。实例管理 `4e79be70`，资源执行 `3b744cbd`，审批与委派 `b2287896`。PC 使用实际 `morde-pc 0.1.0` 和 `portal-KuLQQA6N.js`，默认缩放，布局回归覆盖 13 个窗口尺寸。具体尺寸与上一轮一致。本次使用全新临时数据、本地模型替身和隔离账号。日志只存放在本机 `.local/morde2-test/`。

**升级顺序**

1. 先应用 [00375](../server/migrations/00375_openmausbot_resource_runtime_operation.sql)，再启动新服务。历史记录不补造 Host 操作 ID。存在已保存的 Host ID 时，向下迁移会主动拒绝丢弃这些 ID。
2. 服务端与 PC 同批升级。提交答复必须带详情返回的 `revision`。未携带版本的旧客户端会收到 400，需升级后重新打开请求。延期的 iOS 客户端尚未适配。受管进程冷启动时轮换凭据，重新连接运行中的健康实例沿用原凭据。

**验证入口**

- `pc-portal-errors.log` 对应 [Electron 回归](../clients/desktop/harness/desktop/scripts/smoke-portal-errors.cjs)。合成 HTTP 覆盖双窗口批准、断线拒绝、过期、撤权和目标变化。`desktop-both.log` 对应 [PC 与真实受管运行时](../server/internal/gateway/openmausbot_model_gateway_e2e_test.go)，沿用下方临时库要求，测试正则为 `^TestManagedOpenMausBotDesktop(Actions)?EndToEnd$`。两项均通过，包括原有五笔结算和退出再登录。
- `desktop-delegations.log` 对应 [委派联调](../server/internal/gateway/openmausbot_delegation_e2e_test.go)。在 `server/` 限制网络为本机，设置 `MORDE_OPENMAUSBOT_PC_E2E=1` 与 `MORDE_OPENMAUSBOT_DELEGATION_E2E=1`，运行 `go test -race -count=1 -v ./internal/gateway -run '^TestOpenMausBotDelegationEndToEnd$'`。上游临时 SQLite、模拟 CLI、合成账号映射，真实任务 API 和 PC 详情。三组均通过。
- `t02-rotation.log` 在 `MORDE_OPENMAUSBOT_MANAGER_E2E=1` 下运行 `go test -race -count=1 -v ./internal/gateway -run '^TestOpenMausBot(Manager|Isolation|Instance)'`，24/24 通过。`t10-final.log` 使用独立 PostgreSQL 和合成 Host，执行 `go test -race -count=1 -v ./internal/store/postgres ./internal/api ./internal/app -run OpenMausBotResource`，45/45 通过。测试进程的出站限制仅适用于本轮验证。
- `pc-all.log` 记录 95 个文件共 1,660 项通过。`portal-lint.log`、`pc-build.log`、`next-lint.log` 和 `next-gen.log` 分别记录 Portal 静态检查、PC 构建、Go 静态检查与 SQL 生成。构建成功，仍有大文件提示。
- Go 首轮检查发现缺少导入和一个布尔表达式静态检查问题，均已修复。`make lint` 复跑为 0 个问题。`make test race` 两轮各 48 个包通过，`make cover` 语句覆盖率 44.0%。见 `next-test-race.log`、`next-cover.log`。在最终代码上另建临时库，用 `-count=1` 复测 app、api、gateway、cmd/portal 四个包，全部通过，见 `next-it-refresh.log`。

- 本轮 `make it` 使用临时 PostgreSQL，47/48 个包通过，包含 `internal/store/postgres`。`internal/worker` 的 `TestDSHSearchReadPromptInjectionCannotEscalateTaskTools` 在轮询任务依赖时超时，详见 `next-it.log`。在新临时库以 `-race -count=5` 单独复测该用例，5/5 通过，见 `worker-retry.log`。再用新临时库运行 `go test -count=1 -timeout=45m ./internal/worker`，整包通过，用时 554.827 秒，见 `worker-it-refresh.log`。未放宽两秒的单次轮询时限或权限断言。初次超时的根因尚未确认。全量检查在开发期间启动，后续改动另做上述四包复测。外部 OpenSandbox 未配置，相关用例跳过。

### 2026-12-14 上一轮本地开发复验

**实际 PC**　`morde-pc 0.1.0`，本地 `release` 基于 `e6860b66`。集成修复 `136f3ee0`，PC 与受管实例 `e08bc57a`，刘海窗口 `1913bbc0`，重试测试 `6a3fb961`，共用隐私校验 `208808ff`。构建资源 `portal-rXHGvK_1.js`。实际 Electron 分别接入本机 HTTP 替身与本地 Go 服务。两组均使用隔离测试身份，未连接外部模型。以下路径均相对项目根目录，本地日志放在 `.local/morde2-test/`，不提交或外发。

- [PC 回归](../clients/desktop/harness/desktop/scripts/smoke-portal-errors.cjs) 连续 3 轮通过。默认缩放下按内容区 CSS 像素断言 1512×820、1280×800、1251/1250×760、1120×710、1101/1100×740、1024×768、981/980×720、721/720×680、620×580。校验无页面横向溢出、栏宽、顶栏、标题、任务行和窄窗抽屉。详见 `pc-portal-errors.log`，连续三轮记录为 `pc-portal-errors-64659-1.log` 至 `pc-portal-errors-64659-3.log`。未测每种显示器的物理像素与字体缩放。
- [刘海回归](../clients/desktop/harness/desktop/scripts/smoke-notch-panel.cjs) 通过。`pc-notch-panel.log` 记录本机原生图标、两 Bot 列表、计数、断线和深链。`desktop-all.log` 记录桌面端 337 项测试。`pc-alignment-1797243509.md` 记录本地对话回归 10/10。
- **真实中间件与运行时**　`desktop-go-fixture.log` 验证本机合成目录与设置。`release-runtime.log` 的 27 项测试覆盖受管进程、模型切换、跨账号读取拒绝、流中撤权、受保护的停止和方法准入。`pg-omb-verified.log` 的 34 项测试使用临时 PostgreSQL。`go-e2e-verified.log` 的 6 项测试使用本地 OpenMausBot 与模型替身，覆盖网关、重启、仅文本模型、旧目录、撤权及数据库用量归属。该组未启用 PC 开关，跳过的桌面用例由下一组单独执行。
- **PC 到数据库联调**　[受管桌面用例](../server/internal/gateway/openmausbot_model_gateway_e2e_test.go) 由 [Electron 脚本](../clients/desktop/harness/desktop/scripts/smoke-portal-errors.cjs) 操作实际登录页。凭据校验、安装登记、会话、Go 业务接口、临时 PostgreSQL 与受管 OpenMausBot 使用本机实现。模型、云电脑和无关外围能力使用本机替身。未连接外部模型，无实际收费。
  1. 账号 A 新建两 Bot，每个各建两个同名会话。模拟本地写入失败，确认请求数不变且草稿保留。恢复后模拟受理前断线，刷新不自动发送。同一 Electron 会话的主窗口和测试创建的第二个窗口同时重试，只发出一次，两个窗口均看到回复。
  2. 受理后丢弃回执，回查只显示一次。代理另将不同内容与已受理编号组合提交，Go 返回 409，PC 禁止原样重试。这个冲突请求没有生成新用量。
  3. 代码助手切换模型后提交第 5 条消息，故意延迟回复至 PC 退出。确认服务端交付后重启 Go 和受管进程。B 首次登录列表为空。A 重新登录读回离线期间的回复和所选模型，没有重发。
  4. `desktop-integrated-repeat.log` 记录 `-count=3` 的连续实测。每轮断言 3 次安装、2 个账号、2 个 Bot、4 个会话、5 个不同消息编号、5 个独立轮次、5 笔已结算调用。逐笔核对归属和模型。单独的服务端重启用例覆盖上游已收但回执遗失时的原编号重放。

- **复验前提**　在本机已构建 PC，限制出站到本机回环和 Unix 套接字。为本次测试单独初始化空 PostgreSQL，`CH_TEST_DATABASE_URL` 仅指向 `/tmp/morde2-model-identity-*` 下隔离的套接字。不要复用业务库。在 `server/` 执行以下用例，确认输出为 `PASS` 且有对应的五笔结算记录，跳过不计通过。

```sh
MORDE_OPENMAUSBOT_REAL_DB_E2E=1 MORDE_OPENMAUSBOT_PC_E2E=1 MORDE_OPENMAUSBOT_MODEL_GATEWAY_E2E=1 \
  go test -race -count=1 -timeout=12m -v ./internal/gateway -run '^TestManagedOpenMausBotDesktopEndToEnd$'
```

<a id="integration-blockers"></a>

### T16 集成检查与修复记录

**最终结果 · 2026-12-14 20:04（上海）**　在 `208808ff` 用新临时 PostgreSQL 运行 `make it`，退出码 0，48 个包报告通过。PostgreSQL 包 1,207.997 秒、Worker 包 598.881 秒，两包均实际执行。另在独立临时库按名称复跑最初的 140 项，140/140 通过。见 `release-integration-clean.log`、`it-clean-140.log`。外部 OpenSandbox 未配置，相关测试跳过。以下按时间保留故障与修复过程。

2026-12-14 首次在新建的本地 PostgreSQL 执行 `make it`，共 **140 个顶层用例失败**，其中 `internal/store/postgres` 128 个，`internal/worker` 12 个。未配置外部 OpenSandbox，相关测试跳过。详见 `server-integration.log`。上方 34 项 OpenMausBot 数据库专项与桌面联调单独计数。

- **对照方法**　从全量日志提取 140 个用例名。两组各用独立的临时数据库运行相同清单。用 Go `-overlay` 将 24 个有差异的服务端文件映射到 `e6860b66` 版本，无需切换工作区。基线失败 138 个，工作区失败 139 个，其中 138 个重合。见 `it-baseline.log`、`it-current.log`。
- **并发波动**　另外两项各重复 5 次。`TestCloudDSHStructuredClarificationConcurrentTasksStayIsolated` 基线失败 4 次，工作区失败 2 次。`TestDSHSearchTasksInSameConversationKeepResultsAndLedgerSeparated` 分别失败 2 次和 3 次。两边均观察到 [会话隐私校验取锁](../server/internal/store/postgres/task_privacy_read_confirmation.go) 失败，错误码 `55P03`。见 `it-baseline-repeated.log`、`it-current-repeated.log`。所有失败用例在基线上至少复现一次，不据此断言每次根因相同。
- **服务端修复**　[追问与审批](../server/internal/store/postgres/conversation_turn_gate.go) 在恢复原路由时取回原消息标识，批准前复查当前检查点。事件游标过期时完成可见性校验后才返回恢复元数据。任务图读取使用可获取共享锁的一致快照。撤权操作只从领取语句返回的新记录取值。
- **用例修复**　为任务派发、项目会话、预算及租约补齐当前必需的关联数据。历史迁移测试只运行到被测版本。后台轮询只对 `55P03` 有界重试，拒绝访问和取消继续返回错误。未恢复旧 Bot 执行入口。
- **原失败集**　提取首次全量日志所有顶层失败名称，在新临时库执行 PostgreSQL 和 Worker 两包的定向回归。`it-release-140.log` 中 **140/140 通过**，逐名比对缺失 0、额外 0、跳过 0。`gate-r3.log`、`privacy-r1.log`、`dispatch-race.log`、`project-race.log`、`worker-race-repeat.log` 另记专项竞态检查。
- **全量复验**　`release-integration.log` 中 PostgreSQL 包通过，Worker 另有 1 项间歇性失败。`TestCloudDSHNestedTaskCancellationLeavesIndependentTaskRunning` 在取消父任务后读取独立任务时遇到 `55P03`。该用例的状态读取改用已有的限时轮询，最多两秒。保持取消、独立任务结果、未运行工具三项断言。`worker-nested-race.log` 记录该用例与重试边界测试各 5 轮 `-race`，10/10 通过。
- **并发搜索**　随后 `release-integration-final.log` 仅同会话并行搜索失败。通过临时 Go 覆盖文件记录合成环境的执行错误，10 次复现 3 次。两次搜索已分别成功，Worker 最后读取任务时，行锁冲突从 `rows.Err()` 返回，导致租约到期后任务错误地转为等待用户处理。
- **修复与验证**　[共用隐私校验](../server/internal/store/postgres/task_privacy_read_confirmation.go) 对查询和迭代阶段的会话锁冲突统一处理。仅限写入前的该处 `55P03`，先回滚再等待 5、10、20、40、80 毫秒，每轮重新校验账号、项目成员与会话权限。未重放模型、搜索、写入或提交。持续占锁返回冲突，取消时终止，不返回任务内容。`worker-search-debug.log` 记录修复前情况，`worker-search-final.log` 记录修复后并发搜索 `-race` 10/10 通过，`privacy-contention.log` 记录占锁、取消和解锁 `-race` 3/3 通过。
- **环境范围**　未配置外部 OpenSandbox。以上本地记录不能证明外部服务可用。

## 范围与执行边界

- 仅在 `morde2/` 中改造。本轮只开发 `morde-pc` 与其必需的服务端适配；iOS/其他客户端不修改、不验收，相关工作保留为后续阶段。Bot 执行使用 OpenMausBot 后端，不嵌入或打包上游客户端页面，也不恢复旧 DSH Bot 执行链。
- 新项目使用全新数据库、账号、Bot 数据目录、客户端缓存与密钥；不迁移或读取旧对话、旧项目数据。为新库创建必要表结构属于初始化，不是导入旧数据；不删除旧项目的数据。
- 保留 Morde 账号、项目、云电脑、工作区、手动文件同步、模型管理和通知等平台能力；逐项适配，不以恢复旧 Bot 为回退。OpenMausBot 是 Bot 运行与上游会话状态的事实源，Morde 保存权限、映射、可对账的投影及必要的消息受理记录。
- 开发及验收只使用本机隔离环境、合成数据和本地模型替身。不得外发、上传文件或通过模型输入、日志、截图带出文件内容。不得使用旧库、旧账号、真实凭据或实际业务文件做测试。
- 必须在实际 `morde-pc` 中验收 PC 交互，优先 `make pc`；不能用普通浏览器或其他客户端代替。状态只有实现及对应验收均完成才能标记 `[x]`；环境缺失时标“待验证”，写明缺口。

## 接口与数据合同

下表区分现有接口、受限能力与待补合同。按 [OpenAPI](../server/openapi/portal.yaml)、[Go 处理器](../server/internal/api/)、[PC 数据层](../web/portal/src/app/openmausbot-api.ts) 三方对照。`{botId}` 与定义中的 `{id}` 均指有权访问的 Morde Bot。所有请求都要校验当前账号、对象归属和操作权限，空集合与读取失败分开。仅有客户端调用或上游接口不能证明 Morde 已接通。


| 接口 | 变化与约束 | 任务 |
| --- | --- | --- |
| `GET/POST /api/bots`，`GET/PATCH/DELETE /api/bots/{botId}` | **已实现本地 API**。列出、创建、查看、修改及删除本人有权管理的 Bot；创建携带名称和幂等键，返回 Morde Bot ID 与状态。受管实例缺已验证文本模型时，新请求在预留前返回 409 和 `details.reason=bot_text_model_required`，原成功请求仍能按幂等键回查。删除会拒绝仍有未完成工作的目标；越权或目标不存在不泄露其他账号信息。 | T03、T05 |
| `GET/POST /api/bots/{botId}/conversations`，及单会话 GET/PATCH/DELETE | **已实现本地 API**。每个 Bot 可有多个稳定的 Morde 会话 ID，映射到该用户隔离实例中的上游线程；列表、创建和修改均按 Bot/用户校验。 | T03、T05 |
| `GET/POST /api/bots/{botId}/conversations/{conversationId}/messages` | **已实现本地 API**。GET 分页返回上游消息投影和 Morde 投递状态；POST 持久受理客户端消息 ID 与幂等键，返回 `202` 和 accepted/queued/unknown 状态，不把受理当完成；相同身份改内容返回冲突。PC IndexedDB 发件箱已按账号作用域接入；本机 PC 断线恢复已分层验收。 | T04、T05 |
| `GET /api/bots/{botId}/conversations/{conversationId}/events` | **已实现本地 API**，仅发该线程的 ready/changed/ping 提示；不泄露上游事件 payload。断线、游标缺口或不可续传时客户端须重读消息与状态，撤权后关闭流。 | T04、T08 |
| `GET /api/bots/{botId}/conversations/{conversationId}/requests/{requestId}`；`POST .../requests/{requestId}/responses`；`POST /api/bots/{botId}/conversations/{conversationId}/stop` | **已实现本地 API**。详情返回账号和请求绑定的 `revision`。提交示例 `{"revision":"<详情中的64位十六进制值>","behavior":"answer","message":"仅整理本地资料"}`。授权用 `allow` 或 `deny`，省略 `message`。版本缺失或格式错误返回 400，内容变化或已处理返回 409。202 后按原请求回查。停止绑定 `client_message_id` 与上游活动轮次，受管实例联调通过。 | T07、T08 |
| `GET /api/bot-tasks/timeline?bot_id={bot_id}&task_id={id}` | 只读，传同一列表行的 Bot 和任务标识。返回 `items`、`linked`、`truncated` 及原 Bot 和任务标识。无权、对象不一致或来源异常时隐藏旧记录。参数、示例与信息范围见[设计方案第 4 节](Morde2客户端对接OpenMausBot后端设计.md)。 | T08 |
| `GET /api/bot-tasks` | 已有账号投影。`bot_id` 可选，`limit` 默认 50、最多 100，`cursor` 绑定筛选。`items / as_of / history_window_days / has_more / next_cursor / truncated` 分别表示本页、快照时间、历史窗口、后续页及来源截断。重连从首屏对账。能核对来源的委派行同时返回 `main_bot_id`、`main_conversation_id` 和 `delegation_id`，报告与回执按需读取。末页兼容省略 `next_cursor`。 | T08 |
| `GET /api/bots/{id}/conversations/{conversation_id}/delegated-tasks` | 返回委派明细及符合条件时的 `can_stop / stop_guard`。按授权映射查 `delegation_id`、状态一致性、报告、核验与回执。禁止把列表 `id` 或原始线程 ID 当作委派 ID。缺关联则收起对应操作。 | T07、T08 |
| `POST /api/bots/{id}/conversations/{conversation_id}/delegated-tasks/stop` | 从最新明细取 `delegation_id / collaborator_bot_id / stop_guard`。服务端重验本人、任务控制权限、主子映射与活动轮次。204 后刷新，不凭列表行或旧回执判断已停止。 | T08 |
| `GET /api/bots/{id}/conversation-preferences`、`PATCH …/conversations/{conversation_id}/preferences`、`POST …/conversations/{conversation_id}/forks` | 偏好含 `mark`（none、pinned、archived）和 `participant_bot_ids`（至多 16）。从当前分支最近已完成文本分支，需 `Idempotency-Key`。首次 201，重放 200，结果未知时不重复创建。 | T05 |
| `POST …/conversations/{conversation_id}/messages` 的 `delegated_bot_ids` | 每次发送明示选 1–4 个候选 Bot，需 `openmausbot_delegation_write` 和支持工具的模型。实际委派由运行时决定。不能与文件引用同发。省略即不授权。 | T08 |
| `POST /api/model/v1/openmausbot/coordination-capability` 和 `…/routine-capability` | 仅受管实例经本地桥接调用。子任务、主 Bot 唤醒及计划分别验证轮次和归属，独立结算。PC 不接收这些凭据。 | T08、T09、T11 |
| `PATCH /api/bots/{id}/memory-mode`、`PATCH /api/bots/{id}/private-skills/{name}` | 传 `enabled`，技能另需摘要返回的 `revision`。只操作当前 Bot，操作后重读摘要，冲突先刷新。 | T12 |
| `POST /api/bots/{id}/conversations/{conversation_id}/workspace-files` | `host_id / workspace_id` 列出授权快照，续页带 `after / revision`，预览带完整 `file`。单个 UTF-8 文件最多 40 KiB。发送消息仅带 `workspace_file` 引用，受理及执行须重验。 | T14 |
| `GET /api/bot-requests` | 已有待决投影。`limit` 默认 20、最多 50，`cursor` 原样续传。总量读 `pending_count`，点击按原对象回查。与既有平台审批分来源去重，不能相加未读通知。 | T07、T07a |
| `/api/projects/{id}/conversations…` | 现有平台会话不能证明 Bot 项目接入。成员、发言人、项目实例与审计补齐前，`openmausbot_project_conversation_v1` 缺失即拒绝共享 Bot 操作。 | T13 |
| `POST /api/model/v1/chat/completions`、`GET /api/available-models` | **Morde 网关本地已接入 OpenMausBot managed OpenAI-compatible provider**。逐次 capability 限定个人 Bot/会话/消息，模型 ID 来自 owner-scoped 且已验证的文本模型目录；每个模型请求使用独立幂等键，完全相同的请求重试复用原键。沿用 Morde 用户额度与用量结算；项目 Bot、项目预算和其他 CLI/driver 尚未接入，调用结果未知时不承诺持久回放。 | T09 |
| `PATCH /api/bots/{id}/model` | 已接入 [Go 路由](../server/internal/api/openmausbot_settings.go)、OpenAPI、PC 和客户端凭据通道。需 `openmausbot_model_write`。请求示例 `{"instanceId":"morde","model":"p1234567"}`。仅限本人活动 Bot 和已验证文本连接。成功时 `bot.id` 和 `bot.modelSelection` 已从运行实例核实。403 不可用，409 状态冲突，写入结果不明时重读摘要。 | T09、T12 |
| `GET /api/bots/{id}/settings-summary` | 已有安全只读摘要，提供显示名、模型 ID、技能白名单、记忆索引大小和工具受限原因。基本资料修改走 Bot 接口。记忆正文、技能编辑和连接器密钥不由该接口提供。 | T12 |
| `GET /api/bots/{id}/resource-grants`，`PUT / DELETE …/resource-grants/{host_id}/{workspace_id}` | 保存体带 `permissions` 与 `expected_version`。当前公开 PUT 仅允许读取，含写入、终端、界面权限的整批提交返回 403。既有策略可按查询参数 `expected_version` 撤销。冲突后重新读取。工具执行仍需逐次校验。 | T10 |
| `GET / POST /api/bots/{id}/routines` | 已有列表与创建。创建传 `request_id / name / prompt / schedule`。PC 表单支持 `daily` 或 `once`。读回 `enabled / next_run_at / updated_at / last_runs`，不推定时区、默认启用值或关联线程。 | T11 |
| `PATCH …/routines/{routine_id}/enabled`，`POST …/routines/{routine_id}/runs` | 同一 Bot 前缀。启停传 `enabled`，手动运行传 `request_id`，两者均带 `expected_updated_at`。手动回执按运行 ID 查任务，结果未知先核对，禁止重复触发。 | T11 |
| `/api/schedules`、`/api/notifications` | 保留平台计划和通知。Bot 计划只有一个执行者，按运行 ID 去重。旧调度路径不得重复启动相同 Bot 工作。 | T11 |
| `/api/conversations/…/attachments/…` | 旧个人附件路径，未证明适用于新 Bot 会话。须先制定受权关联、大小、去重、预览与撤销合同，本地合成内容不可外发。 | T14 |
| 上游 `POST /api/bots/{botId}/messages`、`GET /api/events`、线程消息/审批/停止接口 | **已有上游接口，仅供服务端适配器调用**。固定关联用户、Bot、线程；`sendId` 为 16–80 位字母、数字、`_` 或 `-`，同一消息重试复用同一值。 | T03、T04、T07、T08 |
| `/api/bot-engine/*` | **公开客户端通配代理已移除**。内部 OpenMausBot 业务路由和按实例 capability 保护的 SSE/运行时通信仍保留；旧 Bot 对话写入口被拒绝，Morde 非 Bot 的 `/api/tasks` 提交保持可用。 | T15 |

**恢复请求时保留原身份。** 客户端发送后断线时，如果服务端已经提交受理记录，就用原消息 ID 查询或重试；适配器把它稳定映射到上游 `sendId`（必要时对作用域和原 ID 做确定性转换），并记录内容摘要。若上游去重在重启或时效边界无法证明有效，显示“结果未知”并对账，不换 ID 重新执行。模型调用的幂等标识按**每次模型请求**生成，同一请求重试复用，不能让一个 turn 内的多次调用共用一个标识。

## 第一阶段：Morde 界面与多 Bot 基础闭环

<a id="t01"></a>

- [x] **T01 新项目启动与数据边界**　本机合成环境通过 · [原记录](#log-t01)
  - [x] 2026-12-14 · [启动边界用例](../scripts/start-openmausbot.test.mjs) 7 项通过，见 `runtime-boundary.log`。验证受管目录归属、HOME 与 XDG 隔离、错误凭据和旧单实例目录拒绝、PC 与运行时启动目标独立。测试只使用临时文件。
  - [x] 2026-12-14 · [桌面联调](#local-verification) 使用空库、独立数据目录和三个新客户端目录。两个合成账号通过登录表单和真实凭据校验。退出 PC 时第 5 条消息已受理，模型尚未返回。退出后服务端完成交付，重启 Go 和受管进程后，原账号以新客户端重新登录可读回结果，无需补发。
  - 验收时在独立临时目录及新测试库启动、停止和重启；核对只生成新数据，关闭客户端不自动停止已受理工作；未配置的能力明确不可用。测试不读取或清理旧数据。

<a id="t02"></a>

- [ ] **T02 用户实例与受控连接**　依赖 T01 · [原记录](#log-t02)
  - [x] 2026-12-14 · [双实例回归](../server/internal/gateway/openmausbot_manager_test.go) 验证两账号独立端口与凭据。缺凭据和错实例凭据均被拒绝，管理器重建后连接原实例。
  - [x] 2026-12-14 · [隔离回归](../server/internal/gateway/openmausbot_isolation_test.go) 覆盖并发建实例、拷贝状态、替换目录与端口归属变化。复用连接时重新校验，事件流逐帧校验，静默期间也定时检查。绑定失效后中止流并丢弃未交付帧。见 `release-runtime.log`。
  - [x] 2026-12-14 · [实例轮换](../server/internal/gateway/openmausbot_instance_test.go) 通过。两个管理器四次并发请求只重启一个进程，端口及原 Bot 保留，旧凭据返回 403，旧代理返回 503。覆盖轮换中断恢复、目录归属异常及撤权后丢弃在途响应。
  - [x] 2026-12-14 · [管理器热轮换](../server/internal/gateway/openmausbot_rotation.go) 在原 PID 和端口完成，原凭据 403、旧代理 503、旧事件流关闭，另一管理器能重连，在途模型调用独立结算。由本地管理器方法触发，未开公网换密接口或定时轮换。见 `t09-hot.log`、`release-connected.log`。
  - [ ] 在专用隔离环境验证同 UID 不可信进程、子进程、实例间网络和出站策略。独立目录和桥接凭据无法替代系统隔离。
  - 按账号隔离进程、子进程、数据、凭据与网络。验证同 UID 风险、实例凭据失效与已打开的事件流。
  - 验收时，两个合成用户并发创建实例和 Bot，账号 A、未授权本机进程及其他实例不能读取或操作 B；撤权后新请求和既有事件流均失效。隔离能力不可用时拒绝开放，不退回共享本机端口。

<a id="t03"></a>

- [x] **T03 多 Bot 与多会话映射**　对象映射验收通过，系统隔离仍归 T02 · [原记录](#log-t03)
  - [x] 2026-12-14 · 隔离 Electron 通过界面创建两个同场景 Bot，每个各建两个同名会话并分别发送，逐条核对本地 HTTP 服务收到的 Bot 和会话标识。独立临时 PostgreSQL 通过映射幂等、并发、越权、修改、删除冲突及翻页测试。
  - [x] 2026-12-14 · 两个受管进程验证 A 建两个 Bot、B 建一个 Bot，跨账号读取、跨对象改名被拒绝，删除会话不影响同级会话。缺少文本模型时，PC 指向配置入口且重查保留名称。服务端在新建前拒绝空目录，不留预占记录，目录变化后已成功请求仍可回查。
  - [x] 2026-12-14 · [桌面联调](#local-verification) 从 PC 创建两 Bot、四会话，在同一 Go 服务、临时库和受管实例核对实际收发及刷新后的隔离。
  - [x] 2026-12-14 · 先后以两个新账号登录。B 首次进入列表为空，A 重新登录保留原会话和模型。真实账号校验、并发建实例与数据库映射用例分别复验。登录测试使用新建合成账号。
  - 使用两个新建合成账号复验分页、同名对象、跨用户访问、删除冲突及写后对账。
  - 验收时，一个新用户创建两个 Bot，每个 Bot 新建两个会话；列表、修改和删除只作用于指定对象；跨用户和错误 Bot/会话组合被拒绝；新库初始化与并发创建经 PostgreSQL 集成检查。

<a id="t04"></a>

- [x] **T04 发送、事件和断线恢复**　本机分层验收通过，依赖 T03 · [原记录](#log-t04)
  - [x] 2026-12-14 · 每次订阅独立持有游标。切换、退出和首事件前断开都会取消代理请求。回执截断后按原消息身份重发，只落一条记录。临时 PostgreSQL 与本地 OpenMausBot 进程通过重启恢复测试。
  - [x] 2026-12-14 · [桌面联调](#local-verification) 受理前断线，刷新不自动重发，手动重试沿用原 Bot、会话、内容、消息编号和幂等键。收到服务端 `accepted` 后截断回执，最终对账只有一条消息、一次结算。两种情形均已连续复验三轮。
  - [x] 2026-12-14 · [桌面合成接口回归](../clients/desktop/harness/desktop/scripts/smoke-portal-errors.cjs) 验证队列满时不受理，手动重试复用原请求。编号冲突时禁止原样重试，不显示内部错误详情，不增加回执。[组件用例](../web/portal/src/routes/BotAssistant.test.tsx) 覆盖本地队列读写失败时保留草稿并阻止发送。
  - [x] 2026-12-14 · 同一条桌面链路验证进程重启、双窗口并发重试、本地队列写失败和消息编号冲突。第二个窗口共用测试账号的 Electron 存储分区，未覆盖不同设备并发。
  - [x] 2026-12-14 · 发件箱每次领取附独立标识。旧窗口晚到的结果不能覆盖后续尝试。超过两分钟的发送记录转为待核对，无自动重发。编号不符时不承认回执，同编号不同正文时保留本地内容。见 `delivery-before.log`、`delivery-after.log`、`collision-before.log`、`collision-after.log` 和 `pc-all.log`。
  - [x] 2026-12-14 · PC 接本机合成接口复验队列满和 503。503 时显示暂不可用与待核对，收到 `resync` 后重读快照，撤下重试按钮，无第二次发送。另用本机受管实例验证上游已收、回执丢失后重启并按原标识重放，只产生一次调用。见 `pc-portal-errors.log`、`go-e2e-verified.log`。没有在上游进程制造实际队列饱和。
  - 覆盖受理前、上游已收、回执丢失、队列满、原身份内容冲突、事件缺口与本地发件箱不可用。
  - 验收时，本地上游实例和模型替身中，两个 Bot 的消息不串线；在受理前后、上游接收后分别断线/重启并用原 ID 恢复，不重复产生消息或误报完成；上游不可用、冲突与状态未知可见。

<a id="t05"></a>

- [x] **T05 对话与桌面导航对齐**　依赖 T03、T04 · [原记录](#log-t05)
  - [x] 2026-12-14 · 八入口导航、计划子导航、Bot 管理入口、单一新建会话入口、独立重命名、工作区标签、会话与任务共用的草稿上下文已接入。13 个视口实测通过。1512 宽时消息列 893，1120 时为 501。720 宽时两侧收起，消息列 662。服务错误恢复后才显示首次创建。
  - [x] 2026-12-14 · 已加载消息可搜索，独立编辑名称。置顶、归档已改由服务端按用户、Bot 和会话保存。实机已复验菜单操作。
  - [x] 2026-12-14 · 修复真实运行时将执行摘要显示为第二条回复的问题。按消息类型隔离，保留正文相同的普通消息。组件和桌面联调均验证单次回复只展示一次。
  - [x] 2026-12-14 · [会话偏好与分支](../server/internal/app/openmausbot_conversation_actions.go) 通过[桌面联调](#release-verification)。置顶、归档确认和恢复、候选协作者跨安装读回、最新文本分支和原会话内容均已核对。归档拒发，偏好不授予执行权。物理跨设备复验保留在 T16。
  - 项目使用现有 BotAssistant。继续验证服务地址或账号变化时清理旧数据，切换 Bot 和会话时分别恢复滚动位置、草稿、订阅游标和回包。
  - 验收时，启动实际 `morde-pc`，创建并切换两个 Bot、各发消息、切换多个会话；界面为 Morde 风格，无上游 iframe、上游前端页面或独立普通用户 Web 入口。发送失败、断线、恢复和无障碍状态可辨认。

<a id="t06"></a>

- [ ] **T06 iOS 原生多 Bot**　延期 · [原记录](#log-t06)
  - 保留原记录，后续另验，不纳入本轮依赖或签收。

## 第二阶段：任务、审批和平台能力

<a id="t07"></a>

- [x] **T07 待处理、审批、追问与停止**　PC 本地分层验收通过，使用 T04、T05 的已接入路径 · [原记录](#log-t07)
  - [x] 2026-12-14 · [待处理](../web/portal/src/components/BotInbox.tsx) 按账号读取 Bot 授权和追问，区分平台审批。展开后按请求身份回查。合成实机验证选择不会自动发送、可改写文本、只发送一次、处理后列表和计数清除。
  - [x] 2026-12-14 · 组件验证跨页重复项、身份或目标不符时禁止审批、403 清除旧数据。结果不明后再读到只读请求仍保持提交锁，只有身份匹配且状态为 `settled` 才解锁。
  - [x] 2026-12-14 · [停止测试](../server/internal/gateway/openmausbot_requests_test.go) 通过本地真实运行时和模型替身验证按快照停止，验证失效快照、错误 Bot 或线程不得中断当前轮次。
  - [x] 2026-12-14 · [审批卡](../web/portal/src/components/OpenMausBotRequestCard.tsx) 提交前重新读取详情，服务端再校验账号和版本。合成 HTTP 下两个 Electron 窗口同时批准只产生一次提交，拒绝回执丢失后查回结果。过期、撤权、目标变化均未提交。已处理区只在本机按账号保存最近 20 条操作引用，展开时向服务端核对，未确认的结果单独提示。
  - [x] 2026-12-14 · 真实 PC 登录并答复 OpenMausBot 单题追问，模型替身收到指定答案。回查已处理记录可返回原会话。另建会话后停止指定消息，确认目标调用取消、原回复保留。多题、多选、固定答案和不支持的协议保持只读。授权批准与拒绝使用合成接口，跨设备另验。
  - 合并入口，保留来源、账号、Bot、会话与原请求身份。验证选项和自定义回答、请求过期、重复点击、跨窗口已处理、断线未知回查与精确停止。
  - 验收时，PC 的批准、拒绝和文本答复仅作用于指定请求；重复点击、过期、目标变化、撤权、断线导致结果未知时不误批、不重复执行。跨端同一请求由后续阶段另行验收。

<a id="t07a"></a>

- [ ] **T07a macOS 刘海提醒**　依赖 T07 · [原记录](#log-t07a)
  - [x] 2026-12-14 · [原生实机脚本](../clients/desktop/harness/desktop/scripts/smoke-notch-panel.cjs) 通过。左侧单图标位于 616,1，大小 44×30，验证两 Bot 的 2→1→0、断线与恢复、列表和精确跳转。客户端兼容末页空字符串并拒绝游标自循环。
  - [x] 2026-12-14 · 桌面凭据经 Go 鉴权中间件读取 `GET /api/bot-requests`，修复原先进入业务层前返回 403 的问题。逐方法检查待办、模型、授权、委派及计划路由，未开放的方法继续拒绝。
  - [x] 2026-12-14 · 修复面板加载期间发生布局变化时窗口提前显示的问题。`pc-notch-race-repro.log` 复现提前显示。实际内屏加 `--layout-during-open` 模拟系统布局变化，面板正常展开。用 Tab 选中第二条，刷新后交换两项顺序，按 Enter 仍进入同一 Bot、会话和请求。见 `pc-notch-race-keyboard.log`。原事项移除时焦点回到「收起」已有单元测试。
  - [x] 2026-12-14 · `--lifecycle --layout-during-open` 复测全屏、开关、失焦、Shift+Tab、Esc、Space、Enter、503 后恢复、切账号与退出原生辅助程序。见 `t07a-lifecycle-final.log`。
  - [ ] 外接无刘海屏、多屏实切、真实断网、锁屏和 VoiceOver 待验。布局与锁屏事件模拟只验证回调。
  - 复核收起窗口、左侧单图标、计数一致、弹出列表、原窗口定位。补真断网、多显示器、锁屏、退出、设置开关、键盘与无刘海回退。
  - 验收时，用隔离合成账号和本地服务运行真实 `morde-pc`；在带刘海的 macOS 真机验证收起、两 Bot 待办数量、弹出列表、进入指定事项、处理后数量变化、零待办、断线恢复、跨端先处理、切账号、退出和任务持续运行；另验多屏/无刘海回退、全屏、键盘与 VoiceOver。真实硬件或场景未测时不得勾选或声称实现。设计参考为 [PC HTML 设计稿](Morde2-PC端功能设计稿.html)及[产品评审](Morde2-PC产品设计评审.md)；本机真实 Electron 的安全区定位、两 Bot 计数、原生图标点击与精确深链已通过合成数据验收，完整异常与辅助功能场景仍待验证。

<a id="t08"></a>

- [x] **T08 同源任务列表与委派详情**　依赖 T04、T05，联动 T07 · [原记录](#log-t08)
  - [x] 2026-12-14 · 两处任务共用选择范围，详情按需展开，返回恢复选中行的焦点。按更新时间去重，运行中置顶，未知记录可折叠。实机验证侧栏到整页再返回、503 重试及 403 隐藏旧记录。
  - [x] 2026-12-14 · 任务样本含 10 条，组件断言筛选前运行中 6、已结束 3、待核实 1，筛选后分别为 2、1、0。503 只在任务区提示，顶栏不误报连接中。
  - [x] 2026-12-14 · [任务详情](../web/portal/src/routes/BotTasks.tsx) 按主 Bot、主会话、委派和协作者核对报告及工具回执。上游一个主 Bot 和两个子 Bot 完成双成功、指定停止和单独失败三组验证。重建读取端后，PC 分别打开两项核对，另一子任务正常完成，失败项无成功报告。
  - [x] 2026-12-14 · [任务执行过程](#task-timeline) 已接入任务页和侧栏。支持按当前分支展示执行步骤、逐次工具调用、展开回执、刷新和部分记录提示。工具结果、委派报告和任务最终状态独立判定。
  - [x] 2026-12-14 · [受管委派](../server/internal/app/openmausbot_coordination.go) 对每条消息单独确认，子 Bot 与主 Bot 唤醒各自授权和计费。撤销后再加回不恢复旧授权。PC 实机按最新活动轮次指定停止，通过[分层核对](#release-verification)。
  - P2 两处共享同一状态映射。运行中置顶，已结束在后。未知按方案第 4 节折叠保留。验证筛选及返回位置、游标续页、截断提示、重连去重和详情缺字段。
  - 验收时，用本地合成任务由一个主 Bot 协调至少两个子 Bot，展示各自真实结果；并行会话、停止指定任务、失败和客户端重连后状态归属正确，不影响其他任务。

<a id="t09"></a>

- [ ] **T09 模型网关与额度**　依赖 T02、T04 · [原记录](#log-t09)
  - [x] 2026-12-14 · 本地受管 OpenMausBot 与模型替身验证模型网关、仅文本模型、目录兼容、撤权和 PostgreSQL 用量归属。PC 未得到写入能力时禁用模型修改。
  - [x] 2026-12-14 · [桌面联调](#local-verification) 按用户、Bot、会话和发送标识关联 5 个独立轮次与 5 笔结算。代码助手前两次使用初始模型，切换后第 3 次使用新模型，重启后选择仍保留。模型替身每次返回 3 个输入、4 个输出 token。
  - [x] 2026-12-14 · 默认模型写入、独立读回和能力声明已接入。两个受管实例分别切换自己的连接，拒绝另一用户的连接，管理器重连后读回一致。PC 通过合成接口验证 A 修改、刷新保留、B 不变、拒绝后还原。
  - [x] 2026-12-14 · [在途切换](../server/internal/gateway/openmausbot_model_switch_e2e_test.go) 两次忙碌冲突返回 409。空闲会话连续三次切换，在途旧调用与后续新调用按原模型各结算一次。未传输出上限时按可用额度调整，显式超额拒绝。`t09-switch-repeat.log`、`t09-project.log` 覆盖连续切换及平台原有项目预算。
  - [ ] 项目 Bot 调用身份、项目预算及撤权仍依赖 T13。仅个人受管驱动通过，其他驱动见[驱动边界](#release-verification)。
  - 在完整服务链核对逐次调用身份、长任务过期、流式中断、撤权、重试、结算和计划身份。
  - 验收时，本地模型替身完成多次连续模型调用、工具调用和重试；额度、拒绝、部分流失败及用量归属正确。逐一登记 CLI/驱动是否接入，未接入的驱动不宣称受 Morde 网关约束。

<a id="t10"></a>

- [ ] **T10 电脑、工作区与资源执行**　依赖 T02、T03 · [原记录](#log-t10)
  - [x] 2026-12-14 · 未隔离的写入、终端、界面操作在 PC 禁用，公开授权接口拒绝包含这些权限的整批请求。撤权领取从 UPDATE 返回行读取领取人和次数，旧检查点会拒绝，第二个工作进程不能重复领取、释放或结算。临时 PostgreSQL 专项 34 项全部通过，含竞态检测。
  - [x] 2026-12-14 · [资源联调](../server/internal/store/postgres/openmausbot_resource_execution_integration_test.go) 修复账本 UUID 被误作 Host 操作 ID 的问题。读取同时校验授权、工作区版本和整文件摘要。覆盖受限路径、硬链接、目标不可用、拒绝审计、在途撤权、Host 取消对账及迁移保护。无可靠 Host ID 的历史副作用记录保留待核。
  - [x] 2026-12-14 · [项目资源边界](../server/internal/store/postgres/openmausbot_resource_project_boundary_test.go) 复现共享电脑读取期间撤销成员资格后仍返回 22 字节合成内容。补齐交付前的成员状态与禁用账号复核。`t10-boundary.log` 中 61 项通过，含 47 项资源检查。
  - [ ] 仍需本机专用隔离环境、指定测试 Host 与可丢弃工作区，验证真实 Host 的执行前校验、读取和撤权，补齐隔离执行器后再验写入、终端及界面操作。
  - 默认无权限。按选定的 Bot、Host、Workspace 分别授权读取、写入、终端、界面操作。授权策略、拒绝审计和只读路径已通过本地分层验证。
  - 验收时在本机隔离的合成工作区和指定测试电脑验证文件读写、终端及可观察的界面操作；越权、目标不可用和撤权均被拒绝。原 PC 文件夹同步的手动单向、冲突和删除规则不变。

<a id="t11"></a>

- [x] **T11 计划、目标、触发和通知**　依赖 T04、T07 · [原记录](#log-t11)
  - [x] 2026-12-14 · 实机通过监控失败就地重试、定时计划新建、暂停、启用、立即运行、任务投影和通知。重新生成并核对通知扫描记录的 sqlc 类型。
  - [x] 2026-12-14 · 临时 PostgreSQL 验证[通知扫描租约与同次运行的通知去重](../server/internal/store/postgres/openmausbot_routine_notifications_integration_test.go)，计划调用的用量绑定所属用户。实际时钟与重启另见下项。
  - [x] 2026-12-14 · 上游计划改走 `/api/routines`。每次运行按所属账号、Bot、有效轮次和内容核对并独立结算。私有登记文件只供冷启动定位，不能授权。实际时钟和停机恢复通过[受管联调](#release-verification)，外部推送待验。
  - 新建超时与离开会话后事件流未释放有关。继续核对时区、版本冲突、手动请求幂等、周期计划恢复、真实链路通知去重与精确运行记录。监控请求须与其他计划子页隔离。
  - 验收时在隔离时钟/本地触发环境新建、启停并触发计划；运行记录和结果在任务区及通知中查看，相关对话按权限可访问，对话正文不插入任务进度或结果卡。保留上游线程内事件和原始关联，将审批或追问投影到待处理；不得因隐藏进度而丢失决策请求。断线或重启不产生重复执行或错误通知，旧 DSH 计划不再触发。推送若无法本地验证，注明待验证。

<a id="t12"></a>

- [ ] **T12 Bot 设置、技能、记忆、工具**　依赖 T03、T07、T09 · [原记录](#log-t12)
  - [x] 2026-12-14 · 对话与设置使用同一模型接口和摘要。保存期间暂停当前 Bot 发送。无能力声明时禁用修改，模型保存失败时保留表单，暂不提交名称与简介。
  - [x] 2026-12-14 · 已接入并验证基本资料、默认模型、记忆启停、私有技能暂停与恢复、工作区读取授权与撤销。停用记忆不删除原有数据。只允许恢复此前经审核、内容未变且由本入口暂停的私有技能。实测暂停再恢复后，旧版本仍能再次暂停。现已将版本绑定 Bot 并在每次切换时更新，旧请求被拒绝，见 `release-skill-before.log` 与 `release-skills.log`。记忆开关经真实受管实例与 PC 读回，技能采用上游测试和 PC 合成接口分层验证。见[运行摘要](../web/portal/src/components/OpenMausBotSettingsSummary.tsx)、`release-skills.log`、`release-panel.log`。
  - [ ] 受外部服务或许可限制的云能力及连接器未验。未接入任意技能导入、记忆正文编辑及外部连接器授权。高权限工具依赖 T10。
  - 区分可修改的基本资料、只读摘要及默认模型。配置与授权分开验收。对未开放的技能编辑、记忆正文、工具和连接器不给虚假成功反馈。
  - 验收时在 Morde 中完成本地可用能力的查看、修改、授权、撤销并核对上游状态；列明各项“已接入并验证 / 受外部服务或许可限制 / 未接入”，不可因上游有代码就标为完成。

<a id="t13"></a>

- [ ] **T13 项目共享与成员授权**　依赖 T02–T04、T07 · [原记录](#log-t13)
  - [x] 2026-12-14 · [个人路径隔离](../server/internal/store/postgres/openmausbot_project_boundary_test.go) 拒绝通过个人 Bot 或会话接口列举、读取、重命名、删除和重放项目对象。已纳入 `final-bot-pg.log`。
  - [ ] 仍缺项目独立实例、两成员共享及发言人审计正向链路。`openmausbot_project_conversation_v1` 保持关闭。
  - 沿用项目浏览与成员能力。项目独立实例或等效隔离、成员审计及能力开关全部验证后，才允许共享 Bot 对话。
  - 验收时，两个授权成员在同一项目看到同一会话且发言人正确；非成员、已撤权成员不能读取、发消息或审批；项目 Bot 无法访问其他项目或个人空间。隔离与审计未通过前，该入口保持不可用。

<a id="t14"></a>

- [ ] **T14 附件、产物与语音**　依赖 T04、T05、T10 · [原记录](#log-t14)
  - [x] 2026-12-14 · [工作区引用](../server/internal/app/openmausbot_attachments.go) 与[实机脚本](../clients/desktop/harness/desktop/scripts/smoke-attachment.cjs) 验证授权列表、文本预览、取消保留草稿、超限拒绝、引用发送、刷新与撤权。PC 支持按同一版本前后翻页，预览按大小与 SHA-256 验证，同长度错内容也拒绝展示。现有工作区产物可按相同权限查看，无任意本机文件上传。
  - [x] 2026-12-14 · Bot 语音要求原生桥，缺失时禁止在线回退。模拟原生事件覆盖取消、切换会话和延迟回调。
  - [ ] 尚缺真实 Host 生成产物、保存和撤销闭环，未采集真实麦克风输入。等待 T10 及可隔离的本地语音环境。
  - 核对语音入口和真实可用性，附件、产物与工作区按授权映射。保留消息字段白名单。验证不可用、取消和失败，不丢草稿。
  - 验收时，使用合成文件在本地完成附件和产物的发送、查看与权限拒绝；无文件或内容外发。测试语音和预览的可用/不可用状态，超过大小上限时清楚报告，不静默截断。

## 第三阶段：退出旧接入并完成整体验收

<a id="t15"></a>

- [x] **T15 移除上游客户端和旧 Bot 入口**　仅此范围已完成 · [原记录](#log-t15)
  - 保留上游后端与所需共享模块。历史 Mac arm64 内容扫描通过，DMG 未签名或公证。升级和重打包仍须回归，其他能力完成度单独验收。
  - 验收时，PC 产物不含上游客户端页面，Bot 能力仍由上游后端提供；旧执行链不能接收新 Bot 工作，直接访问通配代理被拒绝。保留上游后端实际依赖、Apache 许可和 NOTICE；`server/index.ts` 仍引用的 `src/lib/composer-attachments.ts` 等文件不能误删。

<a id="t16"></a>

- [ ] **T16 PC 端到端与非 Bot 回归**　依赖 T01–T05、T07、T07a、T08–T15 · [原记录](#log-t16)
  - [x] 2026-12-14 · 本地桌面回归覆盖 13 个视口、旧断点两侧、键盘关闭、独立草稿、双 Bot 发送、计划和追问。客户端与数据库测试用独立合成数据。
  - [x] 2026-12-14 · PC 界面 94 个测试文件共 1,645 项通过，桌面客户端 337 项通过。PC 构建和静态检查通过，仍有构建分块体积告警。服务端 `make lint test race cover` 通过，语句覆盖率 44.0%。见 `pc-all.log`、`desktop-all.log`、`pc-build.log`、`portal-lint.log` 和 `release-go-clean.log`。
  - [x] 2026-12-14 · 在临时目录重新执行 `make generate` 和 `openapi-typescript`，核对 sqlc 目录和 PC 接口类型与工作区完全一致，见 `generated-again.log`。
  - [x] 2026-12-14 · [原失败集复验](#integration-blockers) 140/140 通过，含 PostgreSQL 与后台任务并发用例。
  - [x] 2026-12-14 · 两个合成账号从 PC 登录页进入，通过凭据校验、会话建立、隔离和退出重启后的结果回查。
  - [x] 2026-12-14 · 此前版本 `208808ff` 在新临时 PostgreSQL 上通过 `make it`，两个曾失败的包均无失败。见[集成检查与修复记录](#integration-blockers)。
  - [x] 2026-12-14 · [本轮验证](#release-verification) 已补桌面、同步、通知、Host、项目等非 Bot 回归及三份独立安装联调。
  - [x] 2026-12-15 · `140f3b18` 在全新临时库完成 [48 个包的集成复验](#release-verification)，包括两项权限回归与 Worker 并发用例。
  - [ ] 尚需物理跨设备、多屏、隔离测试 Host、外部 OpenSandbox 与上列未完成项联合复验。
  - 汇总 P1–P8 的设计差异、实机证据与未通过项。复验登录、项目、云电脑、手动同步、路由回退、通知和旧执行链阻断。服务端 lint、race、生成检查及集成测试的环境阻塞单独记录。
  - 验收时在真实 `morde-pc` 与支撑它的服务端合成环境走 PC 范围内流程：两个用户隔离、两个 Bot 与多个会话、对话/任务分轨、委派/审批/停止、模型与资源权限状态。核对 PC 页面与设计稿布局、窄窗/桌面窗口、任务筛选及刘海入口；普通问答不依赖云电脑，未授权工具保持关闭。运行受影响的 Go/PC 检查及 `server/AGENTS.md` 要求的 lint、race、generate、隔离 PostgreSQL 集成检查；不得把本机替身结果说成真实服务通过。iOS/其他客户端不纳入本轮。

<a id="evidence"></a>

## 历次实施与验证记录

以下为历史快照，保留原始范围、接口判断、测试数和环境限制，供追溯使用。旧记录中的 iOS 依赖、四端验收、未知归入结束、通配代理、旧页面与历史通过结论均以本文前半部分的复核为准。未补本轮证据前不得据此销项。

<a id="log-overview"></a>

<details>
<summary>旧版总览与阶段进展</summary>

**2026-12-13 复核：**新增[全项目架构重设计草案](Morde2-全项目架构重设计.md)。此前隔离 PostgreSQL 复现的 Bot 模型 401 已修复，真实 OpenMausBot + Morde + 全新 PostgreSQL + 本地合成模型基本链路和账本并发回归通过；长任务、续权、排队、自适应额度和完整撤权语义仍未完成，T09 不勾选。当前执行范围按用户最新确认限定为 PC（`morde-pc`）及支撑它的服务端；iOS/其他客户端本轮不改、不验。PC 跨 Bot 任务页和原生刘海提醒此前通过了部分真实 Electron 合成数据验收，但用户最新指出当前实际对话页与设计稿有明显结构差异，因此设计稿符合度需整改并复验，不能沿用此前的数据流程验收替代视觉/交互验收。以下早期记录保留当时的验证范围，较新的问题和证据见各任务及文末问题记录。

**2026-12-14 更新：**PC 审批提交未知状态已新增同源本机 IndexedDB 锁，避免页面卸载/重开后再次提交；仍需实际 Electron 复验，并且这不替代服务端或跨设备的幂等与对账。项目[README](../README.md)已同步最新 PC 信息架构、对话/任务分轨、两类任务状态、刘海入口和 OpenMausBot 责任边界。

**本轮计划恢复复验（2026-12-14）：**OpenMausBot 隔离子进程在磁盘中已有计划/运行数据的情况下重启后，一次性到期计划、周期 cron catch-up、排队运行、启动计划和等待中的委派均恢复；五分钟错过的每分钟 cron 按策略记为 missed，只恢复一个可运行 occurrence。`pnpm exec vitest run server/routines-startup.test.ts` 通过（1/1）。这证明 runtime 调度恢复，不等于 Morde-PC 管理计划的服务端/runtime 端到端联调、未知回执/断线对账和通知去重/推送验收。

**本轮安全和回归补充：**受管 runtime 暂只装载 Morde 模型网关 driver，避免其他 provider 绕过模型计费；同时禁止继承无关 provider 的默认模型。OpenMausBot 配置和模型驱动测试 332/332、本地真实子进程受管/非受管测试 2/2 通过。服务端停止操作已修复上游 message UUID 与 sendId 不同导致的错误拒绝，真实隔离上游验证错误 ID 被拒、正确 ID 能停止且本地合成模型收到取消。2026-12-14 已把 PC 停止入口改为按 runtime guarded snapshot 的活动 Morde 请求投影，Bot 后续活动节点不再隐藏入口；iOS 仍待后续单独修复/验收。以上均不代表 T09、T10 或整体交付已完成。

来源：[Morde2 客户端对接 OpenMausBot 后端设计](Morde2客户端对接OpenMausBot后端设计.md)；用户已要求按本清单开始实施。状态：**实施中（T01–T04 服务端主体已有本地实现；T05 PC 主流程和 T07 审批/追问/停止通过真实 Electron 合成 UI 验收；T06 iOS 主体及模拟器构建通过；T07a 原生刘海面板已在真实 Electron 验证安全区定位、两 Bot 计数、列表点击和精确深链；真断网/跨端处理、多屏及辅助功能场景仍待验收；T08 owner-scoped 全账号任务投影、PC 独立任务页与对话任务侧栏通过真实 Electron 合成 UI 验收，`/bot-tasks` 缓存白名单问题已修复并完成关联对话深链点击复验，完整委派执行/恢复仍待验收；T11 计划只读摘要已接入服务端、Portal 和 iOS，服务端/runtime/Portal/iOS 已有启用/暂停切片并通过定向测试与构建；PC 创建、手动触发及持久请求回执已接入服务端/runtime/Portal，并通过 runtime 子进程 HTTP、Go adapter race 与 Portal 组件定向验证；OpenMausBot runtime 周期计划重启恢复已通过隔离 E2E；计划页面创建/暂停/启用/手动运行及任务页投影已通过真实 Electron 合成 API 验收；Morde-PC 管理计划的服务端/runtime 端到端联调、未知回执/断线对账、通知 runtime 恢复及推送仍待验收（持久 outbox 去重与 PC 通知标签已本地验证）；T12 后端只读设置摘要与 Portal UI 已实现，并在真实 Electron 合成 UI 读到模型、技能和 Memory 容量；T13 Portal 与 iOS 项目 Bot 动作已按 capability fail-closed，项目隔离 API 仍缺；T14 transcript 消息字段已改为 allowlist，附件发送/查看仍未实现；T15 公开通配代理、旧 Bot 对话写入口及上游 UI 打包入口已清理，Mac arm64 目录包/DMG 内容扫描通过，DMG 未签名/公证。T09 OpenAI-compatible Morde 模型网关、逐次模型 capability、owner-scoped 文本模型目录和调用幂等键已有本地实现，并通过实际本地 OpenMausBot 子进程调用 Morde 合成模型 API 的闭环验证；T10 资源策略 API/per-send 凭据与只读资源工具 POST broker 已接入；OpenMausBot runtime 已注入 file_read/file_list/file_find，读取指定 Host/Workspace 最新已应用快照并复验授权、Host fence、Workspace binding/revision；授权撤销会同事务撤销资源执行 session 并推进租约；资源操作准入、派发、终态与检查点推进已加入同事务元数据审计；写入/终端/UI 的 Host admission、在途 Host 操作取消/排空、Host 侧拒绝审计和 OpenMausBot 进程/原生工具 OS 隔离仍未完成；有效 per-send 凭据下的资源授权拒绝审计已接入（无效凭据不归因）；权限已明确为读取、写入、终端、界面操作四类，Bot 默认无权且仅访问用户选定的 Host/Workspace。项目级预算、未知模型调用结果的持久恢复、真实外部模型联调、异常恢复、跨端和完整平台验收仍待完成；当前分支全量 `make test race cover` 与 `make lint` 未通过，见 T11 验证记录）**。未满足各任务完整验收条件的条目保持未勾选。

</details>

<a id="log-t01"></a>

<details>
<summary>T01 新项目启动与数据边界</summary>

T01（待验证）建立新项目运行边界并修正项目约定

- 修改：`AGENTS.md`、`scripts/start-openmausbot.mjs`、`server/cmd/portal/` 和对应新项目配置/使用说明。将旧“DSH 是唯一 Runtime”和旧的外发口径改为本项目已确认要求；保证默认使用新目录、新客户端身份与新配置，不继承旧 HOME、数据库或凭据。服务端 Bot 运行独立于客户端生命周期。
- 验收：在独立临时目录及新测试库启动、停止和重启；核对只生成新数据，关闭客户端不自动停止已受理工作；未配置的能力明确不可用。测试不读取或清理旧数据。
- 本轮验证（2026-12-13）：启动器 Node 语法及目录/端口拒绝路径检查通过；在 `.local/morde2-test/T01/` 新目录实启 OpenMausBot，健康接口返回 200，确认监听仅在 `127.0.0.1`，HOME 与 Bot 数据目录权限为 `0700`；停止后端口释放，复用同一新目录重启仍健康，生成数据仅位于该目录。Portal/PostgreSQL 组合验收和客户端任务持续性尚未完成。隔离 PostgreSQL 16.15 后续已成功执行当前迁移并通过 OpenMausBot 映射/消息存储集成及 race 测试（见 T03/T04）；这修正了此前因源码编译错误而未能验证的状态，但不等同于真实 Portal 账号部署验收。
- 启动边界回归（2026-12-14）：`make test-bot-launcher` 7/7 通过，覆盖新实例状态/目录配对、复制身份与错配拒绝、环境隔离及 PC/Bot 启动目标独立；`node --check` 与 `make -n pc bot` 通过。真实 Portal manager 组合、关闭 PC 后任务持续及重启验收仍未完成，T01 不勾选。

</details>

<a id="log-t02"></a>

<details>
<summary>T02 用户实例与受控连接</summary>

T02（代码已落地，待 Portal/账号集成验收；依赖 T01 运行边界代码已落地）实现按用户隔离的 Bot 实例及受控连接

- 修改：`server/internal/app/`、`server/internal/gateway/`、`server/cmd/portal/`、`scripts/start-openmausbot.mjs` 及必要的运行配置。一个用户实例可承载多个 Bot；隔离实例进程、数据、凭据与网络，以受限服务桥访问上游；不把回环端口视为隔离。当前 `api/openmausbot.go` 的通配反向代理须改为符合 `server/AGENTS.md` 分层的受限实现。
- 验收：两个合成用户并发创建实例和 Bot，账号 A、未授权本机进程及其他实例不能读取或操作 B；撤权后新请求和既有事件流均失效。隔离能力不可用时拒绝开放，不退回共享本机端口。
- 本轮设计核验（2026-12-13）：OpenMausBot 默认信任回环；`OMB_LOOPBACK_TRUST=service` 仍允许部分跨 Bot 列表/消息/任务路由，不能用作租户隔离。正在增加逐实例 bridge capability 和 Morde 侧按用户授权；同一 OS 账号的恶意进程仍拥有更高本机权限，当前仅按无 capability 的本机进程必须被拒绝来验收，相关系统级边界会在最终记录说明。
- 本轮进展（2026-12-13）：上游新增 `X-Morde-OpenMausBot-Capability` 本地 bridge 身份与 API-only gate；Gateway 新增注入 capability、去除客户端凭据的代理实现，API 不再持有 `httputil.ReverseProxy`。上游认证测试 78 项、Go API/Gateway 定向测试、Go build、上游 TypeScript server typecheck 和 oxlint 通过。用仅本机测试 token 实启隔离实例：无 capability 的 Bot 列表、无 capability 的配对入口及带浏览器 `Sec-Fetch` 的请求均返回 403；带 capability 的 Bot 列表返回 200；停止后监听端口释放。按 Morde 用户启动隔离进程、数据目录及 Portal 路由到对应实例仍在实施，T02 未完成。
- 本轮实现与验证（2026-12-13）：Portal 按已认证用户 ID 选择/启动独立 OpenMausBot 运行时；实例使用散列用户目录、独立进程与 HOME/数据、私有 capability、独立回环端口及持久端口锁；启动环境采用 allowlist，运行时不可用时拒绝请求，Portal 重启后可复用原进程。API 定向测试确认 A/B 身份路由到各自 handler，未配置实例返回 503；会话和客户端凭据撤销后，已有运行时事件请求会取消。真实 OpenMausBot 双实例 E2E 通过：两个合成用户获得不同端口与 capability；未带 capability/携带对方 capability 均为 403，自有 capability 为 200；重建 Portal 管理器后实例状态仍可用。认证、隔离和 Go API/Gateway race 测试、Go build、TypeScript typecheck、oxlint 均通过。隔离 PostgreSQL 16.15 上当前迁移和 OpenMausBot 存储集成/race 测试通过。T02 暂不勾选：新数据库和真实 Morde 登录账号下的完整 Portal 集成、实际多 Bot 账号流程仍待验收；同 OS 用户恶意进程仍可触达本机文件/进程，不宣称为系统级隔离。
- 同 UID 隔离审计（2026-12-14）：现有实例目录 `0700`、状态文件 `0600` 及进程环境变量只能隔离不同 OS 用户，不能阻止同一 OS UID 的本机进程读取实例状态或进程环境中的 bridge capability，再直接调用对应 Bot API。无 capability 请求返回 403 的测试不覆盖此攻击面。引入独立 OS 用户/沙箱及同 UID 攻击验证前，Morde 的敏感资源工具必须保持 fail-closed；T02 保持未勾选。

</details>

<a id="log-t03"></a>

<details>
<summary>T03 多 Bot 与多会话映射</summary>

T03（后端主体已实现，待 Portal/账号验收，依赖 T02）实现 Bot 与多会话业务接口

- 修改：`server/internal/api/`、`server/internal/app/`、`server/internal/store/postgres/`、`server/migrations/`、`server/openapi/portal.yaml` 和 PC API 类型。实现用户/实例/Bot/会话映射及上表 Bot、会话接口；上游执行状态保持单一事实源。
- 验收：一个新用户创建两个 Bot，每个 Bot 新建两个会话；列表、修改和删除只作用于指定对象；跨用户和错误 Bot/会话组合被拒绝；新库初始化与并发创建经 PostgreSQL 集成检查。
- 本轮实现与验证（2026-12-13）：已增加 Morde Bot/会话映射、owner-scoped API、幂等创建/更新/删除及 OpenAPI 类型。隔离 PostgreSQL 16.15 上执行 Goose 全量迁移和 OpenMausBot 映射/服务集成测试及对应 race 测试通过；Go API 定向与 race 测试、Portal Go build、API 类型生成和 TypeScript typecheck 通过。未在真实 Portal 登录会话中创建两个 Bot、四个会话并跨账号验收，因此保持未勾选。
- 全项目审计与缺陷修复（2026-12-13）：Bot 删除改为 expected-state CAS；并发创建/删除不会复活墓碑，删除确认未知时保留 `deleting` 供后续 API 重试；列表在 500 条限制前过滤墓碑。配置更新新增持久待对账目标与版本，Get/List/Patch 可恢复单边失败和并发修改，无法解释的第三种状态关闭失败。PostgreSQL 全迁移链（含 00362）及定向集成/race、app 全包/race、`go vet`、gofmt 与 diff 检查通过，临时合成 PG 已停止清理。
- Gateway 404 收敛修复（2026-12-13）：只把上游 Bot GET 的确定 HTTP 404 映射到稳定 `CodeNotFound`；超时、5xx、解析失败保持未知。App 收到确定 404 后先 CAS 到 `deleting`，幂等 DELETE 确认后才标为 `deleted`；失败保留可重试状态。Gateway/app 定向测试与 race、`go vet ./internal/app ./internal/gateway`、`gofmt -d` 通过。
- Bot 列表分页修复（2026-12-13）：新增 `GET /api/bots?limit=100&cursor=...` owner-scoped keyset 分页，按 `created_at DESC, bot_id DESC` 稳定排序并在 `LIMIT` 前过滤 `deleting/deleted`；PC API 层自动顺序读取所有页，检测重复项/游标并失败关闭。临时 PostgreSQL 16.15 的 race 集成覆盖 503 个同时间戳 active/creating Bot、状态变化、墓碑、跨 owner/错误游标和末页；Portal API 单测 9/9、typecheck、Go app/API/Postgres 定向编译及相应集成通过。普通全量 Portal 类型检查在加入 `openmausbot` 审计枚举映射后通过。
- T03 仍不勾选：尚未用真实 Portal 登录账号验收两个 Bot、四个会话与跨账号访问；实例异常状态没有后台恢复 worker，仍依赖后续 API 对账。客户端当前聚合全量 Bot，列表总体加载耗时和内存随 Bot 数量增长。

</details>

<a id="log-t04"></a>

<details>
<summary>T04 发送、事件和断线恢复</summary>

T04（进行中：PC outbox、持久排队及队列满/幂等冲突错误合同已实现；待真实上游断线/重启验收，依赖 T03）接通消息、事件和断线恢复

- 修改：服务端消息受理、上游客户端与事件适配器、`server/openapi/portal.yaml`、`web/portal/src/app/openmausbot-message-outbox.ts` 和 iOS Keychain outbox。建立可恢复的消息受理和 `sendId` 映射；事件展示与权威状态对账，不重新实现 Bot 决策循环。
- 验收：本地上游实例和模型替身中，两个 Bot 的消息不串线；在受理前后、上游接收后分别断线/重启并用原 ID 恢复，不重复产生消息或误报完成；上游不可用、冲突与状态未知可见。
- 本轮实现与验证（2026-12-13）：已新增消息投递持久记录、请求/客户端 ID 冲突检测、稳定 `sendId`、accepted/queued/unknown/rejected 状态、按线程消息分页和仅含提示的 SSE；无上游完整回执时不自动重发，客户端可用原 ID 重试并通过 transcript 对账。App 用例分别模拟上游接收前连接失败，以及上游已保存消息但回执丢失；稳定 ID 重试在具备上游去重的替身中只保留一条消息。SSE gap/EOF/游标不可续时标记 resync，客户端须回读历史；PC IndexedDB 与 iOS Keychain outbox 现已接入并沿用原消息标识。上游 `sendId` 只有在 transcript 或持久队列保存后才可跨重启去重，不能承诺端到端 exactly-once。`go test -race ./internal/app ./internal/api ./internal/gateway -run '^TestOpenMausBot' -count=1`、隔离 PostgreSQL 16.15 上 `go test -race ./internal/store/postgres -run '^TestOpenMausBot' -count=1`、Go build、OpenAPI 类型生成和 TypeScript typecheck 均通过。尚未完成真实本地 OpenMausBot+模型替身经 Morde 业务 API 的分阶段断线/重启验收，故保持未勾选。
- 全项目审计（2026-12-13，源码分析）：当时发现消息页读取整个会话投递记录、超长正文无提示丢失、忙碌 Bot 后续消息被拒绝。前两项分别由有界消息页查询和 `text_truncated` 标记修复；忙碌排队已补持久状态机，见下。
- 持久排队与恢复补全（2026-12-13）：Portal 启动/关闭生命周期纳入单一 Morde dispatcher；按会话顺序领取、90 秒 lease、发送前 `Begin` 栅栏，Bot 忙碌时先撤销旧模型 capability，再原子回到 pending 并保持原客户端 ID/sendId；只有被领取的新 lease 能签发 capability。未知结果只查询上游 transcript，不能盲目重发；OpenMausBot 自己已接收的 queue receipt 继续由上游处理。每会话最多 200 条未结束投递，超限返回冲突；消息页最多合并 200 个 transcript receipt 与 200 条 active outbox 摘要（不带正文），transcript 为空仍能恢复 PC 本地 outbox 状态。迁移新增 dispatch 状态、lease、忙碌回执及 capability 约束。修复了并发重放把新鲜 `sending` 误标 `unknown` 的逻辑，并把 PC 本地 stale timer 改为基于本次 `sendingAt` 而非原始草稿创建时间；旧格式发送中记录仍保守回到 `unknown`。
- 本轮验证（2026-12-13）：隔离 PostgreSQL 16.15 全迁移后，`go test -race ./internal/store/postgres -run '^TestPostgresOpenMausBot' -count=1` 通过；覆盖 queue claim/lease/capability、Busy 后轮换、未知只对账、并发同一消息只 dispatch 一次、active outbox 200 上限及 transcript 为空的状态恢复。完整 OpenMausBot 命名范围的 App/API/Gateway race 测试通过；Portal `generate:api`、`typecheck` 通过，API 与 BotAssistant 组件测试 62/62 通过。仍未完成真实 OpenMausBot 进程经 Morde Portal API 的断线/重启与忙碌恢复验收，故 T04 不勾选。
- 本轮错误合同修复与验证（2026-12-14）：队列容量拒绝返回 HTTP 409 `queue_full`；重复使用 client message ID、幂等键或不同内容，以及两个身份指向不同投递记录时，PostgreSQL 存储返回 HTTP 409 `idempotency_conflict`，与普通会话状态 `conflict` 区分。OpenAPI 已包含两个错误码；PC 对 `queue_full` 明确提示未受理并允许沿原身份手动重试，其他确定 4xx 保持终止。API 路由与错误映射 race 定向测试通过。`go test -race ./internal/store/postgres -run '^TestOpenMausBotMessage' -count=1` 在临时 PostgreSQL 16.15（仅 Unix socket、测试后清理）通过，覆盖身份/内容冲突、并发幂等、队列上限和状态不回退。测试同时纠正了两条过期断言：队列上限应断言 `queue_full`；已确认接受的消息遇到后续拒绝不能回退。T04 仍未完成：需在本地真实 OpenMausBot 与合成模型替身中，经 Morde API 验证断线/重启恢复。
- 实际 runtime/API 重启恢复修复与验收（2026-12-14）：通过 Morde HTTP API 发送后，测试 transport 在真实 OpenMausBot 子进程已接受并开始调用本地合成模型后丢弃 `202` 回执；再重建 runtime manager 和 Morde API 服务，使用临时 PostgreSQL 中的持久投递映射及同一上游数据目录恢复。复现并修复 transcript 对账缺陷：有界投递摘要不含正文，应用层现在把 transcript 消息正文作为候选证据交由 PostgreSQL 在条件更新中与持久化正文精确比对；正文不符保持 unknown，匹配后才标记 accepted。重启后 transcript 仅有一条用户消息与一条 Bot 回复，原幂等身份重放返回 accepted 且模型账本仍为一条。`MORDE_OPENMAUSBOT_REAL_DB_E2E=1` 下临时 PostgreSQL 16.15 + 本地合成模型的 `go test -race ./internal/gateway -run '^TestManagedOpenMausBotMessageAPIRecoversAfterRuntimeRestart$' -count=1 -v` 通过。仍缺受理前断线、队列/并发 Bot 及实际 PC 窗口恢复验收，T04 不勾选。
- PC 本地发信箱故障保护（2026-12-14）：修复 IndexedDB 读取失败被当作空队列、以及保存“发送中”状态失败后重试入口产生未处理异常的问题。读取失败时就地说明待确认消息暂不可见，并暂停发送及原消息重试；写状态失败时明确本次未发起网络请求、消息仍保留。草稿保留；重读只恢复本地队列展示，不自动重发。回归覆盖点击和 Enter 发送被拦截、未知消息与原 ID 保留及存储恢复后手动重试。`BotAssistant.test.tsx` 44/44、Portal typecheck、ESLint、`build:pc` 通过。隔离 `morde-pc` 本轮停留在登录页，未注入模拟登录或运行完整服务，尚未做桌面端恢复验收；T04/T05 继续不勾选。

</details>

<a id="log-t05"></a>

<details>
<summary>T05 对话与桌面导航对齐</summary>

T05（进行中：多 Bot/会话及消息主流程已通过本机合成服务验收；对话/任务分轨已通过真实 Electron 合成 UI 验收；断线恢复和完整边界验收待补，依赖 T03、T04）恢复并改造 Morde PC 对话界面

- 本轮设计稿核对与修复（2026-12-13）：对比批准的 PC HTML 与真实 Electron，在 1120 CSS px 窗口发现任务侧栏默认打开门槛 1160px 高于设计稿 980px 响应断点，导致能容纳三栏的窗口仍隐藏任务区。将默认门槛对齐到 980px；宽度不超过 1250px 时采用 210px 会话栏、330px 对话最小宽度、285px 任务栏。重新构建后实际 1120×760 Electron 显示三栏，任务动态与对话分开。当前隔离运行配置中的本机 API 不可达，Bot/任务列表显示读取错误；任务行数据另以合成组件测试验证运行中置顶、仅“运行中/已结束”两组。验证：BotAssistant 定向测试 62/62、Portal typecheck、`make pc` 构建启动及代码差异检查通过。T05 仍未勾选，断线恢复与完整链路仍待验收。
- 本轮长历史分页修复（2026-12-13）：更早消息按钮改为依据无限查询的 `hasNextPage`，最终页加载后隐藏；分页失败时保留已读消息和重试入口，不展示整会话初次读取失败状态。加载旧页时记录阅读位置并按新增内容高度恢复；仅会话切换或用户仍在底部时自动滚动。合成分页测试验证 380px 内容插入后 `scrollTop` 从 100 保持语义位置至 480、最终页按钮消失，并覆盖旧页请求失败及重试。BotAssistant 定向测试 64/64、Portal typecheck 通过。
- 审批未知状态恢复修复（2026-12-14）：审批/追问发送前按当前 origin、Morde 用户、Bot、会话和请求 ID 在 IndexedDB 原子占位；记录只保存对象身份、状态和时间，不保存追问正文。提交回执未知、网络异常或组件卸载后，恢复为锁定状态；服务端仍为 pending 时仅允许重新核对，不恢复审批按钮；只有服务端读取到 settled/read_only 后清除锁。IndexedDB 不可用或读写失败时 fail-closed；不同账号、请求互不串锁。已加原子竞争、账号/请求隔离、本地存储故障、页面卸载/重挂载及 settled 解锁测试。Portal 定向 68/68、typecheck 和 `git diff --check` 通过。尚未在真实 Electron 两窗口/重启或跨设备复验；不同设备的服务端幂等状态仍待解决。
- 设计纠正（2026-12-13）：对话与任务为两轨，消息正文不再嵌入任务进度、委派状态或任务结果卡；关联和待处理入口放在任务详情或待处理页。已更新 PC 设计稿，并在实际客户端验收消息区不再显示任务动态。
- 修改：`web/portal/src/App.tsx`、`routes/BotAssistant.tsx`、`components/PortalLayout.tsx`、相关 API、客户端 outbox 与样式；沿用 Morde shell 和非 Bot 页面，增加 Bot 选择/创建/设置和多会话，不嵌入上游工作台。后续从 PC 构建产物清除不再使用的上游页面。
- 验收：启动实际 `morde-pc`，创建并切换两个 Bot、各发消息、切换多个会话；界面为 Morde 风格，无上游 iframe、上游前端页面或独立普通用户 Web 入口。发送失败、断线、恢复和无障碍状态可辨认。
- 本轮进展（2026-12-13）：`/assistant` 已切至 Morde 原生 `BotAssistant` 路由，`make pc` 构建并启动真实 Electron `morde-pc`，使用隔离 `MORDE_TEST_USER_DATA` 与仅监听 `127.0.0.1` 的合成服务登录；在界面创建新 Bot、切换 Alpha/Beta、为 Beta 创建第二会话，并在两个 Bot 和新会话分别发送/读取合成回执。T07 合成卡片中又实际点击 Alpha 的普通 Allow 审批、提交 Beta 的文本追问并触发活动消息停止；界面显示审批结束、追问答复和“已请求停止，正在等待上游状态确认”。未检查上游页面构建产物是否完全移除，亦未走发送失败、断网恢复和完整无障碍流程，真实 Portal/账号/上游仍未验收，故不勾选。
- 本轮审计修复（2026-12-13）：草稿按账号/服务、Bot 和会话隔离；异步保存时保留后续输入，首次保存期间同一草稿不能重复受理；账号或 Bot 切换时先恢复经过列表校验的选择，不再用初始空状态覆盖本地选择。移除无证据的全账号 `sending → unknown` 改写，投递状态更新与已送达清理按 Bot/会话/客户端消息 ID 限定；发送前在本地事务里核对待发记录仍存在且内容、幂等键和状态匹配。两份真实 React 组件合成测试 49/49、Portal TypeScript 和定向 ESLint 通过。隔离真实 `morde-pc` 窗口因 DevTools 连接超时未能完成本轮 UI 复验；草稿不承诺跨应用重启保存，跨窗口 cookie 突然切换仍需服务端绑定身份。
- 本轮对话/任务分轨验收（2026-12-13）：真实 `morde-pc` 使用 loopback 合成账号打开 `/assistant` 与 `/bot-tasks`；任务动态仅在独立任务页/任务侧栏，普通对话消息列表不显示 activity 事件。任务详情的关联对话链接在 React 组件测试中验证 query 参数可选中对应 Bot/会话；本轮真实桌面点击链接后进入通用可恢复错误页，替身未覆盖完整助手页面依赖，无法据此判定产品跳转通过，需用完整接口替身复验。T05 仍因发送失败、断网恢复和完整无障碍流程未验收而不勾选。
- 本轮发送中恢复修复（2026-12-13）：本地 `sending` 计时从消息创建时间改为本次尝试的 `sendingAt`，避免几分钟前创建的旧草稿一重试就立刻变成未知；过期的新记录及旧版无 `sendingAt` 记录仍保守进入“结果待核对”。定向 BotAssistant 测试 53/53、Portal typecheck 通过。真实桌面断网/恢复链路仍未验收。
- 设计稿符合度复核与修正（2026-12-13）：用户提供的实际 PC 截图对应旧布局；修正后真实 `morde-pc` 已呈现 Morde 导航、会话/Bot 侧栏、独立聊天区和可选工作区。修复本机合成夹具 `next_cursor` 后，隔离账号可读到 Alpha/Beta 与各自会话。工作区默认收起；1120px 桌面主动打开时与聊天并排、不加遮罩；不超过 980px 才使用抽屉，避免桌面内容被遮灰。聊天消息区不显示任务进度卡，任务页单独按“运行中/已结束”分组、运行中优先；在真实 Electron 中切换 Bot、筛选 Beta、检查两组列表，并点击关联对话返回正确会话。`make pc` 重建启动通过，`BotAssistant.test.tsx` 27/27 通过。构建有既存 Portal chunk >500 kB 提示；本次使用本机 loopback 合成数据，不代表真实后端验收。T05 仍因断网恢复和完整无障碍流程未验收而不勾选。

</details>

<a id="log-t06"></a>

<details>
<summary>T06 iOS 原生多 Bot</summary>

T06（本轮延期：用户明确限定只开发 PC；既有 iOS 实现与验证记录保留，不在本轮修改或验收；依赖 T03、T04）接通 Morde iOS 原生多 Bot

- 修改：`clients/mobile/android/src/ios/Morde/MordeApp.swift` 及相关原生组件、`Localizable.xcstrings`。沿用 Morde 导航和交互，通过 Morde 业务接口选择/创建 Bot 和多个会话；保留账号隔离的本地待发送记录，去掉对上游通配接口的客户端依赖。
- 验收：iOS 模拟器或实机可切换两个 Bot 和各自会话；同账号在 PC/iOS 看见同一消息与状态，重启重试不重复发送；所有新增文案覆盖现有语言。未实测设备时记录为待验证。
- 本轮实现与验证（2026-12-13）：iOS Bot/会话、消息读取/发送使用 Morde 业务 API；Keychain outbox 按账号作用域隔离，并在重试时沿用原 `client_message_id` 与 `Idempotency-Key`。T07 请求详情、普通审批/追问答复、停止与状态对账已接入；未知/特殊类型只读。定向 `swift test --filter MordeOpenMausBotContractTests` 5/5 通过，iPhone Simulator 构建 `BUILD SUCCEEDED`，本地化 JSON 与 diff 检查通过。真实账号、模拟器 UI/实机和 PC/iOS 同会话接续未验收，因此不勾选。
- 本轮会话和 Keychain 安全修复（2026-12-13）：切换会话立即隔离消息、审批和草稿，异步回包校验账号、Bot、会话及请求代次；待发送记录只在原目标展示，目标缺失不回退首个会话。Bot 专用 Keychain 读取区分无记录与读取失败，失败时阻止发送/审批并提示重试；新增记录只用 `SecItemAdd`，不先删除旧项。最新源码的隔离 iOS Simulator Debug 构建、待发送故障与原目标恢复 UI 1/1、审批隔离/旧键保留 UI 2/2 和 Bot 合同测试 14/14 通过；先前相同生产逻辑的构建中，账号切换迟到回包、审批读取失败和真实 Keychain 16 路并发新增 3/3 通过（DEBUG 故障注入细节随后调整）。均使用合成账号与本地 URLProtocol，未验证真实后端、Release 或真机。
- 剩余限制：Keychain 清除仍是读取后删除，跨进程竞争和删除状态反馈未解决；旧审批键无 Bot 身份，ID 碰撞可能保守误锁；每账号当前只有一条待发送记录，原目标永久消失时缺少独立处理入口。历史分页、创建操作丢回执的幂等恢复仍未完成。

</details>

<a id="log-t07"></a>

<details>
<summary>T07 待处理、审批、追问与停止</summary>

T07（实现与定向验证已完成；PC 停止入口已按 runtime 权威状态修复；待 PC 真实运行验收；依赖 T04–T05）接通待处理、审批、追问和停止

- 修改：服务端请求映射与鉴权、Morde PC `BotAssistant` 请求卡/对话数据层。保留普通审批/追问所需的有界展示字段、选项及所属 Bot/会话；未知或不支持的特殊卡片只读显示，未经验证不得暴露额外上游字段。iOS 和其他端不在当前阶段修改范围。
- 验收：PC 的批准、拒绝和文本答复仅作用于指定请求；重复点击、过期、目标变化、撤权、断线导致结果未知时不误批、不重复执行。跨端同一请求由后续阶段另行验收。
- 本轮实现与定向验证（2026-12-13）：服务端新增按 Bot/会话绑定的请求详情、permission/question 答复及活动消息停止 API；动作依据上游最新快照并拒绝过期或目标变化，结果未知时不盲目重放。options 消息投影仅输出有界白名单字段；未知/特殊卡只读，机密和未知字段不泄漏。PC 请求卡只有 pending 普通审批/追问可操作，操作后重读状态；停止入口现在按 runtime guarded snapshot 投影活动请求，不再仅绑定 active leaf。iOS 同步接入详情/答复/停止和结果对账；只允许 Allow/Deny 普通审批，覆盖 9 种语言。`go test -race ./internal/app ./internal/api ./internal/gateway -run '^TestOpenMausBot' -count=1`、PC `BotAssistant` 测试 10/10、Portal typecheck、iOS 定向 Swift 测试 5/5、iPhone Simulator 构建均通过。实际 Electron `morde-pc` 在隔离合成服务中点击 Allow、提交追问并停止活动消息，三种交互均有对应状态回显；合成回执不是 OpenMausBot 真执行结果。真实上游、iOS 实际卡片 UI、跨端同请求和撤权/断线联调待验收，故不勾选。
- PC 停止入口状态脱节修复（2026-12-14）：runtime 仅在最新消息页通过 guarded request snapshot 且阶段仍为 `working`/`waiting` 时返回 Morde 派生 `sendId`；Go gateway 校验该 ID，应用层只通过当前用户、Bot、会话作用域内的持久 delivery 映射为 `active_client_message_id`。PC 消息行停止按钮不再依赖 Bot 消息是否为 active leaf；原始请求被长活动记录分页挤出时在标题操作区提供唯一停止入口。settled/未知请求无活动 ID，旧页和 around 查询不返回活动 ID。验证：runtime 路由 33/33、runtime server typecheck、Go app/gateway/API 定向消息测试及 race 检查通过；Portal 对话/草稿测试 72/72、Portal typecheck、改动 TSX lint、`build:pc` 通过。构建仍报告既有 1.06 MB 主 bundle 超过 500 KB 提示。当前本机 Electron API 不可达，未能在真实窗口执行停止交互；本轮按用户范围未改 iOS。T07 继续保持未勾选。
- 历史请求查找修复（2026-12-13）：请求详情按 OpenMausBot 最新消息页逐页向前查找，最多 25 页、每页最多 200 条；游标采用当前页第一条最旧消息，符合上游 `before` 的排他语义。命中旧请求可正常打开；达到上限仍有未读历史或分页不前进时返回 503“暂无法核实”，只在完整历史确认后返回 404。OpenAPI 已说明上限。新增完整 200 条页的游标回归；验证 `go test -race ./internal/app -run '^TestOpenMausBot(GetRequest|RequestResponse|RequestProjection)' -count=1` 通过，覆盖跨页命中、扫描未完成及完整历史中确实不存在；测试使用本地合成消息。

</details>

<a id="log-t07a"></a>

<details>
<summary>T07a macOS 刘海提醒</summary>

T07a（PC 数据/交互实现通过；原生刘海面板及本机真实 Electron 点击链路已验证；真断网/多屏/辅助功能矩阵待验收；依赖 T07）macOS 刘海待处理提醒

- 实现：沿用 `clients/desktop/harness/desktop/src/morde-main.ts` 的 PC 外壳和已有菜单栏入口；主窗口最小化或隐藏、应用仍运行时，在有刘海的 Mac 刘海左侧可见区域展示单个 Morde 图标，并以角标显示需要处理的数量，点击展开列表，点击具体事项恢复主窗口并定位到该事项。数量为零时保留图标、不显示数字；数量过大时可显示 `99+`。设置中允许关闭提醒；无刘海或悬浮入口不可用时保留菜单栏备选。刘海硬件覆盖区不可显示内容，实际位置必须遵守 macOS 屏幕安全区域。
- 数据与状态：由受身份和权限约束的 Morde 业务接口汇总当前账号所有 Bot 中尚需处理的事项，包含审批、追问和其他需要决策的事项；按真实事项去重，不计入普通通知、已处理或已过期事项。若现有接口无法完成全账号汇总，先补受权服务端投影，不由 PC 直连上游管理接口。点击后重读并核对所属账号、Bot、会话和请求的当前状态；已在其他端处理、过期或失权时清楚提示，不自动执行审批。
- 生命周期与异常：收起主窗口不停止 PC 提醒或已受理的服务端任务；真正退出 PC 应用后停止显示，但不取消服务端任务。断线用异常状态代替不可信数量，恢复后重读；切换账号、锁屏、授权失效或退出时清理/隐藏此前账号的敏感内容。监听显示器变化，在无刘海、外接屏、菜单栏/全屏和浅深色环境中保持可用或降级。
- 验收：用隔离合成账号和本地服务运行真实 `morde-pc`；在带刘海的 macOS 真机验证收起、两 Bot 待办数量、弹出列表、进入指定事项、处理后数量变化、零待办、断线恢复、跨端先处理、切账号、退出和任务持续运行；另验多屏/无刘海回退、全屏、键盘与 VoiceOver。真实硬件或场景未测时不得勾选或声称实现。设计参考为 [PC HTML 设计稿](Morde2-PC端功能设计稿.html)及[产品评审](Morde2-PC产品设计评审.md)；本机真实 Electron 的安全区定位、两 Bot 计数、原生图标点击与精确深链已通过合成数据验收，完整异常与辅助功能场景仍待验证。
- 本轮实现与定向验证（2026-12-13）：新增 owner-scoped `GET /api/bot-requests` 待处理请求投影，并由 PC 以当前 Morde 身份读取；返回仅含权限/追问所需的有限字段，点击后打开 `bot/conversation/request` 精确深链，由 Assistant 重新读取请求状态。macOS 内建屏幕使用原生辅助程序读安全区，主窗口隐藏时显示刘海左侧单个 Morde 图标与角标；点击展开紧凑列表，支持游标翻页、过期游标自动重读、错误状态显示 `!`、通知 VoiceOver 当前数量；退出、登出、锁屏时隐藏并停止轮询，可从菜单关闭。验证：`npm run build`、桌面全套 `npm test` 330/330、刘海布局/桌面深链定向测试 7/7、Portal 定向测试 34/34、OpenMausBot inbox 投影 41/41、Morde `app/gateway/api` 待处理路由 Go 定向测试通过、`npm run build:pc` 通过；屏幕助手读到本机内部显示器安全区 32 pt 与左侧可用区域约 663.5 pt。尚未在实际 Electron 窗口验证图标显示/点击、真实两 Bot 待处理计数、处理后同步、多屏、全屏、键盘与 VoiceOver，其他需决策的特殊请求类型也未纳入投影；故本项保持未勾选。
- 原生面板定位缺陷修复与实测（2026-12-13）：第一次真实 Electron 边界断言发现 BrowserWindow 请求位置 `{x:620,y:1}` 被 macOS 截到 `{x:620,y:33}`。现将单个 Morde 图标和角标改由受控 Swift `NSPanel` 显示，覆盖公开 `NSWindow.constrainFrameRect` 约束并在实际 frame 不符合刘海安全区时自动隐藏；PC 仍负责受权数据、弹出待办列表和请求重验，列表和深链权限边界没有下放给辅助进程。真实 Electron + loopback 合成服务复验通过：系统窗口列表坐标 `{x:616,y:1,width:44,height:30}` 落在内部屏幕左侧安全区 `{x:0,y:0,width:663.5,height:32}`，真实点击原生图标后显示 2 个 Bot 的待办列表，点击 Beta 的待处理项后命中预期 bot/conversation/request 深链；合成接口变更 2→1→0、503 不可用态和恢复也已通过同一 Electron 流程验证。`npm run build`、桌面全套 `npm test` 330/330 及 `npm run smoke:notch` 均通过；烟雾测试脚本留在 Desktop `scripts`，无刘海设备自动跳过。仍未验收真断网、跨端真实处理、多屏/无刘海回退、全屏、切账号、锁屏、退出任务持续运行和键盘/VoiceOver，故 T07a 保持未勾选。

</details>

<a id="log-t08"></a>

<details>
<summary>T08 同源任务列表与委派详情</summary>

T08（服务端只读委派映射、owner-scoped 全账号任务投影、PC 独立任务页/侧栏和 Electron 合成 UI 验收已完成；桌面关联对话缓存问题已修复并复验；真实多子 Bot、并行/断线恢复和精确停止仍未验收；依赖 T04、T05、T06）接通多 Bot 委派与任务状态

- 设计纠正（2026-12-13）：PC 独立任务页与原任务侧栏默认展示当前账号跨 Bot 任务，Bot 选择合并在标题栏，移除独立计数和状态筛选；列表只显示“运行中”和“已结束”，运行中置顶。排队、等待归入运行中，详情说明等待原因并保留待处理入口；失败、取消、错过、归档及状态未知的记录统一归入已结束，详情保留原因并说明结果是否核验。没有可读任务记录时显示空态；接口不可读时显示读取错误，不用状态占位符掩盖。已结束不等同成功；Bot 报告保持未核验，当前 `can_stop=false` 不展示停止按钮。
- 列表精简修订（2026-12-13）：按用户最新确认，页面/侧栏不再出现总数或多状态筛选，只保留“运行中”和“已结束”两组，运行中优先；非运行及状态不明记录归入已结束列表，详情明确结果未核验、不代表成功。全局 Bot 下拉移到任务标题区，侧栏下拉作为列表顶部紧凑筛选；删除不必要说明副标题。`BotTasks` 定向测试 4/4 与 Portal TypeScript 检查通过；真实 `morde-pc` UI 复验待集成后补做。
- 全账号投影实现（2026-12-13）：新增 owner-scoped `GET /api/bot-tasks?bot_id=&limit=&cursor=`，默认汇总当前账号全部 Bot，可按 Bot 筛选并用 keyset cursor 分页；来源限于明确的 `WireTask`、handoff 与计划 `RoutineRun`，普通会话不自动变任务，同次计划运行按 `routineRunId` 去重。仅返回精简任务字段和确属当前账号、Bot 且仍 active 的关联会话；不返回报告正文、输出或工具证据。未知/冲突状态标为 unknown；计划运行历史目前限 7 天并由 `history_window_days`、`truncated` 明示，完整历史及证据账本仍未完成。现有非 Bot 平台任务保持各自身份与权限，不恢复旧 DSH Bot 执行链。详见 [旧版 PC 任务字段对应](Morde2-PC产品设计评审.md)。
- 新增验收现状：真实 `morde-pc` 使用隔离合成账号和 loopback 服务验证全部 Bot 与单 Bot 筛选；示例含两个 Bot、2 条运行中、1 条已结束及 1 条 unknown，列表运行中置顶，unknown 归入“已结束”并显示未核验说明；研究 Bot 的等待任务详情显示“等待你处理”和具体说明，侧栏使用同一独立任务流，聊天正文不显示任务 activity。关联对话 query 选择有组件测试，但本轮桌面链接点击进入通用可恢复错误页，尚未用完整助手接口替身复验。服务端权限边界、分页续读、断线重读、完整历史、重复映射/结果证据及多子 Bot 并行仍待验收。
- 修改：服务端上游任务/委派事件映射及 Morde PC/iOS 任务面板。保留主 Bot、协作 Bot、上游运行状态、结果和可核验证据；PC 列表按上述两种状态呈现，详情保留等待及失败原因。状态来自上游及实际工具回执，不把委派或模型声称的成功当作完成或验证通过。
- 验收：用本地合成任务由一个主 Bot 协调至少两个子 Bot，展示各自真实结果；并行会话、停止指定任务、失败和客户端重连后状态归属正确，不影响其他任务。
- 本轮实现与验证（2026-12-13）：新增 owner-scoped `GET /api/bots/{id}/conversations/{conversation_id}/delegated-tasks`，只从主 Bot transcript 的 threadRef/handoff 与已映射协作 Bot 的 owned task snapshot 匹配委派；不使用 capability-gated internal threads。字段包括当前 handoff 状态、有限 Bot 报告、受限工具回执元数据，`result_verified` 和 `can_stop` 始终为 false；活动轮次没有可安全重连的停止标识。PC 与 iOS 展示只读任务摘要，结果保持“未验证”，没有委派停止入口。定向 Go race/build、OpenAPI 生成、PC 测试 17/17 与 lint/typecheck、iOS 测试 8/8 和 iPhone 模拟器构建通过。尚无真实或合成的至少两个子 Bot 完整派活、并行隔离、重连/失败恢复与精确停止验收，故不勾选。
- 本轮全账号任务页与任务侧栏实现/验证（2026-12-13）：Portal 新增 `/bot-tasks`，与现有 Morde 对话壳一致；Bot 筛选放在页面标题区/侧栏工具栏，不再显示旧的总数与多状态筛选。列表只分“运行中”“已结束”两组，运行中优先；未知状态归入已结束并在详情提示结果未核验。详情显示等待说明、任务来源和关联对话入口；读取失败可重试、支持游标分页/去重和运行中轮询。BotAssistant 将 `activity` 从聊天消息列表过滤，侧栏复用同一全账号任务流；任务页可通过 bot/conversation 参数回到对应会话。`go test ./internal/app ./internal/gateway ./internal/api -count=1`、Portal 定向测试 54/54、typecheck、定向 ESLint、`npm run build:pc` 与 `make pc` 均通过。早前真实 Electron 使用隔离 user-data 和 loopback 合成服务验证全部 Bot/Bot 筛选、运行中排序及对话/任务分轨；关联对话链接随后修复桌面缓存白名单并完成点击复验。构建提示 Vite 主 chunk 约 1 MB；需在后续构建优化中评估。完整多子 Bot 并行、任务停止/失败恢复、断线重读和历史结果证据未完成，T08 保持未勾选。
- 本轮 PC 任务列表精简复验（2026-12-13）：`make pc` 构建后启动真实 Electron，使用隔离 `MORDE_TEST_USER_DATA` 和仅 loopback 合成服务登录。辅助功能树确认列表仅有“运行中”“已结束”分组且运行中在前；选择代码助手后只显示其结束任务，详情不把结束状态宣称为成功；选择研究助手的 unknown/archived 合成记录后归入“已结束”，并显示“当前没有可确认的运行记录，不代表任务已成功”。Bot 筛选先暴露了临时夹具未按 `bot_id` 过滤的问题，修正夹具后单 Bot 筛选通过。`BotTasks.test.tsx` 4/4 与 Portal typecheck 通过。macOS Screen Recording 权限拒绝本轮窗口截图，因此布局结论以实际 Electron 辅助功能树与交互结果为准；截图未验证。完整多子 Bot 并行、任务停止/失败恢复、断线重读和历史结果证据未完成，T08 保持未勾选。
- 桌面深链缓存回归修复与复验（2026-12-13）：此前 Electron 点击“打开关联对话”进入通用恢复页，根因是桌面本地数据缓存白名单缺少 `/bot-tasks`。已允许该受信任页面缓存并增加读写回归；在真实 `morde-pc` 的 loopback 合成环境中重新打开任务页、点击关联入口，目标 Bot/会话正确打开。桌面全套 330/330、Portal 深链/任务/API 定向测试 34/34通过。断线恢复、完整多子 Bot 并行与指定任务的权威停止仍未完成，T08 保持未勾选。

- 侧栏密度与状态修订（2026-12-13）：将“全部 Bot”筛选并入“任务动态”标题栏，与关闭入口同排，移除独立筛选工具栏以释放列表空间；无总数和多状态筛选，只保留运行中/已结束且运行中置顶。unknown 记录显示为“已结束”，详情继续说明结果未核验。React 定向测试 29/29、Portal typecheck、全量 ESLint、`npm run build:pc` 及设计稿内联脚本语法检查通过；构建仍有 1 MB 主 chunk 警告。浏览器安全策略拒绝打开本地 file URL，视觉验收尚未完成。

</details>

<a id="log-t09"></a>

<details>
<summary>T09 模型网关与额度</summary>

T09（真实隔离账本与 Bot 基本模型链路已验证；长任务、恢复、计划与完整撤权未完成；依赖 T02、T04）接入 Morde 模型网关和额度

- 修改：`server/internal/api/model_gateway.go`、上游模型驱动适配及必要的授权/用量接口。将上游模型 ID、流式请求、工具参数、用户/项目身份及用量映射到 Morde；每次模型调用使用独立且可恢复的幂等标识。
- 验收：本地模型替身完成多次连续模型调用、工具调用和重试；额度、拒绝、部分流失败及用量归属正确。逐一登记 CLI/驱动是否接入，未接入的驱动不宣称受 Morde 网关约束。
- 本轮安全增量（2026-12-13）：`POST /api/model/v1/chat/completions` 强制恰好一个格式有效的 `Idempotency-Key`，在读入请求体和调用模型服务前拒绝缺失、重复、冲突或无效标识；定向与 race API 测试、`go vet ./internal/api`、格式和差异检查通过。能力审查确认 OpenMausBot OpenAI-compatible driver 未见逐次推理生成并稳定复用该键；同一 turn 可能含多次模型调用，`turnId` 不能代替调用键。当前模型账本按 Morde 用户账户计费，通用 Session/Client 令牌不是可绑定 Bot/项目的模型专用 capability。模型响应不能按已 dispatch 的 key 自动回放，因此调用结果可能 unknown。尚未把 OpenMausBot 接入该网关，未声称覆盖其他 driver/CLI，也未满足额度、调用重试和归属验收。
- 本轮实现与合成闭环验证（2026-12-13）：Portal 只显示 owner-scoped 且通过文本能力检查的模型连接；PC 设置窗已在真实 Electron 加载合成 Portal 后显示两个已验证模型、过滤未验证模型，选择 Qwen 后收到 `instanceId=morde` 与对应连接 ID。托管 OpenMausBot 的 `morde` provider 强制使用 Portal 注入的 loopback Morde 网关和该用户模型目录，忽略其保存的 provider URL/key；发送时必须带绑定用户、个人 Bot、运行时 Bot、会话、运行时会话和客户端消息的短时 capability。Morde `/api/model/v1/chat/completions` 只接受此 capability 或既有客户端身份，严格解析模型、工具、图片和流式合同，再走现有模型授权、用户额度与用量结算。运行时为每次模型请求生成独立幂等键，相同请求重试复用原键；合成的 ask_user 问答完成两次连续网关调用，键不同、capability 相同、回答进入第二次请求；无 capability 时不发请求。模型网关 API 对工具/参数、额度拒绝、流中断和 usage 投影有定向测试。命令：`go test -race ./internal/app ./internal/gateway ./internal/api -run '(OpenMausBotModelCapability|OpenMausBotMessagesSendModelCapability|ModelGateway|AvailableTextModelConnectionIDs)' -count=1`、`go test ./cmd/portal ./internal/gateway ./internal/app -run 'TestOpenMausBot|TestMordeModelGateway|TestAvailableTextModelConnectionIDs' -count=1`、`go build ./...`、OpenMausBot 4 个定向 Vitest 文件 140/140、runtime server typecheck/oxlint、Portal 3 个定向文件 27/27 + typecheck/lint 及真实 Electron 选择模型验收均通过。验证只使用本机 fixture，没有调用真实模型/API key。
- 本轮追加合成端到端验证（2026-12-13）：新增 gated Go E2E，实际启动本地 OpenMausBot 子进程，通过其 managed `openai-compat` driver 调用 Morde 本地模型 HTTP API；stub 返回固定合成答复并记录一次 owner/Bot/会话/send 绑定请求，transcript 收到同一答复。命令：`MORDE_OPENMAUSBOT_MODEL_GATEWAY_E2E=1 go test ./internal/gateway -run '^TestManagedOpenMausBotModelGatewayEndToEnd$' -count=1 -v`，通过。未调用外部模型/API key。该验证补上本地 runtime 到网关的联通证据，不覆盖真实 Portal 账号、项目 Bot/额度或崩溃后的持久恢复。
- **隔离真实账本复现（2026-12-13）：**使用全新临时 PostgreSQL 16、实际 Morde HTTP 模型网关和本地合成 provider；普通合成用户会话调用成功，同账号 Bot capability 返回 401，provider 未收到 Bot 请求。原因是 capability 构造的 session TokenID 没有数据库 token 记录，真实账本预留拒绝；未登记 session 被拒绝的安全对照通过。新增回归 `TestPostgresOpenMausBotModelCapabilityUsesAuthorizedBudget` 在修复前明确失败。不得放宽原 session 校验；当时 capability 仅存内存且 30 分钟到期，计划/委派及重启续跑也待覆盖。修复状态见下条。
- **本轮修复与独立复验（2026-12-13）：**新增持久化的 Bot 运行授权及独立账本来源，只保存 capability 摘要；校验账号、Bot、会话、消息和上游 message/execution 绑定，停止前持久撤权，同一消息并发重试最多一次派发。新建隔离 PostgreSQL 16 的 9 项 race 回归通过，覆盖无效 session、跨作用域、并发、撤权、签发回执丢失和陈旧发送；真实 OpenMausBot 子进程 → Morde 消息服务 → 真实模型 HTTP 网关 → 隔离 PostgreSQL → 本地合成模型完整链路通过。测试延迟交付上游回执，证实首轮模型请求在消息 `sending` 时也能授权，回复及 3/4 token 用量正常结算。上游 stop 的真实子进程回归亦通过。所有测试均是本机合成数据。
- **供应商明确拒绝的结算修复（2026-12-13）：**仅当 Bot 调用收到已有 `ConfirmedNoUsage` 证据的 429/503 且用量为零时，账本记 `rejected`、释放预留，原调用仍返回错误，后续账户调用可继续。无证据的 400/429、连接中断及非零用量仍记 `unknown` 并保留预算冻结；迟到拒绝、终态冲突和并发结算已用全新隔离 PostgreSQL race 测试独立验证。
- **模型能力目录修复（2026-12-13）：**Morde 按用户同步已验证 text/tools/vision 能力，不传密钥或端点；未知能力默认不开放工具和视觉。全新隔离 PostgreSQL、真实 OpenMausBot 与合成 provider 的独立 race 回归验证：支持工具模型保留工具、纯文字模型不带工具且可对话、旧格式目录安全降级，以及任务中途撤销工具能力后下一轮被拒绝且原因进入会话。两账号运行时隔离、旧 runtime 版本拒绝与错误脱敏有定向测试。版本探测与代理并非跨进程原子绑定，已派发调用或已完成操作不可撤回；工具历史跨运行时重启尚未证明完整保留。
- **仍有限制：**模型 capability 30 分钟到期；队列、审批后续跑、委派、计划、Portal/上游重启及长任务续权尚未完整验证或实现，未知结果不自动重发。上游运行前后快照、供应商调用和输出之间仍有竞态，已在途的供应商请求不能撤回；当前不能承诺原子撤权或所有在途结果都会被屏蔽。流式输出暂缓冲至完成后按 SSE 返回，非 Task 调用有 45 秒超时。上游未指定输出上限时临时使用 32768，尚未按模型输出容量或余额自动收敛，低额度可能提前 429，小模型可能被 provider 拒绝。资源隔离、真实供应商与生产容量均未验收。
- 未完成范围：用量归属目前是 Morde 用户账户，不细分 Bot；T13 项目 Bot 入口仍 fail-closed，因此未做项目额度；目前只接入 OpenMausBot managed `openai-compat` 的 Morde provider，其他 CLI/driver 已在受管实例暂时关闭，需完成同等授权和计费适配后才可开放；模型已 dispatch 后遇进程崩溃/流中断会显示未知结果，尚无可持久恢复的模型响应账本，也未通过真实 OpenMausBot、真实 Morde Portal 与模型完成端到端验收。故 T09 保持未勾选。

</details>

<a id="log-t10"></a>

<details>
<summary>T10 电脑、工作区与资源执行</summary>

T10（进行中：托管 runtime 的原生文件/云电脑/共享电脑和副作用操作保持 fail-closed；资源策略 API、per-send 凭据、只读 broker 与 runtime 接线已实现；撤权会在同一事务内撤销执行 session，立即取消尚未派发/只读读取操作，并为可能已到 Host 的操作创建持久取消与终态对账任务；操作生命周期的同事务审计已接入；写入/终端/UI Host admission、Host 侧拒绝审计和 OpenMausBot 进程/原生工具 OS 隔离仍未完成；有效 per-send 凭据下的资源授权拒绝审计已接入（无效凭据不归因）；依赖 T02、T03）接入云电脑、工作区、文件和 MCP

- 修改：`server/internal/mcp/host_tools.go`、Host/Workspace 授权服务和上游受限工具桥。每次调用绑定用户、项目、Bot、线程、指定 Host、操作标识及权限；隔离上游自带 shell/文件工具，阻止绕开桥访问其他资源。
- 验收：在本机隔离的合成工作区和指定测试电脑验证文件读写、终端及可观察的界面操作；越权、目标不可用和撤权均被拒绝。原 PC 文件夹同步的手动单向、冲突和删除规则不变。
- 权限决策（用户确认，2026-12-13）：Bot 默认没有资源权限，仅可访问用户选定的 Host/Workspace；分别授权读取、写入、终端、界面操作，调用时绑定用户、Bot、线程、资源和操作类别，撤权后立即拒绝并记录审计。
- 本轮安全增量（2026-12-13）：`server/internal/mcp/host_tools.go` 最后一跳拒绝 `file.*` 与 `shell.exec` workspace-scoped capability，即使未来工具目录误注册也不会转发；`go test ./internal/mcp -count=1`、`git diff --check` 通过。审查确认 Morde MCP 的 operation key 无 Project/Bot/OpenMausBot thread/action grant；OpenMausBot 本机文件工具可读写当前 OS 用户 home，内置 shell/file 驱动也可绕过 MCP bridge。故目前相关工具保持不可用；未完成授权桥、撤权和隔离工作区验收，不勾选。

- 本轮安全增量（2026-12-13）：OpenMausBot 的 Morde 启动环境新增托管标记；托管模式不再挂载接受 OS 绝对路径的本机文件工具，也不再向模型列出或执行 OpenMausBot 原生云电脑工具（包括 VPS 电脑分支），目录预算和执行路由均关闭。定向 Vitest 85 项通过、1 项平台测试跳过，差异检查通过；本机文件 helper 和 cloud-computer MCP 的拒绝/目录测试通过。审查确认 Morde MCP 尚无 Project/Bot/OpenMausBot thread/action grant；自定义 MCP/CLI 工具也未被 Morde Workspace broker 托管。未完成授权桥、撤权和隔离工作区验收，不勾选。

- 全项目审计与安全修复（2026-12-13）：受管模式关闭 Data MCP 挂载，并在内部 Data 路由读请求体、打开 DuckDB 前拒绝。macOS 仅回环隔离下，真实受管/非受管 OpenMausBot 子进程 E2E 2/2、server TypeScript 和定向 lint 通过；非受管合成 CSV 对照仍可用。常用 MCP 启动环境精确移除两个实例 bridge token，16 项合成回归、TypeScript 和定向 lint 通过；其他直接 spawn 路径及同 UID 文件访问仍需隔离。资源授权 API 此前因 Portal 未注入服务而不可用，已在本轮修复；OS 级隔离、逐次执行授权、撤权和审计仍未完成。
- 本机 UI/CUA 绕过修复（2026-12-13）：受管模式显式选本机时关闭本轮电脑工具，Auto 本机回退禁止挂载，并在 `mountHostComputer` 最终入口增加 fail-closed；防止通用 UI 操作绕过独立终端授权。专用隔离测试 2/2、`pnpm typecheck` 通过。此项只封住 CUA 绕过，不代表 Host/Workspace、Bot/线程、读写/终端/UI 授权 broker、撤权和审计已完成，T10 仍不勾选。
- 执行面能力审计（2026-12-14）：资源策略合同与 PC 设置均包含读取、写入、终端、界面操作四类，但当前受管 runtime/broker 实际只执行已授权 Workspace 快照读取。设置文案已说明其他三类暂不会启用工具；不得据此误认为副作用操作可用。代码复核确认 Linux `shell.exec` 使用 Bubblewrap 建立 per-operation namespace、禁网并仅挂载受限 Task Workspace；这是 runtime shell 的隔离，不隔离 OpenMausBot 进程，也不覆盖原生文件/CUA/其他工具或已选 Host 操作，不能代替 T10 Host admission。写入/终端/UI Host admission 与已派发 Host 操作的取消/排空仍未实现；资源操作生命周期及有效凭据授权拒绝审计的后续切片见下文。

- 本轮自定义 MCP 收口（2026-12-13）：受管模式不挂载配置的本机与远程 MCP；真实本地受管/非受管子进程对照，受管模型工具列表不含合成 MCP 工具，非受管仍包含。配置、MCP 选择与 host 单测 40/40 通过。其他连接器、直接执行入口及 OS 级隔离仍需单独检查，此项不能替代授权 broker。

- Store 当前态委派授权切片（2026-12-13）：新增 Postgres 授权器，每次检查 Bot owner/状态、用户状态、Host/Workspace owner 与状态、活跃绑定及共享 Host 成员当前权限；共享读取、终端、UI 分别精确要求 `workspace:file:read`、`terminal:control`、`desktop:control`，共享写入因缺少 file-write 权限明确拒绝。新增授权用例及 grant CAS/lifecycle race 在一次性本机 PostgreSQL（全迁移、合成数据）通过。
- Portal 资源策略 API 接线与调用链审查（2026-12-13）：生产组合根以 Postgres Store 实例构造 `OpenMausBotResourceService` 并注入 API；`GET/PUT/DELETE /api/bots/{id}/resource-grants...` 现在可读写 Bot 对指定 Host/Workspace 的读取、写入、终端、界面独立授权，默认无 grant 即拒绝，并用版本 CAS 管理更新/撤权。OpenAPI 合同和生成类型已更新；`go test ./internal/api -run 'OpenMausBot.*Resource.*Grant|ResourceGrant' -count=1`、Portal 组合根编译、`npm run typecheck`、`git diff --check` 通过。只读审查确认模型 capability 仅供 chat completion，runtime `InternalCapability` 仅含 OpenMausBot 的 bot/thread/generation/kind，`AuthorizeOperation` 无实际调用点；不能信任工具 body 自报的用户、Morde 会话或资源身份。当前托管文件、终端、UI、computer 和自定义 MCP 路径均保持 fail-closed，未发现这些路径能绕过现有阻断直接执行。策略存取不等于工具获准执行：开放资源前仍须实现独立 per-send opaque capability、Morde 服务端 broker、Host/Workspace 到实际操作的严格绑定，并在副作用前复验 turn 与 grant 版本；撤权/在途操作 TOCTOU、逐操作审计及 OS 隔离也未完成，故不能开放工具或声称撤权即时停止已派发操作。

- Per-send 资源凭据管线（2026-12-13）：新增独立 `morde-resource-cap-v1` 不透明凭据，数据库只存摘要，并在事务中绑定 Morde delivery、OpenMausBot model turn、运行时 Bot/thread 映射与队列 lease；读取凭据时再次校验 turn/delivery 未撤销或过期、消息未停止且映射仍一致。Go 直接发送、队列派发和忙碌重试分别签发/轮换凭据；停止与确定拒绝会撤销，未知发送结果保留凭据以便对账。仅受信 Morde bridge direct send 可把凭据放进独立 header，runtime 将其限制在对应 generation 的内存记录中，撤销 turn 时清理；不进入消息、提示词、session bearer 或子进程。验证：OpenMausBot runtime 定向 Vitest 70/70、typecheck、oxlint 通过；Go app 定向 race 测试通过；全迁移 PostgreSQL 16 race 集成覆盖 direct/queued 签发、摘要存储、未绑定执行拒绝、过期、mapping 变化、stop/model-turn revoke 与并发 revoke/verify 通过；`gofmt -d`、`git diff --check` 通过。尚未把凭据接到任何 Host/Workspace 副作用；工具保持 fail-closed，broker、逐操作审计、撤权后的在途操作控制、OS 隔离和指定合成 Host 实测仍未完成，T10 不勾选。
- 授权入口身份收口（2026-12-13）：`AuthorizeOperation` 改为接收 per-send opaque capability 与 Host/Workspace/权限类别；owner、Bot、会话只从服务端验证后的凭据恢复，不再接受调用方自报身份或 grant version。测试覆盖无 grant、四类权限不互相继承、跨 Bot/Host/Workspace、无效 capability、当前撤权与错误状态存储；`go test ./internal/app -run '^TestOpenMausBotResource' -count=1`、`go test ./cmd/portal -run '^TestOpenMausBot' -count=1` 通过。该方法仍只是授权判断，尚无生产调用点或副作用 broker；持久操作账本、Host 资源 lease 与副作用前撤权栅栏未完成，所有资源工具继续 fail-closed，T10 不勾选。
- 托管共享电脑执行面补充封锁（2026-12-13）：`SharedComputers` 在 managed 模式拒绝共享设备注册、链接、桌面轮询与 11 类文件/终端/UI/MCP 操作，并隐藏共享电脑列表；检查在查找设备、授权 fallback、排队和远端操作之前执行。`shared-computers.test.ts` 定向 Vitest 47/47、oxlint、runtime `pnpm typecheck` 通过；非 managed 的设备/操作路径仍通过合成对照。MCP 自定义服务在 managed 配置中已有不挂载与测试覆盖（此前将其列作绕过的判断已撤回）；CLI/其他直接 spawn 路径、实际逐次工具授权、撤权审计和 OS 隔离仍待完成。
- 逐次只读工具目录、broker 与运行时接线（2026-12-13）：GET /api/model/v1/resource-tools 按 per-send capability 和当前 Bot/会话/Host/Workspace grant 生成目录，资源目标写在工具名中，模型参数不能自报 Host/Workspace；Loopback POST /api/model/v1/resource-tools/execute 只允许本机请求并执行 file_read、file_list、file_find。生产组合根已注入执行服务，OpenMausBot runtime 在当前 generation 有效时注入受限 provider，并透传真实 tool_call_id。工具只读取 Morde 已应用的 Workspace revision，不直连 Host 文件系统；执行与返回前复验 capability/grant、Host fence、Workspace binding/revision。文件内容不会写入 ledger；敏感路径与符号链接拒绝，结果与读取大小有上限。PostgreSQL 操作账本绑定 capability、delivery、grant 版本、Host fence、Workspace binding、输入快照和 checkpoint；相同 tool_call_id 只在会话快照仍一致时复用结果。验证：go test -race ./internal/app -run '^TestOpenMausBotResource' -count=1、GIN_MODE=release go test -race ./internal/api -run '^TestOpenMausBotResourceTool' -count=1、go test ./cmd/portal -run '^TestOpenMausBot' -count=1 与隔离 PostgreSQL 16 下的 resource operation ledger race 集成测试通过；OpenMausBot runtime 定向 Vitest 3 个文件 255/255、server pnpm typecheck、定向 oxlint 通过，相关 Go 文件已 gofmt。本轮文档及 14 个范围内文件的差异/尾随空白检查通过。尚未实现写入、终端、UI/电脑副作用及真实 Host 侧 admission、撤权后的取消/排空与对账、OS 隔离；当前快照读取不等于真实 Host 文件即时状态，缺少合成 Host 完整 E2E 与其他绕过面全量验收，T10 不勾选。
- 授权撤销联动资源执行 session（2026-12-13）：Bot 的 Host/Workspace grant CAS 撤销与匹配的 active resource execution session 状态推进在同一 PostgreSQL 事务内完成；session 标记 revoked、lease version 前进且租约到期，阻止后续 Begin/Dispatch/Renew 与成功结算。验证：隔离 PostgreSQL 16 下 resource grant lifecycle 与 resource operation ledger 两项 race 集成测试通过。此项不代表运行中的 Host 操作已取消或排空；dispatched operation 的 runtime 终态对账与逐操作审计仍未实现，T10 不勾选。
- 本轮只读审计发现（2026-12-13）：managed runtime 的 Skill Burger 仍可暴露 `run_workflow`，内部 run/resume 路由也未校验 Morde resource grant；workflow 的 file step 可写 Bot 本机工作目录，shell step 在 macOS 上可能直接启动未装箱进程，绕过已实现的 Morde broker。已安排先在 managed 模式同时关闭工具目录和内部执行入口，并验证非 managed 对照；本记录为静态源码审计，修复与回归未完成。写入、终端、UI/电脑 Host admission、撤权后的在途操作控制和逐操作审计仍未接通，T10 保持未勾选。
- Managed 原生工具与内部路由收口（2026-12-14）：路由前置拒绝 managed Bot 的电脑、浏览器、邮件、设备、附件/VM、连接器、MCP/技能/工作流、登录凭据与发布/share 等未托管入口，并同步隐藏相关原生 tool catalog。进一步在统一 `toolScopeForTurn()` 将 managed 权限与 Bot 自身权限求交，仅允许 `native:ask_user` 和经 generation-bound resource capability 注入、逐次检查 `isCurrent` 的 `mcp:morde:*`；Claude/Codex 等不能安全限制原生工具的 provider 不获宽泛 native scope，MCP-only 且不能表达该范围的驱动会在 prompt 前 fail-closed。合成 Data E2E 用宽松已存 scope 验证 managed 请求仍没有绕过工具；managed route/catalog/own-MCP/Data 56 项、provider scope 定向 14 项、index managed computer/VM 2 项、local-computer 2 项通过，runtime typecheck 和 scoped oxlint 通过。仍未接通写入、终端、UI/电脑 Host admission、撤权后的在途操作控制、逐操作审计和 OS 隔离；MCP-only provider 的上述可用性限制待产品决策，T10 不勾选。


- 资源操作逐次审计切片（2026-12-14）：PostgreSQL 资源操作账本现在将 `admitted`、派发状态变化、成功/失败/取消/未知终态和工作区 checkpoint 推进，与对应账本变更写在同一个事务；审计使用 `audit_logs` 的 client actor 和白名单动作。相同 `tool_call_id` 的幂等重放不重复创建审计事件，租约续期不制造状态事件。详情仅含 Bot/Host/Workspace、权限类别、授权版本、生命周期阶段/状态及检查点版本，不记录工具参数、路径、文件内容、结果或摘要；审计写入失败会回滚相应状态变更。验证：`go test ./internal/domain/audit -count=1` 与 `go test -race ./internal/store/postgres -run '^TestPostgresOpenMausBotResourceOperationLedgerFencesAndNeverReplaysUnknown$' -count=1` 通过；集成测试核对并发幂等只记一次、事件顺序/身份及敏感值不泄漏。无效凭据尝试不归因、Host 侧拒绝审计、真实 Host 执行 admission、撤权后的运行中操作取消/排空和 OS 隔离仍未完成，T10 保持未勾选。


- 已认证资源授权拒绝审计切片（2026-12-14）：有效 per-send capability 验证通过后，若 Bot/会话目标失效、资源 grant 缺失/撤销/不含所需权限，或当前用户无权委托该 Host/Workspace 操作，均写入 `openmausbot.resource.denied`；记录 owner、Bot、Host/Workspace、权限类别和有限原因枚举，不记录工具名、路径、参数或文件内容。审计写入失败时授权返回内部错误并停止；无效或缺失 capability 不归因、不写审计。验证：`go test -race ./internal/app -run '^TestOpenMausBotResource' -count=1` 与 `go test ./internal/store/postgres -run '^TestOpenMausBotResource' -count=1` 通过；覆盖审计失败仍拒绝、撤权后拒绝留痕及记录中不含工具数据。该切片不提供 Host 执行 admission，T10 仍未勾选。

- 资源读取撤权竞态复验（2026-12-14）：合成 Workspace 文件读取期间撤销对应 grant，读取执行在回传前重新校验授权并拒绝返回已读内容，同时把账本操作结算为 `failed`。`go test -race ./internal/app -run '^TestOpenMausBotResourceToolExecutionWithholdsReadWhenGrantIsRevokedMidOperation$' -count=1` 通过。此验证只覆盖只读快照路径；当前副作用 Host 工具仍关闭，因此不代表已派发的真实 Host 操作可被取消或排空。

- 撤权取消与终态对账切片（2026-12-14）：撤销 grant、使 execution session 失效、立即取消未派发操作和只读快照操作、为可能已到 Host 的写入/终端/UI 操作写入 `cancellation_requested` 审计并排入同一 PostgreSQL 事务。后台 stop worker 以 `SKIP LOCKED` 短租约领取，按退避重试；只用原 Host generation/instance/control fence、runtime task ID、operation ID 和 lease 查询并请求取消，不会重新派发。Host 缺少记录、返回身份不匹配、状态未知或仍在运行时保留待对账，不得伪结算；只有同一 Host 操作的已核实终态才能写入 `reconciled` 审计，且不保存 Host 返回正文。验证：资源 reconciler 竞态/失败路径单测、`go test -race ./internal/app -run '^TestOpenMausBotResource' -count=1`、`go test -race ./internal/store/postgres -run '^TestPostgresOpenMausBotResource' -count=1`、worker 顺序测试及 Portal 组合根编译通过；PostgreSQL 集成覆盖撤权原子队列、worker claim lease、防伪 worker 释放和终态审计。尚未实现副作用 Host admission/Host 侧拒绝审计/OS 隔离，工具目录继续关闭；没有真实合成 Host 副作用 E2E，因此不能宣称实际 Host 操作已验证可取消或排空，T10 不勾选。
- 副作用工具 fail-closed 扩展回归（2026-12-14）：新增回归覆盖 Bot 同时获读、写、终端、界面四类授权时，目录仍只返回已实现的只读工具；逐一调用当前 runtime 工具映射中所有写入/终端/界面操作，均须在资源操作账本创建前以 forbidden 拒绝。`go test ./internal/app -run '^TestOpenMausBotResource(SideEffectToolsStayClosedEvenWhenEveryPermissionIsGranted|ToolCatalogMatchesIndependentPermissions)$' -count=1` 与对应 `-race` 命令通过；文本空白和结尾换行检查通过。此项巩固 Morde2 API/runtime 侧的关闭状态；Host 侧 admission、拒绝审计、进程/原生工具 OS 隔离仍未完成，未开放任何副作用工具。对应 Host 服务端协议/实现需与 Morde2 配套，T10 继续不勾选。

</details>

<a id="log-t11"></a>

<details>
<summary>T11 计划、目标、触发和通知</summary>

T11（进行中：计划只读摘要已接入服务端、Portal 和 iOS；启用/暂停的版本校验切片已接服务端/runtime/Portal/iOS；PC 计划创建、手动触发与 owner-scoped 写 API 已接入并完成定向验证；手动请求回执在 runtime 进程重启后已验证可恢复；OpenMausBot runtime 周期计划重启恢复已通过隔离 E2E；计划页面创建/暂停/启用/手动运行及任务页投影已通过真实 Electron 合成 API 验收；Routine 通知扫描租约、持久 outbox 去重、通知 API 投影和 PC 通知标签已完成本地验证；真实 Portal→server→runtime 通知联调、运行时卸载/服务重启后的通知恢复及推送仍未验收；依赖 T04、T07）接入目标、计划、触发和通知

- 修改：Morde `GoalsAndSchedules.tsx`、通知服务与 iOS 通知入口，服务端计划/通知适配。Bot 计划由上游实际执行，Morde 展示或管理对应项；一个计划只绑定一个执行者，通知按可用事件标识去重和对账。
- 验收：在隔离时钟/本地触发环境新建、启停并触发计划；运行记录和结果在任务区及通知中查看，相关对话按权限可访问，对话正文不插入任务进度或结果卡。保留上游线程内事件和原始关联，将审批或追问投影到待处理；不得因隐藏进度而丢失决策请求。断线或重启不产生重复执行或错误通知，旧 DSH 计划不再触发。推送若无法本地验证，注明待验证。
- 本轮实现与验证（2026-12-13）：新增只读 `GET /api/bots/{id}/routines`，只返回当前 Bot 的计划名、启用状态、排程类型、下次执行、最近运行状态和时间；不返回提示词、附件、输出/错误正文，也不提供写/触发接口。Portal 定时计划页及 iOS Bot 页新增只读计划概览。服务端 route race/build、OpenAPI/YAML、Portal 计划组件与路由测试 39/39、Portal typecheck/lint、Swift 合同测试 11/11、iPhone 18 Pro 模拟器构建通过；真实 Electron 使用隔离账号和 loopback fixture 打开计划页，确认 OpenMausBot 只读区、Bot 分组和空计划提示可见。fixture API 的 Alpha 合成计划本身返回有效，但客户端无障碍树未读到 Alpha 条目正文，因此条目视觉验收仍待补。创建、启停、触发、运行回执/通知去重、推送及断线重启验收未完成，保持未勾选。
- 本轮启停切片（2026-12-13）：新增 `PATCH /api/bots/{botId}/routines/{routineId}/enabled`，请求只接受 `{ enabled, expected_updated_at }`。服务端先验证当前用户/映射 Bot 和计划归属；managed runtime 再校验 bridge capability、runtime Bot、`target=bot`、严格字段和版本号。更新采用期望状态与时间戳 CAS；相同期望状态支持响应丢失后的幂等重试；回包仅含 Bot/计划 ID、启用状态、更新时间和下次运行时间。Portal 与 iOS 均可启用/暂停，并在冲突或不确定结果后重读当前状态，不乐观更新。Go 定向 race 测试通过；runtime 实际本地 OpenMausBot 子进程 E2E 验证无 capability、跨 Bot、额外字段、过期版本拒绝及合法更新/重试，runtime TypeScript 检查通过；Portal 定向测试 9/9、typecheck、lint 通过；iOS 合同测试 14/14、iPhone 18 Pro Simulator build 通过；`make generate` 通过。分支级 `make test race cover` 本次运行在 conversation turn gate API 和 conversation summary restore/coverage 测试失败；`make lint` 仍有其他 app/domain/Postgres 测试文件的 12 项 errcheck/staticcheck 告警，T11 本轮触及文件告警已清理。窗口验收受阻：隔离 `make pc` 已构建并打开登录页，但当前没有本地合成登录/Portal 服务可进入计划页；没有提交账号或数据。计划创建、手动触发、通知对账/推送和断线重启仍未实现，T11 保持未勾选。
- 本轮 PC Routine 写入切片（2026-12-14）：计划页新增单次/每日创建表单、运行和任务列表入口；不把 Routine 进度塞入对话。Portal 用 IndexedDB 在请求发送前保存 owner-scoped 请求编号与原始表单内容，遇到未知响应时保留请求并只允许用同一编号/载荷重试；服务端回包校验 Bot、Routine、运行状态，并只投影白名单摘要。前端 Routine API、组件、IndexedDB 定向测试共 27 项通过，`npm run typecheck` 与对应文件 ESLint 通过。
- 本轮受管创建/触发闭环（2026-12-14）：补齐 OpenMausBot 真实隔离子进程 HTTP E2E，覆盖单 Bot 创建、同请求重放不重复创建、变更载荷冲突、跨 Bot/过期版本拒绝、手动触发幂等以及运行记录可从 runtime 计划快照读取；同一临时数据目录下重启 runtime 后用原 request_id/body 重放，仍返回原计划/运行 ID 且快照中均只有一条记录。更新过期 E2E fixture，使其遵循 managed runtime 的严格请求合同。定向测试暴露 RoutineManager 边界未校验传入回执指纹是否对应本次方法载荷（HTTP 路由会重算指纹，但 manager 仍须自校验）；现对创建、手动运行均重算并拒绝不一致，补足幂等契约。验证：runtime `server/routines.test.ts` 与 `server/morde-managed-routines.e2e.test.ts` 共 232/232；Go `internal/app`、`internal/api`、`internal/gateway` Routine race tests 通过；Portal Routine 组件 10/10；runtime `pnpm typecheck`、Routine 局部 oxlint 与 Portal 测试文件 ESLint 通过。实际 Electron 中新建/触发、周期计划重启续跑、通知去重/推送尚未验收，T11 保持未勾选。

- OpenMausBot 计划重启恢复复验（2026-12-14）：`pnpm exec vitest run server/routines-startup.test.ts` 通过（1/1，真实隔离服务子进程与临时数据目录）。复验覆盖一次性计划到期、每分钟 cron 错过五分钟后只补一个 occurrence、手动排队任务、启动计划、运行中断后的等待委派恢复及后续 cron 排程；没有出现重复启动计划。由此关闭“runtime 周期计划进程重启恢复未验证”这一验证缺口。Morde-PC 写入回执对账、通知去重/推送、真实服务联调和完整 T11 仍未验收，T11 不勾选。

- PC Routine 页面 Electron 验收（2026-12-14）：`node --check scripts/smoke-portal-errors.cjs` 与 `npm run smoke:portal-errors` 通过；实际 Electron 使用隔离临时 profile 和仅回环的合成 API。页面完成每日计划创建、按版本暂停/启用、单次手动运行；任务链接进入 `/bot-tasks` 后在“运行中”组看到对应 `routine_run`。同一流程仍验证监控/任务 503 就地重试恢复、403 隐藏缓存且不提供无效重试。该结果验证 PC 交互和任务投影，不替代真实 Portal→server→runtime 联调、响应丢失对账、通知推送或完整 T11；T11 不勾选。
- Routine 通知投影与 PC 验收（2026-12-14）：新增按 Bot 领取的 PostgreSQL 扫描租约，只有已附着且健康的 OpenMausBot runtime 才读取运行快照；completed/failed 仅写入固定摘要，不保存计划提示词或运行输出。source outbox 按 Morde Bot + run ID 唯一去重，沿用站内通知处理链；通知 API 同时补齐监控及 Routine 事件映射。真实 Electron 在隔离 profile/loopback 合成 API 中读到“Bot 计划已完成/失败”通知标签。验证：临时本地 PostgreSQL 16 实例应用最新迁移后，扫描租约并发领取、过期回收/fencing 和重复运行通知单测通过；`go test -race ./internal/app ./internal/domain/notification ./internal/api ./internal/gateway -run 'OpenMausBotRoutine|RoutineRunSourceNotification|NotificationHTTPRoutesUseSessionAndSafeResponses|NotificationService' -count=1` 通过；Portal 通知测试 10/10、typecheck、ESLint、`build:pc`、实际 Electron `npm run smoke:portal-errors` 和 `git diff --check` 通过。该扫描器不会为通知启动未附着的 Bot runtime；真实 Portal→server→runtime 通知时序、runtime 未加载/服务重启后的恢复和 iOS/桌面推送未验证，T11 保持未勾选。

</details>

<a id="log-t12"></a>

<details>
<summary>T12 Bot 设置、技能、记忆、工具</summary>

T12（进行中：后端与 Portal 只读摘要已实现并经 Electron 合成 UI 验收；设置/技能/记忆写入及工具/连接器授权未接入；依赖 T03、T07）接入 Bot 技能、记忆、工具和设置

- 修改：Morde Bot 管理、`PersonalData.tsx`、`Connections.tsx`、iOS 设置及服务端受限适配。按本地上游 0.1.198 能力清单逐项接入可用的技能、Bot 记忆、模型/工具、连接器及触发配置；Morde 用户资料与 Bot 记忆保持来源和授权边界。
- 验收：在 Morde 中完成本地可用能力的查看、修改、授权、撤销并核对上游状态；列明各项“已接入并验证 / 受外部服务或许可限制 / 未接入”，不可因上游有代码就标为完成。
- 本轮实现与验证（2026-12-13）：新增 owner-scoped `GET /api/bots/{id}/settings-summary`，只读返回显示名、模型 ID、带 `origin=private` 标记的 Bot 自有 Skills、Memory 索引字节数及 T09/T10 工具依赖；Skills 来源不确定时返回空列表并标记不完整。Portal Bot 设置弹窗接入只读摘要，Morde 本地名称/简介编辑仍独立。定向后端 race tests、`go build ./...`、OpenAPI/YAML/格式检查通过；Portal 定向测试 24/24、typecheck 和 lint 通过。真实 Electron `make pc` 使用 loopback 合成服务登录 Alpha Bot，窗口无障碍树确认 `synthetic-model`、`synthetic-summary-skill · 已启用`、`2,048 B` 和 T09/T10 工具未接入说明均可读；fixture API 同步返回符合合同的数据。没有实现设置/技能/记忆写入、工具/连接器查看或授权/撤销，T12 保持未勾选。

</details>

<a id="log-t13"></a>

<details>
<summary>T13 项目共享与成员授权</summary>

T13（进行中：Portal 与 iOS 项目 Bot 操作已按 capability fail-closed；项目级实例授权、会话 API、成员审计仍未实现；依赖 T02–T04、T07）接通项目共享对话与 Bot 权限

- 修改：项目会话接口、项目/成员授权、实例映射以及 PC/iOS 项目页面。采用项目级隔离实例或经验证等效的隔离方式；区分消息发言人、项目成员权限与 Bot 实际执行身份，不共享个人记忆或个人实例。
- 验收：两个授权成员在同一项目看到同一会话且发言人正确；非成员、已撤权成员不能读取、发消息或审批；项目 Bot 无法访问其他项目或个人空间。隔离与审计未通过前，该入口保持不可用。
- 本轮安全增量（2026-12-13）：Portal 项目页仅在服务端声明 `openmausbot_project_conversation_v1` 后才显示/执行项目 Bot 对话相关动作，并在提交处理器再次校验 capability；能力缺失或未确认时创建、发送、重试、版本编辑、分叉和请求处理均拒绝。定向 Projects 测试 60/60、Portal typecheck 与差异检查通过。当前服务端未声明该 capability，也没有项目实例/成员身份映射、Bot thread 权限与审计，因此界面保持只读，T13 不勾选。
- iOS 安全增量（2026-12-13）：同一 capability 缺失或加载失败时，项目会话与 Bot Task 执行入口关闭；项目管理、成员、资源和工作项保持可用。项目消息、重试、分叉、审批/追问/停止及附件读取均受门控。Swift 测试 119/119、iPhone 18 Pro Simulator build 退出码 0。服务端没有声明该 capability，尚无项目隔离 API/审计，T13 仍不勾选。

</details>

<a id="log-t14"></a>

<details>
<summary>T14 附件、产物与语音</summary>

T14（transcript 消息字段白名单安全切片已完成；附件/产物/语音仍未接入；依赖 T04–T06、T10）接入附件、产物和语音等现有交互

- 修改：PC/iOS 消息输入、附件/产物展示与本地文件接口。按上游支持的类型映射上传、查看和结果；语音、预览及其他交互沿用 Morde 入口；未经接入的类型清楚提示。
- 验收：使用合成文件在本地完成附件和产物的发送、查看与权限拒绝；无文件或内容外发。测试语音和预览的可用/不可用状态，超过大小上限时清楚报告，不静默截断。
- 本轮只读审查（2026-12-13）：新 Bot PC/iOS 消息合同和 outbox 目前只有文本；旧 Morde 的附件、产物/下载和语音能力还在其他页面，不能视为已接到 OpenMausBot Bot 对话。主动附件上传还缺上游可识别的附件合同、消息绑定与幂等 outbox；产物需受限元数据和授权下载 API。Bot 读写工作区依赖 T10 的用户/Bot/会话/资源授权、撤权和隔离桥。可单独评估仅本地语音转文本，但当前识别数据边界未经核实。
- 本轮安全切片（2026-12-13）：`openmausbot_messages.go` 将 transcript 每条消息投影为有限 allowlist，只保留 `id`、`role`、`kind`、合法时间、有界文本和已验证的 options card；未知扩展字段、附件本机路径、`file://`/网络 URL 与敏感 canary 值均不返回，delivery 状态仍由 Morde 服务端注入。定向消息投影/delivery Go 单测与 `gofmt -d` 通过。没有附件上传、展示或下载功能，PC/iOS 对话仍仅支持文本，因此 T14 保持未勾选。

</details>

<a id="log-t15"></a>

<details>
<summary>T15 移除上游客户端和旧 Bot 入口</summary>

T15（已完成：公开通配代理、客户端 WebSocket 转发与上游界面打包入口已移除；Mac arm64 目录包和 DMG 内容扫描通过；新 Bot 到旧 DSH 对话入口已核对并封锁；DMG 未签名/公证；依赖 T05–T14）移除上游界面及旧 Bot 执行入口

- 修改：`web/portal/scripts/build-openmausbot.mjs`、上游 `vite.morde.config.ts`、仅供 iframe 使用的 bootstrap/Service Worker、客户端旧代理及相关测试；停止公开 `/api/bot-engine/*` 通配访问。清理旧 DSH 专属的路由和派发入口，但不按名称批量删除仍被平台功能依赖的代码。
- 验收：PC 产物不含上游客户端页面，Bot 能力仍由上游后端提供；旧执行链不能接收新 Bot 工作，直接访问通配代理被拒绝。保留上游后端实际依赖、Apache 许可和 NOTICE；`server/index.ts` 仍引用的 `src/lib/composer-attachments.ts` 等文件不能误删。
- 本轮实现与验证（2026-12-13）：移除公开 `/api/bot-engine/*` 通配路由、客户端凭据通配授权和 Portal WebSocket 转发，保留内部业务 API/SSE capability 校验及旧 Bot 对话写入拒绝保护；Electron builder 排除 `assets/openmausbot/**`，移除 Morde 专用 iframe bootstrap/worker 与未使用的 Vite embed 配置。定向 Go API 测试、Desktop Portal 测试 4/4、OpenAPI/schema 生成和 `git diff --check` 通过；`make pc` 成功构建并打开真实 Electron。此阶段尚未生成安装包；下方补齐了目录包与 DMG 扫描。

- 新增本地打包核验（2026-12-13）：先使用 electron-builder 生成 Mac arm64 解包目录包并扫描实际 Resources。portal/assets 下没有 openmausbot 子目录；app.asar 路径扫描未找到 OpenMausBot 前端资源、旧 bot-engine 页面或 Service Worker，仅保留 Morde 通用 embed-auth 入口。当时尚未生成 DMG；下方补充了后续 DMG 实际包扫描。旧 DSH 可达入口盘点仍待做；T15 不勾选。

- Mac arm64 DMG 核验（2026-12-13）：`./node_modules/.bin/electron-builder --config electron-builder.yml --mac dmg --arm64 --publish never` 成功，生成 158 MB 本地 DMG；复核 `hdiutil verify` checksum VALID。只读挂载实际安装器后，Resources 中没有 OpenMausBot 页面目录；`app.asar` 与 Portal bundle 没有上游 Bot 页面、旧 bot-engine、Service Worker 或 iframe 入口，通用 `morde-embed-auth` 仍保留；法律目录含 OpenMausBot LICENSE/NOTICE。DMG 未签名/公证（当前 builder identity 为 null）。

- 旧路由范围修正与审计（2026-12-13）：运行配置 `OpenMausBotMode: true` 启用旧 Bot 写入口保护。PC `/assistant` 使用 `BotAssistant`，iOS 当前聊天页使用 `MordeOpenMausBotRoom`；新 Bot 聊天调用 Morde `/api/bots/*`，服务端适配器再调用上游 OpenMausBot。公开 `/api/bot-engine/*` 通配路由不存在；旧个人/项目对话的发送、重试和变体 POST 由 `legacyBotMutationRoute` 返回 410。Morde 通用 `POST /api/tasks` 与项目 work-item Task 提交保留给非 Bot Task/Build 工作流，不作为 Bot 聊天入口。定向 Go 路由测试通过。此审计范围是新 Bot 可达的旧对话入口；保留的非 Bot Task/DSH 执行能力和旧对话读取/取消等 API 不宣称已全部删除。

</details>

<a id="log-t16"></a>

<details>
<summary>T16 PC 端到端与非 Bot 回归</summary>

T16（进行中：按用户要求仅验 PC 与必需服务端；T04 错误合同已修，桌面端恢复和最终集成回归待做；iOS/其他客户端延期；依赖本轮纳入范围的 T01–T15）完成 PC 回归与交付记录

- 修改：必要的定向测试、`docs/Morde2-OpenMausBot.md`、项目 README 和本清单状态；按 `server/AGENTS.md` 同步 OpenAPI、迁移、生成类型和受影响测试。
- 验收：在真实 `morde-pc` 与支撑它的服务端合成环境走 PC 范围内流程：两个用户隔离、两个 Bot 与多个会话、对话/任务分轨、委派/审批/停止、模型与资源权限状态。核对 PC 页面与设计稿布局、窄窗/桌面窗口、任务筛选及刘海入口；普通问答不依赖云电脑，未授权工具保持关闭。运行受影响的 Go/PC 检查及 `server/AGENTS.md` 要求的 lint、race、generate、隔离 PostgreSQL 集成检查；不得把本机替身结果说成真实服务通过。iOS/其他客户端不纳入本轮。
- PC 错误反馈专项修订（2026-12-14）：全局错误提示保留重试动作并适配窄窗/安全区；带恢复动作或页面上下文的错误留在对应内容旁，避免用户失去操作上下文。目标、计划和条件监控按资源分别提示读取/刷新失败，保留已有数据并重试失败页游标；Bot 聊天错误隐藏原始 API 内容，对发送结果未知的请求保留原幂等编号并先核对，避免重复提交；下载页去除重复网络提示。补充 `queue_full`、`idempotency_conflict` 和超时等可操作的中文错误说明。新增条件监控暂停/继续/停止的未知结果提示：按卡片锁住旧版本操作，只有重新读取成功后才解锁；合成“服务端已应用但回执丢失”用例通过。专项验证：目标/计划/监控 41/41、BotAssistant 69/69、公共错误组件与 Toast 32/32、Portal typecheck 和涉及页面的定向 ESLint 通过。完整 PC 集成回归与桌面恢复验收仍待做，T16 保持未勾选。
- 本轮集成补充（2026-12-14）：Morde API 与真实本地 Bot 子进程在回执丢失并重建服务后的消息投影/幂等恢复已通过隔离 PostgreSQL race E2E；`go test ./internal/app -count=1` 与启动器 7 项测试通过。该测试不覆盖 PC 窗口中的错误提示与恢复交互，也不替代 T16 其余多 Bot、审批/停止、窄窗/刘海和完整服务端检查，T16 不勾选。

- PC 错误反馈全量回归补充（2026-12-14）：登录/注册/改密、会话、工作区、审核、连接器、发布/评价等错误优先显示在对应表单、卡片或资源区域；可重试时复用同一幂等请求或先刷新权威状态，结果不确定时阻止盲目重复操作。重复全局 Toast 已从已修页面移除；未知 API/运行时错误统一映射为安全中文说明，隐藏连接串、凭据、本机路径和内部英文错误。浏览器实测：本地 Portal 服务不可用时首页显示“暂时无法连接服务”及返回/重试/前往登录；登录页以表单内提示说明网络中断和结果尚未确认。完整 Portal 测试 92 文件、1,581 项全通过；TypeScript typecheck、ESLint 和 PC production build 通过；全程只使用本地合成数据。Vite 构建仍提示 500 KB 以上 bundle，未影响产物生成。浏览器检查未连接支撑服务；实际 Electron 登录页的断网提示位置和文案另见下条。登录后页面真实服务端失败恢复、窄窗布局和 T16 完整流程仍待验收，因此 T16 不勾选。

- PC 错误提示位置与内容复核（2026-12-14）：全局错误卡固定在顶栏下方的独立布局行，不覆盖导航、页面操作或弹窗；通知中心只承载非错误状态通知，路由切换清除已过期错误。页面读取失败保留对应资源的说明和重试入口；条件监控不支持时提示检查服务端版本且不显示无效重试；任务列表区分网络失败与缓存数据可能过期；API 错误不暴露请求/追踪 ID。Toast、PortalLayout、条件监控、Bot 任务列表、Assistant 与公共错误映射的定向测试 7 文件、671 项通过；Portal typecheck、ESLint、`build:pc` 及 `git diff --check` 通过。实际 `morde-pc` 使用隔离临时数据目录，将服务设为本地不可达地址后，用合成表单值尝试登录；版本预检在发送账号前失败，表单按钮下方显示“无法确认 Morde 服务版本，请检查网络和服务地址后重试。未发送账号信息。”未输入真实凭据，也未连接真实服务。当前没有本地合成服务支持登录后页面的桌面实测，因此条件监控等页由测试覆盖，不能视为桌面端全流程验收；T16 保持未勾选。
- 本轮错误状态补强（2026-12-14）：Bot 任务错误区分网络中断、服务端故障、版本不支持和登录/读取权限失效；401/403 时不再展示缓存任务或提供无效重试，网络失败保留旧数据时明确标记其可能过期，按钮根据初次读取/刷新显示相应动作。条件监控保持资源内单条错误提示，不叠加全局重复 Toast。BotTasks、GoalsAndSchedules、PortalLayout、Toast 共 4 个测试文件 102/102 通过，Portal typecheck、ESLint、PC production build 通过；实际 Electron `smoke:notch` 在本机合成服务下通过刘海待处理图标/数量变化、请求列表、断线与恢复。该 smoke 未进入登录后的条件监控或任务页错误态，T16 仍需完成这些页面的真实 PC 合成服务验收。

- 错误提示位置与文案再修订（2026-12-14）：全局错误移入主内容的正常布局流，弹窗打开时放入标题下方的错误位；页面内错误卡收紧留白，窄窗边距与页面对齐。读取失败文案改为“无法读取资源 + 具体原因”，删除与旁侧重试按钮重复的通用“请稍后重试”，网络诊断仍保留；任务读取与 Bot 筛选同时失败且没有旧任务数据时只显示任务读取错误，避免第二条无帮助提示。5 个定向测试文件 86/86 通过，Portal typecheck、ESLint、`git diff --check` 通过；`make pc` 重新构建并启动成功。实际 Electron `morde-pc` 页面核验：条件监控显示页内错误“无法读取监控列表。服务暂时不可用。”并提供“重试读取监控”；任务侧栏同一故障只显示任务错误“无法读取任务列表。服务暂时不可用。”并提供“重新读取”，无重复全局浮层。当前本地支撑服务不可用，只验证失败态布局和恢复入口，未验证服务恢复后的成功重试及 T16 其他集成流程；T16 保持未勾选。
- 对话任务侧栏并发错误收敛（2026-12-14）：用户任务、当前会话任务、待处理任务、最近任务及任务进展同时读取失败时，侧栏合并为单条就地错误提示；仍按数据源提供独立重试入口，保留上次成功数据的提示，并过滤已选任务的重复详情错误。新增四类列表源同时失败、逐项恢复及任务进展重试标签回归。Assistant 全路由测试 569/569 通过，Portal typecheck 和涉及文件 ESLint 通过。当前 Electron 仍停留在条件监控页，本地 API 持续不可达，无法在实际 PC 中进入对话并注入多源失败；该侧栏视觉验收仍待完成，T16 保持未勾选。
- PC 错误归属与用户截图复核（2026-12-14）：截图显示条件监控区域已有“无法读取监控”错误时，顶栏还出现一条笼统的“目标或计划信息暂时无法读取”提示；该顶栏文案在当前 Portal 源码中未找到，条件监控本身也已将读取错误和对应重试放在监控列表旁。审查公共 `FloatingError` 后发现未显式标记为行内的页面错误会自动变成全局 Toast，造成位置脱离上下文并有重复风险。现改为 `FloatingError` 始终在所属页面/表单内容中显示，只有显式 `notify` 才创建全局动作提示；将工作区目录选择、项目名校验、revision 对比错误也明确放回关联控件旁，并增加不重复全局提示的回归。定向错误组件、条件监控、工作区测试 3 文件 116/116 通过；Portal typecheck、涉及文件 ESLint 和 `build:pc` 通过。构建仍有既存的 1 MB 主包体积警告。当时尚未进行隔离合成服务登录后的桌面复核；后续真实 Electron 验收确认最新构建没有重复全局提示，见“登录后错误提示 Electron 验收”。T16 保持未勾选。
- PC 错误反馈与未知结果恢复加固（2026-12-14）：Bot 对话的本机 outbox 读写失败改为输入区内提示，保留草稿、阻止发送/重试并禁止自动重放；目标和计划创建在请求发出前持久化账号专属原请求体与幂等身份，结果未知后跨页面恢复只能沿用同一请求，损坏记录及存储不可用时 fail-closed；Host/Workspace 恢复、通知已读和同步状态错误留在对应表单、卡片或内容区，并说明请求是否发出、提供可执行恢复动作，移除重复 Toast。目标/计划页同时按网络、服务端不支持和缓存过期分别给出提示及资源级重试。联合验证：9 个测试文件 230/230；Portal typecheck、全量 lint、`build:pc` 和 `git diff --check` 通过。构建主包约 1.084 MB，仍有 Vite 500 KB chunk 警告。隔离 Electron 仍停留在登录页且本地支撑 API 不可达，未做登录后真实 PC 视觉/交互验收；此处组件回归不能替代桌面验收，T16 保持未勾选。
- 登录后错误提示 Electron 验收（2026-12-14）：新增 `clients/desktop/harness/desktop/scripts/smoke-portal-errors.cjs`，通过独立临时用户目录和仅监听 `127.0.0.1` 的合成服务登录真实 Electron；条件监控 503 提示留在监控内容流，任务 503 留在任务侧栏。脚本断言三种错误态（监控 503、任务 503、任务 403）分别仅显示一条可访问错误，主内容全局错误行无重复提示；也确认服务端私有诊断不出现在界面、错误框位于所属内容区域。合成恢复后两处重试均清除错误；任务 403 时隐藏缓存标题且不出现无效重试。最新 `npm run smoke:portal-errors` 复验通过。首次重跑 `npm run smoke:notch` 曾因陈旧 Swift 产物未打开弹层；原因和复验结果见下条。错误提示专项验收已完成，整体 T16 仍因其他集成项未完成而不勾选。
- 刘海烟测复验（2026-12-14）：发现脚本会复用旧 Swift 二进制后，将 `smoke:notch` 改为先自动运行 `npm run build`，避免源码和原生辅助程序构建产物不一致。真实 `morde-pc` 在本机合成服务下通过图标点击、两 Bot 待处理计数、打开列表、数量从 2→1→0、服务断连显示 `!`、恢复及精确请求深链。复验还发现主进程残留的临时 `MORDE_TRACE` 日志调用了测试 mock 不支持的 Electron 方法；移除调试日志后桌面测试全套 `npm test` 334/334 通过，`npm run smoke:portal-errors` 也重新通过。T07a 仍不勾选：真断网、多显示器/无刘海回退、键盘与 VoiceOver 等矩阵尚未覆盖；整体 T16 也仍有其他 PC 集成项未完成。
- PC 错误栏内容与侧栏布局复核（2026-12-14）：Bot/会话列表错误改为资源专属、简洁安全的中文说明；网络/服务故障保留就地重试，服务端版本不支持时说明联系管理员且不提供无效重试。错误文字和按钮在窄侧栏上下排布，避免按钮挤压；空会话时隐藏尚未建立连接的实时状态。目标列表接口缺失与条件监控不支持新增回归。BotAssistant 与目标/计划定向测试 105/105 通过，Portal typecheck、定向 ESLint、`build:pc`、`make pc` 和 `git diff --check` 通过；Vite 仍提示主 bundle 超过 500 KB。实际 `morde-pc` 使用隔离数据目录和本地合成服务核验 Bot 列表 503：错误位于侧栏内，重试后仍在同一位置显示，没有重复全局 Toast；另有一个遗留的 PostgreSQL 包测试进程在清理时被中断，不计为通过。此处只验证失败态与重试入口，不代表完整 T16 或服务恢复后成功链路已验收，T16 保持未勾选。
- PC 截图错误提示复核续项（2026-12-14）：任务侧栏错误按网络、5xx 服务故障和服务端版本不支持分别给出安全中文说明；已有任务缓存时提示状态可能过期，不支持的接口不提供无效重试。重试期间明确显示读取状态，避免按钮消失后用户误以为无响应。目标/计划/监控错误按资源留在页面内容区；监控读取 503 的提示与重试保持相邻，不再由页面错误组件转成顶栏 Toast。当前源码与 Portal 构建产物均未找到截图里的两条旧文案。BotTasks 与 GoalsAndSchedules 定向测试 70/70、Portal typecheck、相关 ESLint、`build:pc` 和 `git diff --check` 通过；Vite 仍提示主 bundle 约 1.086 MB，超过 500 KB 建议值。本次曾观察到 Electron 留在登录页且本机 API 不可达；后续已用仅监听回环地址的合成服务登录真实 Electron 并完成错误态复核（见“登录后错误提示 Electron 验收”），因此原登录阻塞已关闭。整体 T16 因其他 PC 集成流程未完成仍保持未勾选。
- 本地 Electron 错误态续验（2026-12-14）：改用一次性 PostgreSQL 与本机合成账号启动 loopback Morde 服务，在真实 `morde-pc` 登录后观察 Bot 列表和任务侧栏均返回 503。两处错误分别留在对应侧栏，显示资源专属说明与重试入口；点击任务重试后仍在原位置，未出现顶栏重复 Toast。该验收服务没有注入 OpenMausBot 业务路由，因此只证明服务失败态的位置和重试反馈，不代表 Bot/会话/任务成功链路通过。原生验收进程最终以失败退出：没有完成对话回复、工作区和持久任务断言，且下载夹具产物缺失；不计为通过。随后已在合成账号下清除本机凭证并退出 Electron，临时 PostgreSQL 已停止；服务端撤销未能在临时服务关闭后确认，应用已将撤销标识留存在本机。T16 保持未勾选。
- 条件监控错误态桌面复核续项（2026-12-14）：修正“接口明确不支持”时仍可点击刷新/新建的问题；页面加载出 404 后，将提示“当前服务暂不支持条件监控，请联系管理员确认服务端版本。”留在条件监控内容区，刷新和新建按钮禁用并关联错误说明，不发起无效请求；已加载的缓存数据遇刷新失败时，错误提示前移到列表之前，说明数据可能过期并保留就地重试。定向测试 `GoalsAndSchedules.test.tsx` 59/59 通过；Portal typecheck、该页 ESLint、`build:pc`、完整 `make pc` 构建和 `git diff --check` 通过。实际 `morde-pc` 使用隔离临时用户目录和本机合成服务登录复核：截图显示单条页内错误、无顶栏重复 Toast，两个无效操作均禁用；此本机夹具未提供监控接口，因此该验收覆盖的是不支持态，不代表服务恢复重试或真实监控成功链路已通过。合成资料目录已清理，T16 保持未勾选。
- PC 错误反馈增量复核（2026-12-14）：收敛 Bot 与会话列表并发失败提示，避免任务侧栏重复展示 Bot 列表错误；Bot 列表返回 401/403 时隐藏缓存 Bot 名称、保留可访问的“全部任务”视图并取消无效重试。计划操作写入本机防重账本失败时改用安全文案，明确计划尚未提交，不暴露路径或存储诊断；目标/计划网络与 5xx 读取错误也不再重复显示“请重试”。7 个定向测试文件 188/188、Portal typecheck、相关 ESLint、`make pc` 和 `git diff --check` 通过。Vite 仍提示 Portal 主包约 1.088 MB，超过 500 KB 建议值。实际 `morde-pc` 使用隔离 `MORDE_TEST_USER_DATA` 启动；未登录时仅向不可达的 `127.0.0.1` 地址发起版本预检，登录卡片内显示“无法确认 Morde 服务版本，请检查网络和服务地址后重试。未发送账号信息。”，没有发送账号信息或连接真实服务。因本地无可登录的合成后端，本轮未进入 Bot/任务/目标等受登录保护页面；这些页面由定向测试覆盖，不能据此声称本轮完成了桌面端全流程验收。T16 保持未勾选。
- PC 错误提示全局复核续项（2026-12-14）：Portal 中 203 处页内错误组件调用分布在 33 个文件，统一经过共享内联样式；全局错误通知放在主导航下独立布局行。发现消息账本/版本账本读取、离线投递、PDF 提取、技能文件选择及计划时间校验会直接展示运行时异常，已改为使用安全错误映射，避免露出本地路径、凭据和底层诊断。五个实际存在的定向测试套件 667/667、Portal typecheck、相关 ESLint 和 Portal 生产构建通过；Vite 仍提示大包超过 500 KB。隔离 `morde-pc` 实测仅覆盖登录版本预检错误，未进入需登录的页面；Bot/任务/目标页面真实桌面错误态仍待本地合成服务验收，T16 保持未勾选。

- 本次错误提示复验（2026-12-14）：重新构建 Portal 后运行真实 Electron `npm run smoke:portal-errors`，条件监控与 Bot 任务 503 错误均留在对应内容区，无全局重复提示或服务端诊断泄露；恢复后就地重试成功清除错误，任务 403 隐藏缓存且不提供无效重试。Toast、FloatingError、GoalsAndSchedules、BotTasks 四个定向测试 86/86 通过，`npm run build:pc` 通过。该次复验覆盖当前源码与构建产物的登录后错误态，使用本机合成服务，不代表真实服务端或 T16 完整流程通过；构建仍有主 JS chunk 超过 500 KB 的提示。
- 本轮截图复核与任务错误文案去重（2026-12-14）：截图里的“目标或计划信息暂时无法读取”不在当前源码；用最新构建的真实 Electron 合成服务复验后，监控与任务 503 均只有一条上下文内错误，顶栏错误行无重复提示，重试恢复后就地清除；任务 403 隐藏缓存并移除无效重试。将任务读取 5xx 文案从重复的“任务列表暂不可用。任务服务暂时不可用。”收敛为“无法读取任务列表。服务暂时不可用。”，网络失败同样先说明读取对象再给出原因。BotTasks 14/14、Portal typecheck、相关 ESLint、`make pc` 构建及 `npm run smoke:portal-errors` 通过。Vite 仍有既存大包提示；T16 仍因其他 PC 集成项未完成而保持未勾选。

- 错误提示回归总复核（2026-12-14）：更新两条过期测试断言，使其匹配当前安全错误文案和发送恢复门槛；Portal 全量测试 93 文件/1,635 项通过，Electron harness 334/334、Portal typecheck 与定向 ESLint 通过。重新运行 `npm run build:pc` 后，真实 Electron `npm run smoke:portal-errors` 再次通过：监控/任务失败仅在各自内容区显示，重试成功后错误就地清除，403 不展示旧任务或无效重试；同一 smoke 还通过计划创建、暂停/启用、手动运行、任务投影与通知核对。该流程使用本机 loopback 合成服务，不代表真实服务端或完整 T16 通过。Vite 仍提示主 JS chunk 超过 500 KB；T16 因其余集成验收未完成，保持未勾选。

- PC 窄窗错误布局复验（2026-12-14）：将真实 Electron `smoke:portal-errors` 加入 1120、960、720、620 CSS px 窗口检查；各尺寸均验证监控错误与重试按钮完整留在内容区、错误不覆盖刷新/新建操作且页面没有横向溢出。本轮重新执行 `npm run build:pc`、Toast/FloatingError/GoalsAndSchedules 三个定向测试（72/72）、`node --check scripts/smoke-portal-errors.cjs` 和真实 Electron `npm run smoke:portal-errors`，均通过。截图中的笼统顶栏错误文案不在当前源码；实际监控/任务 503 均只显示一条对应资源的安全错误并可就地恢复。该夹具只使用 loopback 合成数据；构建仍提示主 JS chunk 超过 500 KB，其余多 Bot、断线恢复及权限集成验收仍未完成，T16 保持未勾选。

</details>

<a id="log-issues"></a>

<details>
<summary>问题记录与原验收分工</summary>

## 问题记录

### 2026-12-14 · T10 撤权后领取取消操作

临时 PostgreSQL 开启竞态检测时，工作区已更新到版本 1，原测试仍用版本 0 创建后续操作。旧版本应被拒绝。改为分别验证旧版本冲突和当前版本受理后，复现另一个问题。数据库已写入领取者，调用方却读到空领取者和尝试次数 0。已修复领取语句在同一快照重读原表的问题，改用更新语句的返回行。T10 的 PostgreSQL 取消队列已验证第二个工作进程不能重复领取、释放或结算他人操作。

### 此前审计记录

以下保留当时的现象和环境限制。桌面草稿、计划新建、固定版 lint、生成代码与隔离库测试的后续进度见[本轮复验](#local-verification)。未复验的场景仍按原限制处理。

1. PC `/assistant` 已切到 Morde 原生 Bot 页面；T05 主流程仍缺发送失败/断网恢复等边界验收。T15 已完成其新 Bot 入口与产物范围的核对；DMG 当前未签名/公证，旧非 Bot Task/DSH 能力继续保留。
2. **已修正**：反向代理实现位于 `server/internal/gateway/openmausbot_proxy.go`；`server/internal/api` 仅注册路由并调用受限服务，不持有 `ReverseProxy`。
3. 本副本 `runtime/openmausbot/AGENTS.md` 指向的 `docs/verification/README.md` 当前缺失；本地原上游副本另有 `OpenMausBot/docs/verification/README.md` 验证说明。实施时优先读取本地说明并使用隔离 fixture；PC 最终验收仍以实际 `morde-pc` 为准。
4. 上游云服务、企业许可、外部连接器和个别模型驱动的实际可用范围尚未验证。T09/T12 要记录条件；不能用缺少服务的假结果标记端到端通过。
5. T10 的 Morde MCP 路径已加拒绝保护；OpenMausBot 原生 host/file/shell 工具仍保持关闭。当前 POST broker 仅提供 file_read/file_list/file_find，依据 Morde 授权读取指定 Host/Workspace 最新已应用快照，不是直连 Host 文件系统，也不开放写入、shell、电脑或 UI 操作。资源生命周期审计和有效 per-send 凭据下的授权拒绝审计已局部实现；真实 Host admission、已派发 Host 操作取消/排空与结果对账、Host 侧拒绝审计及 OS 隔离仍缺失，全部完成并验收前不得开放副作用工具。
6. T09 曾因伪 session 被真实 PostgreSQL 账本拒绝；本轮已改为专用 Bot 身份并通过隔离完整链路。项目 Bot/预算、其他 CLI/driver、长任务续权及 dispatch 后持久恢复仍未完成。
7. T02 的实例健康检查已禁止 HTTP 重定向转发 capability，合成 307 重定向及 race 回归通过；但本机进程抢占端口后仍可能先收到实例凭据，尚缺服务端身份认证与 OS 级隔离。
8. 上游内部 Agent 工具可能被 Morde 通用 bridge gate 提前拒绝；计划、委派及长任务缺少可持续模型授权。以上为源码调用链分析，需在修复中以真实受管子进程、隔离账本和过期/撤权/重启场景验证。
9. **已修正**：T07 历史审批请求采用最多 25 页的有界扫描；本轮发现并修复游标曾错误取当前页最后一条、造成分页重叠的问题。现在使用最旧消息作为排他游标，并以完整 200 条消息页回归验证；已覆盖“未扫描完”与“完整历史中不存在”的不同结果。
10. PC 已移除将全账号 `sending` 无依据批量改为 `unknown` 的扫描，并收紧状态更新与发送前记录核验；本轮新增 `sendingAt` 让本地超时按本次尝试计时，旧版本缺少字段时仍保守按待核对处理。跨窗口最终恢复仍未解决。当前 `sending` 显示为“发送中或待核对”，崩溃后可在 2 分钟后提示核对，但没有只读回执查询；同一 origin/profile 的不同窗口共享 IndexedDB，不同 profile/设备必须依赖服务端持久幂等和权威对账。旧客户端固定打开 IndexedDB v1 且不遵守租约，升级方案须阻止混版写入。崩溃可能发生在服务端受理前、受理后或上游接收后，复用原 ID 的 POST 可能首次投递、也可能只返回既有状态，不能称为纯查询或保证最终送达。
11. PC 停止按钮原先依赖用户消息仍是最后活动节点，Bot 产生后续活动后可能消失；2026-12-14 PC 已改用 runtime guarded snapshot → owner-scoped delivery → `active_client_message_id`，并覆盖根消息被分页挤出时的标题栏 fallback。runtime 33 项、Go app/gateway/API 定向及 race 检查、Portal 72 项测试通过；本机 API 不可达，未做真实 Electron 点击验收。iOS 的入口可见性仍需按权威运行状态单独修复，本轮未改 iOS。
12. iOS 会话切换的旧消息/草稿串线及待发送回退已修复，并在隔离模拟器使用合成数据复验；创建 Bot/会话丢失回执后可能使用新幂等键重复创建，且 iOS 仅加载最近 100 条历史，仍需修复。
13. PC 长历史加载按钮、滚动位置和旧页失败重试已修复并由组件测试验证；审批结果未知现由 IndexedDB 在同源同账号范围内持久锁定，并在页面重挂载和服务端仍 pending 时保持不可重复提交；真实 Electron 双窗口/重启、跨设备对账及服务端持久幂等仍待验收。消息 delivery 查询已改为最多 200 条 active outbox + 当前最多 200 条 transcript receipts，不再扫描整条会话历史。选中 Bot/会话持久恢复和草稿串线已做组件级修复，真实 `morde-pc` 复验仍待补。
14. 本轮受限网络环境执行 Go `app`、`api`、`worker`、`gateway` race 检查：`app`、`api` 和 `gateway` 包通过，`worker` 全量未通过。允许临时目录 Unix socket 后，Guardian 与 Docker account 相关失败用例定向通过；quota socket 的目录 setgid 测试仍失败。隔离对照显示同一临时目录在 sandbox 外能保留 setgid，在 sandbox 内该位被清除；需在具备等效网络隔离且保留 setgid 的目标环境复验，不能算全量通过。固定版本 `make lint` 需离线缺失的 golangci-lint 2.15.0；本地 2.13.2 回退扫描当时为 0 项，但不等同固定版本检查。`go run` 形式的 `make generate` 在离线环境无法完成模块查询，已使用本机缓存的同版本 sqlc 1.31.1 在临时目录生成、同步模型并逐文件比较，结果无差异。
15. **模型能力不匹配已局部修复：**此前真实链路复现了纯文本模型因默认附带工具被网关拒绝；现在按用户下发已验证能力，纯文本模型可对话但不提供工具，未知能力默认关闭。运行中撤权、旧目录降级和支持工具模型已完成隔离链路回归；真实供应商、重启后的工具历史及跨进程探测竞态仍待验证。
16. iOS Bot 专用 Keychain 读取已区分失败与记录不存在，并用原子新增防覆盖；故障注入和 16 路合成并发新增已通过。读取后删除仍非跨进程原子操作，删除 OSStatus 未反馈；旧审批键无 Bot 身份时可能保守误锁，仍需处理。

### 审计问题的后续验收归属

| 归属任务 | 还要完成的修复与验证 |
| --- | --- |
| T02、T10 | 给 runtime 和子进程真正的 OS 隔离及对端身份认证；在已接入只读快照 broker 基础上完成 Host 副作用 admission、撤权/在途操作控制和审计，逐条验证 MCP、CLI、浏览器、连接器与其他启动路径不能绕过 |
| T03、T04 | 删除和配置跨 Morde/上游的写入可对账；消息派发用持久身份与并发栅栏，回执未知不得盲目重发；历史消息和投递查询有界且不丢正文 |
| T05、T06、T07 | PC/iOS 的草稿、消息、待发送与账号切换不串线；运行中的停止入口以权威运行状态为准；审批结果未知跨切换和重启仍可核对；在真实客户端分别验证 |
| T07、T08 | 历史审批请求不受最近 200 条限制；处理过期或权限变化时不能误操作；多 Bot 委派和停止以实际执行结果为准 |
| T09、T11 | 在隔离真实账本验证 Bot 运行身份、模型预算、撤权与首轮并发；补齐长任务、模型结果恢复、计划/委派和多轮调用，不能用替身代替完整链路 |
| T12–T16 | 补齐模型、技能、记忆、附件、计划、通知、项目与非 Bot 功能；固定上游源码版本，完成四端、故障注入、备份恢复和容量验证，记录未满足的环境条件 |

</details>
