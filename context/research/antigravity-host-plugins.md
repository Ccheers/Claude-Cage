# Cage 主机插件与 Antigravity MCP 复用研究

> 研究日期：2026-12-11；代码基线：本地 HEAD `99f485b4`。方法：只读仓库代码及测试源码，查阅 Google 官方文档与发布数据；未运行测试、启动客户端或写入任何运行配置。下文将源码和官方文档确认的行为与待验证方案分开。

## 1. 结论

- **Cage 给 Claude 的不是宿主机插件目录，而是一个名为 `computer` 的 MCP 服务。** Cage 本身加载、运行、筛选并审批插件，通过经认证的 SSH 反向转发让环境内的客户端调用。Claude Code 直接走 Streamable HTTP；Claude Desktop 用本地 stdio relay 转到同一个 HTTP 服务。
- **Cage 环境内的 Antigravity App、独立 Antigravity IDE 与 `agy` CLI 可以按协议复用同一个 MCP 服务，但本仓库当前没有为它们自动注册。** 三端在同一运行用户下以 `~/.gemini/config/mcp_config.json` 为通用全局配置入口；首选是将 Cage 回环端点登记为普通 MCP，不修改 Antigravity 运行时，不关闭任一侧审批，不把插件代码和密钥复制到项目目录。这是技术可行性判断，不是实机通过的结论。
- **`agy acp` 是编辑器承载 Antigravity agent 的另一种入口，不是给 App/CLI 装插件的前置条件。** 先验证 CLI 全局配置；只有要由编辑器按会话注入 MCP 时，才验证 ACP 的 HTTP 能力和进程模式。

## 2. Cage 如何把插件交给 Claude

调用链：**环境内 Claude → `computer` → SSH 反向转发 → Cage 主机上的 MCP bridge → Cage 审批/授权检查 → 插件进程 → MCP 结果**。

| 层 | 源码确认的行为 | 关键位置 |
|---|---|---|
| 发现与启动 | 从 `<Cage profile>/plugins/<name>/plugin.json` 发现插件。`kind: host` 的 MCP 命令在 Cage 主机运行；`kind: guest` 另走客机启动路径。工作台 `views`、`desktopApps` 与 MCP 是不同贡献点；没有 MCP 命令的桌面应用安装插件不会因此产生 MCP 工具。插件可单独停用；有项目依赖的主机进程可按 `${PROJECT_DIR}` 使用当前共享项目的宿主路径。 | [`manifest.go`](../../internal/hostbridge/manifest.go) `Contributes`、`ServerCommand`；[`external.go`](../../internal/hostbridge/external.go) `LoadPlugins`、`open`；[`host_tools_guest.go`](../../internal/workbench/host_tools_guest.go) `guestPluginCommand` |
| 聚合和转发 | Cage 作为 stdio MCP 客户端连接插件、发现工具和 prompts，筛掉不提供给模型的工具；多插件及可选内置 `commands` 聚合到一个无状态 Streamable HTTP 服务。主机只监听随机回环端口，校验 Bearer token。SSH 把客机内 `127.0.0.1:18962` 转到该服务；支持账号桌面的部署还建立 `/run/host-tools/mcp.sock`，供独立网络命名空间访问同一认证服务。 | [`external.go`](../../internal/hostbridge/external.go) `Register`、`ModelTools`；[`bridge.go`](../../internal/hostbridge/bridge.go) `Start`、`authorize`；[`host_tools.go`](../../internal/workbench/host_tools.go) `startHostTools`、`prepareHostToolsForward` |
| Claude Code 配置 | `writeHostToolsConfigMode` 经 SSH stdin 下发脚本和认证信息。脚本把 `mcpServers.computer` 按 Claude HTTP 形状（`type: "http"`、`url`、`headers`）登记到客机 `~/.claude.json`、`~/.local/share/workbench/claude-accounts/*/config/.claude.json`（兼容旧数据目录 `cage`）与 `~/.local/share/desktop-profiles/*/code/.claude.json`。 | [`host_tools.go`](../../internal/workbench/host_tools.go) `hostToolsEntry`、`writeHostToolsConfigMode`；[`host_tools_config.py`](../../internal/workbench/host_tools_config.py) `profile_files`、`configure` |
| Claude Desktop 配置 | 在 `~/.config/Claude/` 和 `~/.local/share/desktop-profiles/*/data/` 下对应的 `claude_desktop_config.json` 登记一个 `/usr/bin/python3` stdio server。脚本放在 `~/.local/share/mcp-relay/relay.py`，端点与认证头放在单独的私有配置 `~/.config/mcp-relay/computer.json`，relay 将 JSON-RPC 转成 HTTP。Cage 在启动、定期刷新及 Claude Desktop 启动前同步；关闭总开关时移除识别为自身的登记。 | [`host_tools_config.py`](../../internal/workbench/host_tools_config.py) `desktop_config_dirs`、`relay_files`、`configure`、`unconfigure`；[`host_tools_relay.py`](../../internal/workbench/host_tools_relay.py) `Relay`；[`host_tools.go`](../../internal/workbench/host_tools.go) `syncHostToolsConfigNow`、`refreshHostToolsConfig`、`removeHostToolsConfig` |
| 授权 | Bearer 认证只准许客户端访问桥，不替代逐次工具审批。主机插件以宿主用户权限执行；默认询问，可按插件保留「始终允许」，新增权限会使已有授权不再覆盖，敏感工具可强制每次询问。Cage 授权不是按 MCP 客户端区分的；复用现有桥时，已有按插件记录的允许状态仍可能适用。 | [`external.go`](../../internal/hostbridge/external.go) `run`；[`host_tools_approval.go`](../../internal/workbench/host_tools_approval.go) `approveTool`、`decideWithRequest`；[`host_tools_grants.go`](../../internal/workbench/host_tools_grants.go)；[插件与插件市场](../../docs/guide/plugins.md) |

远程部署还要区分两条路径：[远程插件同步](../../internal/workbench/remote_plugin_sync.go)把兼容插件同步到运行 Cage 的远程主机，在那里执行，不同步本机授权或密钥；[客户端反向桥接](../../internal/workbench/remote_plugin_bridge.go)则把明确共享的本机工具临时登记到远程 `computer`，调用经已认证的桌面连接回到本机审批/执行，断开自动收回。如果 Antigravity 客户端登记的是这个远程 Cage 环境的 `computer`，协议上可使用其当前暴露的工具，不需要再建第二条反向桥。这不等同于 Google 托管的 Remote Agents。

## 3. Antigravity 能接什么

| 客户端 | 官方配置入口 | 对 Cage 的含义 |
|---|---|---|
| **Antigravity App**（独立桌面客户端） | **Customizations → Installed → MCP Servers → Copy Config File Path**；用实际路径核实客机进程读取的文件。 | Cage 市场的 `antigravity-app` 是安装/运行 Google 桌面程序的 `guest` 插件，不是桥接器。当前代码只维护基于 Google Hub 渠道的安装、更新和桌面会话，未给 App 写 MCP；App 在环境用户的 HOME 下启动。 |
| **Antigravity IDE**（独立编辑器） | Agent 侧栏 **MCP Servers → Manage MCP Servers → View raw config**；官方给出 `~/.gemini/config/mcp_config.json` 和 `<workspace>/.agents/mcp_config.json`。 | 若单独安装到同一 Cage 环境，使用同样的 MCP 登记；不要把现有 `antigravity-app` 当成 IDE 安装器。 |
| **Antigravity CLI**（`agy`，亦称 agy-cli） | `/mcp` 检查连接，`agy mcp` 管理全局配置；可读取全局和工作区配置，也可从已启用的 Antigravity 插件加载 MCP。 | 不依赖桌面 App 或 ACP；在 Cage 环境内运行即可用同一回环端点，前提是有效 HOME、网络命名空间和认证匹配。 |
| **`agy acp`** | 外部编辑器启动 `agy acp`，以 stdio JSON-RPC 对话，CLI 提供 agent、登录与设置；这层 stdio 是 ACP，不是 MCP relay。 | 先验证 `agy` 的全局 MCP 配置在 ACP 会话内可用。针对**编辑器传入的 HTTP MCP**，[Google 的 ACP 编辑器指南](https://antigravity.google/docs/ide/extensions/acp/)仍指明使用 `--process-per-session`；不能据此把全局登记也判为需要该开关。默认单进程模式的编辑器注入行为应以实际 `agy` 版本、`initialize` 声明的能力及会话验证为准，本次未证实可用。 |

证据：[Google 产品目录](https://antigravity.google/product/)、[Google MCP 文档：各客户端配置入口及权限](https://antigravity.google/docs/mcp/)、[Google Customize discovery：共享目录](https://antigravity.google/docs/customization-discovery/)、[Google ACP 快速开始](https://antigravity.google/docs/cli/acp/)；Cage 侧见 [`desktop_app_sources.go`](../../internal/workbench/desktop_app_sources.go)、[`desktop_apps.go`](../../internal/workbench/desktop_apps.go) `runDesktopAppSession`、[`linux-app-desktop.sh`](../../internal/workbench/linux-app-desktop.sh) 及[使用指南](../../docs/guide/plugins.md#在环境中运行其他桌面应用)。

**协议与格式。** 官方 `mcpServers` 配置支持自定义 `headers`，Streamable HTTP 使用 `serverUrl`（`url` 也是别名）。不要照抄 Claude 的 `type: "http"` 作为必填字段，也不要用旧 HTTP+SSE 的 `sseUrl`/`httpUrl`。官方权限文档指出未配置的 MCP 工具默认 **Ask**；仍应尊重用户和组织的权限策略。[Google MCP 文档](https://antigravity.google/docs/mcp/#mcp-configuration-properties)

**版本口径。** [Google Releases API](https://antigravity.google/api/releases.json) 在研究日公开列出 App `2.39.0`（2026-12-08）、IDE `2.10.0`（2026-12-04）、CLI `1.5.16`（2026-11-24）；但[官方 CLI 安装器](https://antigravity.google/cli/install.sh)实际读取的 [Linux amd64](https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json) 与 [Linux arm64](https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_arm64.json) 更新清单都返回 `1.5.29`。更新清单未标发布日期，不能用公开 Changelog 版本或安装渠道版本代替实机 `agy --version`。

### 可复用和不可复用的内容

- **直接复用：Cage 已暴露的 MCP 工具。** 让现有 Cage bridge 继续处理插件生命周期、宿主路径、密钥、启停和审批。不要在 Antigravity 里直接重跑 Cage 主机插件的 `command`：在客机会拿不到宿主能力，在主机会脱离 Cage 审批。Claude 的 `/mcp__computer__…` 菜单、提示模板或结果渲染不是跨客户端契约，不能用它们作为成功标准。
- **可移植内容：MCP server 实现和符合规范的 `SKILL.md`。** App、IDE、CLI 支持 Antigravity 原生插件：工作区 `.agents/plugins/`、全局 `~/.gemini/config/plugins/`；原生插件使用 `plugin.json` 或 `.antigravity-plugin/plugin.json`，可带 `mcp_config.json` 和 `skills/`。三端也有共享 skills 路径 `.agents/skills/`、`~/.gemini/config/skills/`，但兼容路径和优先级随客户端不同。Google 的 Claude Code 迁移功能面向 Claude 原生配置/插件，不等于理解 Cage 的 `plugin.json` 或共享宿主权限。只为接 Cage 的 MCP 时无需封装 Antigravity 插件。[Plugins](https://antigravity.google/docs/plugins/) · [Build plugins](https://antigravity.google/docs/build-plugins/) · [Agent Skills](https://antigravity.google/docs/skills/) · [Migrate from Claude Code](https://antigravity.google/docs/migration/claude-code/)
- **不随桥迁移：Cage 沙箱侧栏 `views`、`desktopApps`、URI handler、Cage 插件设置/密钥与授权记录。** App 支持标准 MCP Apps 的交互式 UI；Cage 工作台的扩展视图不是 MCP Apps 资源，不能直接显示。IDE/CLI 应按普通 MCP 工具结果处理。Google 托管 Remote Agents 不继承本地 `stdio` 插件，客机回环地址也不是 Google 云服务可达的地址；不要为此公开桥。[MCP Apps](https://antigravity.google/docs/mcp-apps/) · [Plugins：Remote Agents](https://antigravity.google/docs/plugins/#remote-agents) · [Cage 插件开发规范](../../docs/plugins.md)

## 4. 建议方案与验证边界

**首选：先验证普通 MCP，再做显式启用的配置适配。** 下例仅表示客机内 `~/.gemini/config/mcp_config.json` 需要合并的结构；不用于覆盖整个文件，也不要把实际令牌填进研究笔记或工作区：

```json
{
  "mcpServers": {
    "computer": {
      "serverUrl": "http://127.0.0.1:18962/",
      "headers": {
        "Authorization": "Bearer <Cage 管理的桥接令牌>"
      }
    }
  }
}
```

1. **先限定客户端和凭据范围。** 在同一客机用户、网络命名空间下，先用隔离环境中的 CLI，再用 App 界面的 **Copy Config File Path** 确认有效路径，必要时加入独立 IDE。全局配置意味着同一用户下其他 Antigravity 工作区也能发现该服务，应明确告知用户；工作区配置不应承载真实 Bearer，尤其不能落入共享/受版本控制目录。宿主原生 App/CLI 的 `127.0.0.1:18962` 不是客机回环，不能直接套用配置。若端点不可达，先确认网络命名空间；Unix socket 或受控 stdio relay 仅是另行验证的备选，不放宽任何网络策略。现有 Python relay 使用 HTTP URL，不能直接假设它支持 Unix socket。
2. **产品化只加配置适配，不改桥或客户端权限。** 参照 `applyHostToolsConfig` 的生命周期，新增 fork 自有适配代码，只在用户明确开启后合并 Antigravity 的 `mcpServers`。保留未知字段与用户自建服务；遇同名冲突保留用户项并提示。以私有文件权限、原子写入、并发变更检测和精确归属记录处理增删，只撤销 Cage 仍拥有的条目；遇到无效 JSON、符号链接或越出预期 HOME 的路径应停止写入。令牌走现有受控交付渠道，不走命令行参数、日志或工作区文件。将同步错误与 Claude 路径隔离，不因为 Antigravity 配置冲突而停掉共享桥。若未来需要触碰上游文件，按 [FORK 规则](../FORK.md)使用单行接缝并登记。还应确认审批文案不会把来自 Antigravity 的调用误称为 Claude；当前共享桥不区分客户端，不能靠服务名推断调用者，也不能顺带新增全局「始终允许」。
3. **后续实机验收。** 记录 App/IDE 构建与 `agy --version`，用只有只读工具的测试配置（例如仓库自带 [`clock`](../../internal/hostbridge/catalog/clock/plugin.json)，先关闭内置 `commands` 等非验证工具）确认发现、列工具、真实调用及结果；验证 Google 默认 Ask、Cage 拒绝/允许、无效令牌，停用和撤销后用户的其他 MCP 配置不变。分别核对默认客机桌面与可能存在的独立命名空间。若将来确需 ACP，再按实际版本分别验证全局配置继承、编辑器注入、默认与 `--process-per-session` 模式，不把 ACP 验证变成 App/CLI 接入的依赖。

**本次没有实施上述方案。** 已确认的是仓库调用链及 Google 文档描述的配置/协议；客机内 App 和 CLI 对回环 HTTP、自定义认证头、工具列表和双层审批的完整运行结果，及 ACP 默认进程模式，均未做实机验证。
