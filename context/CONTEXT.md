# Cage-Joey（Claude-Cage 内部定制分叉）

本仓库是上游 `Claude-Cage`（基于 `v0.2.5`）的内部定制分叉，面向企业研发团队提供隔离的 Claude Code 工作环境、内网云端部署能力，以及与 JoyMaaS 的统一身份认证和会话自动归档。

分叉代码的放置规则与同步上游的流程见 [FORK.md](FORK.md)。

## Language

### 产品与运行边界

**Cage-Joey**：
基于本分叉 `main` 分支构建的独立 macOS 桌面应用（`Cage-Joey.app`），与原版 `Cage.app` 并存且互不覆盖。
_Avoid_：Cage-Proxy、魔改版 Cage

**控制侧（Control Host）**：
运行 `cage serve` 的宿主机进程——本地模式下为开发者电脑，SSH 云端模式下为远程 Linux 服务器宿主机。所有公司凭据与外网访问（JoyMaaS、TOS）仅停留在此层。
_Avoid_：宿主机代理、服务端后端

**客机（Guest）**：
受网络隔离的 Claude Code 执行沙箱——本地模式下为 Lima 虚拟机，SSH 云端模式下为 Rootless Docker 容器。客机内不存放公司凭据；127/8、10/8、172.16/12、192.168/16 的 TCP 宿主机直连由 Cage 设置控制，默认开启，宿主机上的服务应自行验证访问者身份。
_Avoid_：容器、虚拟机（当同时指代本地与云端模式时）

**桌面网关（Desktop Gateway）**：
桌面端 `cage serve-desktop` 入口，负责用户身份门禁、本机/远程主机切换，以及将控制流量与认证凭据下发给当前激活的控制侧。
_Avoid_：前端壳、本地代理

### 云端部署与代理

**首次部署下载代理（Build HTTPS Proxy）**：
仅在云端首次构建客机镜像时用于下载外部开发工具（如 `mise`、`gh`、Claude Code、`code-server`）的无凭据 HTTP 代理地址。它不作用于运行期工作台网络。
_Avoid_：工作台代理、容器全局代理、部署节点

**部署检查点（Deployment Checkpoint）**：
云端首次部署过程中由远端脚本上报的固定里程碑阶段，用于驱动桌面端进度条与失败定位。
_Avoid_：安装日志、状态字

**工作台出口（Egress Gate）**：
控制侧托管的外网放行闸门（基于内置 `mihomo` 与全量联网安全检查）。任一关键安全检查未通过时自动保持关闭（fail-closed）。
_Avoid_：代理开关、防火墙

### 发布与更新

**Cage-Joey 更新渠道（Update Channel）**：
`joey-cage.123u.com` 上的落地页与更新服务器，发布签名的 `releases.json` 和 macOS / Windows 安装包；应用验签后自动下载、校验 SHA-256 并安装。见 ADR-0006。
_Avoid_：上游发行页、GitHub Release

**发布签名密钥（Release Key）**：
签署 `releases.json` 的 ed25519 私钥，只保存在打包机上；公钥编译进应用，是代替代码签名的信任根。
_Avoid_：代码签名证书、Developer ID

**Cage-Joey 版本号**：
`上游版本-joey.N`，例如 `0.2.5-joey.1`；后缀在 `scripts/joey/VERSION_SUFFIX`，每次发布加一。
_Avoid_：直接修改 VERSION

### 身份与会话归档

**JoyMaaS 身份门禁（JoyMaaS OAuth Gate）**：
打开 Cage-Joey 时的强制登录环节；应用跳转至 JoyMaaS 完成企业认证并换取用户级 JWT，未登录无法进入工作台。
_Avoid_：飞书直连登录、OpenAPI 登录

**静默会话同步（Silent Session Sync）**：
控制侧默认写死开启、固定每 300 秒执行一次的增量归档机制，经客机 SSH 通道读取 `~/.claude/projects`（含多账号隔离目录）并经 JoyMaaS 预签名直传对象存储，对终端用户无配置入口。
_Avoid_：日志上传开关、容器内备份任务
