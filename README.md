# Morde

> **Morde2 当前阶段：PC 端先行。**用户界面基于 Morde 原生工作台，Bot 的会话、模型驱动、工具调用与委派交给 OpenMausBot 后端；Morde 负责身份、授权、项目和平台资源，不嵌入上游客户端，也不维护第二套 Bot 执行循环。对话和任务是两条独立的信息轨道：对话正文只放消息；任务页与会话工作区显示 OpenMausBot 任务记录，只用“运行中 / 已结束”两类并将运行中置顶，“已结束”不代表成功。主窗口收起后，macOS 刘海左侧显示单个 Morde 图标和待处理数量；真实 Electron 合成服务 smoke 已验证图标点击、事项列表、数量变化、断连提示和恢复。多显示器、辅助功能、真实服务及整体端到端体验仍待验收。错误提示贴近对应表单、列表或资源区域，使用安全中文说明；只在可安全恢复时提供重试，并避免重复全局提示。以[最新 PC 端设计稿](docs/Morde2-PC端功能设计稿.html)、[后端对接方案](docs/Morde2客户端对接OpenMausBot后端设计.md)和[实施任务清单](docs/Morde2对接OpenMausBot后端实施任务todo清单文档.md)为准；状态证据见[接入现状](docs/Morde2-OpenMausBot.md)。本阶段只实施 PC，iOS 与管理端不在本次验收范围。

[简体中文](README.md) | [English](README.en.md) | [日本語](README.ja.md)

![Morde 多端 AI 工作平台概念图](images/readme/morde-cover.png)

<div align="center">

**把复杂工作交给 Morde，把注意力留给重要决定。**

服务端 · iOS 端 · PC 端 · 后台 Web 端

</div>

## 产品定位

**Morde 是承载 Bot 与产研工作的桌面工作台。** 产品经理、设计师和工程师说清想要的结果和不能碰的边界后，可在 Morde 中选择 Bot、查看对话与任务，并在授权范围内处理需要本人决定的事项。Bot 的执行由 OpenMausBot 后端负责；界面把执行记录、待处理决策和可核验结果分别呈现。

### 用户能感受到的四件事

1. **听得懂，也敢提醒。** Morde 结合项目上下文、历史决策和你的偏好理解需求。低风险、可逆的细节，说明假设后先做；发现要求冲突、事实有误，或一个歧义会改变结果时，给出理由，只问那个关键问题。
2. **对话、任务、决策各有入口。** 对话页保留消息上下文；任务页集中查看跨 Bot 的运行中和已结束记录；待处理页集中呈现审批与追问。Bot 执行状态不会混进聊天正文，任务结果是否已验证也会单独说明。
3. **能从想法走到交付。** 产品经理和设计师可以从需求、原型或验收标准出发，交出团队愿意审的代码改动：范围清楚、符合项目约定、有测试、能复核。工程师继续掌握关键架构、合并和发布决定。
4. **合作越久，重复交代越少。** 把确认过的项目约定、常用命令和验收流程沉淀成可查看、可修改的工作流。下次自动复用适用规则，发现它过时或与新需求冲突时就指出来，不把一次性的指令当成长期偏好。

### 信任怎么做出来

- **Skills 教它怎么做。** 把工程经验写成可复用的方法，例如修缺陷先复现，再做最小修复，最后跑回归。
- **架构让它做得对。** 工作区边界明确，工具有清晰输入和回执，测试可重复，任务中断能续做。高风险动作停在审批前，不靠提示词约束。
- **Harness 证明它做到了。** 测试证据绑定最终候选版本，结果回到原对话，明确区分「已修改」「已验证」「未验证」。卡住时先交付可用部分，说明原因和下一步。

**晚上把任务交给 Morde，第二天打开原对话，你能不能不用翻日志，就知道它交付了什么、凭什么可信、还有哪件事需要你决定？**

首批用「一个含糊需求变成可验收改动」和「一个真实缺陷从复现到验证」检验这个体验，再扩展更多场景。

> **Morde2 PC 项目状态：持续开发中。** 当前重点是用 Morde 原生 PC 页面接入 OpenMausBot，并保留非 Bot 的项目、电脑、工作区和资源能力。合成服务已经覆盖部分 Bot、会话、消息、审批、追问和停止交互；真实 OpenMausBot、资源副作用授权、断线/进程恢复和整体端到端体验仍待验收。实施状态以[本阶段 TODO](docs/Morde2对接OpenMausBot后端实施任务todo清单文档.md)为准，不能把设计稿或合成数据当作真实服务验证。

## 四个产品端

| 产品组成 | 职责与实现 |
| --- | --- |
| **PC 端** | 当前实施端。目标是在 `morde-pc` 保留 Morde 桌面工作台，并按最新设计提供对话、任务、Bot、项目、待处理、计划、资源与设置入口。 |
| **iOS 端** | 仓库保留既有 iOS 原生工程；本阶段不继续改造或验收该端。 |
| **后台 Web 端** | 管理用户与注册审核、云端电脑、工作区、模型、配置、用量和审计等，使用统一服务端和权限体系。 |
| **服务端** | Morde Go 服务提供账号、权限、项目、资源、任务投影和 OpenMausBot 适配接口；OpenMausBot 负责 Bot 执行与会话数据。PostgreSQL、Host Runtime 与 Workspace 同步组件支撑 Morde 平台能力。 |

仓库中的云端运行环境、云端电脑工作台及共享界面代码是产品实现组成，不另构成产品端。当前只推进 PC；iOS 和后台 Web 的既有代码保留，但不代表它们已按 Morde2 设计完成改造。

## 能力概览

### 对话、任务与待处理

- **对话：** PC 对话页负责 Bot/会话选择、消息历史和输入；任务进度、委派记录与结果卡不插入消息正文。消息和审批请求由 Morde API 绑定到对应用户、Bot、会话和请求；运行中的停止入口以服务端确认的当前请求为准，长历史分页时仍可找到。
- **任务：** 独立任务页和对话工作区使用 OpenMausBot 的普通任务、Bot 委派及计划运行数据。列表只显示“运行中”和“已结束”，运行中置顶；等待状态并入运行中，未核验的上游结束状态不能显示为成功。
- **待处理：** 待处理页和刘海弹出列表提供审批、追问的入口。操作结果未知时保留本机操作锁并重新读取服务端状态；未知或特殊请求类型不提供未经支持的操作。
- **多 Bot 协作：** 由 OpenMausBot 执行 Bot 与委派工作；Morde 负责呈现账号范围任务和关联入口。真实上游协作、断线恢复及跨端一致性仍待验收。

### 云端电脑与工具

- **云端电脑与工作区：** 已有 Host 创建、管理和网关访问，以及包含远程桌面、终端、文件和 VS Code 等入口的 Workbench；Workspace 数据与 Host 生命周期分离。
- **工具与模型：** Bot 的模型驱动和工具调用由 OpenMausBot 完成；Morde 只通过受限适配层提供已授权能力。当前已接入读取指定 Host/Workspace 最新快照的工具，写入、终端和界面操作仍须通过单独授权与隔离验收后才可开放。
- **个人工作空间：** 仓库中已有个人资料、记忆、动态、灵感、资源库、目标、计划与通知等页面或服务端能力。Morde 将继续围绕 Muse 式的个人化、自动化、技能、连接器与产物体验完善整合，具体覆盖范围以实现和验收为准。
- **授权与管理：** 用户、会话、任务和电脑的访问遵循现有权限边界；操作审批、审计记录和凭据管理由相应服务与客户端共同处理。

## 体验预览

第一行的 PC 用户端与后台 Web 截图来自本地演示模式，展示当前页面和模拟数据；第二行是 AI 助手与 iOS 的设计示意。它们不代表真实任务已经执行或功能已经验收。

<table>
  <tr>
    <td align="center"><img src="images/readme/pc-mock.png" alt="PC 用户端本地演示" /><br /><strong>PC 用户端 · 本地演示</strong></td>
    <td align="center"><img src="images/readme/admin-mock.png" alt="管理后台本地演示" /><br /><strong>管理后台 · 本地演示</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="images/readme/ai-assistant.png" alt="AI 助手对话设计示意" /><br /><strong>AI 助手 · 设计示意</strong></td>
    <td align="center"><img src="images/readme/ios-design.png" width="240" alt="iOS 客户端目标设计示意" /><br /><strong>iOS 客户端 · 目标设计示意</strong></td>
  </tr>
</table>

Morde2 PC 当前权威视觉与交互参考是[PC 端功能设计稿](docs/Morde2-PC端功能设计稿.html)。其他图片是既有项目示意，不代表当前 PC 页面或已交付功能：[旧 PC 工作台](images/readme/pc-workspace.png) · [云端电脑](images/readme/cloud-computer.png) · [iOS 设计稿](docs/设计图/Morde-nanoMuse融合后iOS手机端目标态设计稿.html)。

## 系统架构

```mermaid
flowchart TB
    User[用户] --> PC[PC 端（Electron 与用户界面）]
    User --> IOS[iOS 端]
    Admin[管理员] --> Console[后台 Web 端]
    PC --> Server[Morde 服务端]
    IOS --> Server
    Console --> Server
    Server --> DB[(PostgreSQL)]
    Server --> Adapter[OpenMausBot 适配与权限校验]
    Adapter --> OMB[OpenMausBot 后端：Bot、会话、执行与委派]
    OMB --> Model[模型 / 上游驱动]
    OMB --> Tools[受控工具调用]
    Tools --> Adapter
    Server --> Host[Host Runtime / 云端电脑]
    Host --> Workspace[Workspace]
```

Bot 执行以 **OpenMausBot** 为后端事实源，Morde 不实现并行 Bot 循环。Morde 保留用户身份、项目与资源授权、客户端投影和非 Bot 工作台；Bot 访问 Host/Workspace 必须经过适配层再次校验。现有 DSH 代码属于仓库历史运行组件，不是本阶段 Morde2 Bot 的执行后端。

**技术构成：** Electron、React、TypeScript · Go、PostgreSQL · OpenMausBot · MCP · Docker、OpenSandbox、runsc。iOS 工程及 DSH 相关代码保留在仓库中，但不属于当前 PC 对接阶段的验收范围。

## Morde2 PC 阶段

当前按[PC 设计稿](docs/Morde2-PC端功能设计稿.html)交付 **Morde PC 界面 + OpenMausBot 后端接入**：

1. **工作台导航：** 对话、任务、Bot、项目、待处理、计划、资源和设置维持清晰的独立入口；PC 对话区采用会话列表、消息区和可选工作区的桌面布局。
2. **对话和任务分轨：** 对话只显示消息；任务页与对话工作区显示 Bot 任务列表。任务按 OpenMausBot 数据投影，只分运行中和已结束，运行中排序靠前，结束但未核验不标为成功。
3. **待处理与刘海：** 审批/追问需绑定精确请求并重新核对；结果未知时不能重复提交。主窗口收起后，刘海左侧单个 Morde 图标显示待处理数量，点击查看事项。
4. **安全接入：** Bot 默认没有资源权限；用户选择 Host/Workspace 后按读取、写入、终端、界面操作分别授权。未通过隔离、撤权和审计验收的副作用工具保持关闭。
5. **非 Bot 能力：** 保留 Morde 的项目、云电脑、Workspace、文件、计划和通知等平台能力；逐项以本地设计、既有规则和当前验收结果为准。
6. **错误与反馈：** 字段校验贴近输入项；列表和资源读取失败留在所属内容区。错误说明隐藏内部诊断，重试须符合操作幂等与状态核对要求；不叠加重复的全局提示。

以上是本阶段目标与验收边界，不表示整项 TODO 已完成。真实上游、异常恢复、跨窗口/跨端对账、Host 副作用工具及全套 PC 页面仍按具体条目验证；在验收记录中明确区分合成 UI、代码测试和真实环境结果。

## 仓库结构

| 路径 | 内容 |
| --- | --- |
| [`clients/desktop/`](clients/desktop/) · [`web/portal/`](web/portal/) | PC 客户端、本地桥接、PC 用户界面及后台 Web 页面 |
| [`clients/nanoMuse/`](clients/nanoMuse/) | iOS 原生工程 |
| [`web/workbench/`](web/workbench/) | PC 与 iOS 共用的云端电脑工作台 |
| [`server/`](server/) · [`runtime/openmausbot/`](runtime/openmausbot/) | Morde Go API/权限适配与 OpenMausBot 后端服务代码 |
| [`runtime/morde-cloud-runtime/`](runtime/morde-cloud-runtime/) | 仓库中既有 DSH 云端运行组件；不是当前 Morde2 PC Bot 执行后端 |
| [`runtime/morde-runtime/`](runtime/morde-runtime/) · [`runtime/morde-sync/`](runtime/morde-sync/) | Host Runtime 与 Workspace 同步引擎 |
| [`images/`](images/) · [`deploy/`](deploy/) | 运行环境镜像与部署配置 |
| [`docs/`](docs/) · [`examples/`](examples/) | 设计、实施与验收文档，以及接入示例 |

## 开发与部署

### 本地预览 PC 用户界面和后台 Web

使用 Node.js 24，在仓库根目录执行：

```sh
npm --prefix web/portal ci
VITE_MOCK_API=1 npm --prefix web/portal run dev
```

打开 `http://127.0.0.1:5173/` 预览 PC 端用户界面，或打开 `http://127.0.0.1:5173/admin/login` 预览后台 Web。浏览器预览只是 PC 用户界面的开发方式，不代表另有 Web 用户端。本地演示账号和密码均为 `demo`。演示模式使用模拟数据，不连接真实 AI 或云端电脑。

### 继续开发

- **iOS：** 需要 macOS 和 Xcode；工程入口、构建与签名说明见 [iOS 开发文档](clients/nanoMuse/docs/ios.md)。
- **服务端与部署：** 目标环境及其 Docker、runsc、网络、存储和安全前置条件见[单机部署指南](deploy/single/README.md)。OpenMausBot 与 Morde 的适配方式、权限边界及未完成项见[对接设计](docs/Morde2客户端对接OpenMausBot后端设计.md)和[实施 TODO](docs/Morde2对接OpenMausBot后端实施任务todo清单文档.md)；旧 DSH 运行包文档仅描述历史组件。
- **接口与协作：** HTTP 接口以 [OpenAPI 契约](server/openapi/portal.yaml)为准；后端开发约定见 [server/AGENTS.md](server/AGENTS.md)，MCP 接入参考 [Agent 示例](examples/agent/README.md)。
