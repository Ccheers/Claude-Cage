# joey-cage-site · Cage-Joey 落地页与更新服务器

生产入口 `https://joey-cage.123u.com`，只有生产环境。一个 Nginx 镜像同时提供：

| 路径 | 内容 |
| --- | --- |
| `/` | 落地页（`web/`），下载卡片读取下面的发布清单 |
| `/releases/releases.json` | GitHub 兼容格式的发布清单，只含一个版本，`no-cache` |
| `/releases/releases.json.sig` | 清单的 ed25519 签名（base64），`no-cache` |
| `/releases/v<版本>/Cage-<版本>-macos-arm64.dmg` | macOS（Apple 芯片）安装包，首装与自动更新共用 |
| `/releases/v<版本>/Cage-<版本>-windows-amd64-setup.exe` | Windows x64 安装包 |
| `/healthz` | 存活探针 |

安装包随镜像发布，不依赖对象存储；回滚就是重新部署旧镜像 tag。设计见 [ADR-0006](../../context/adr/0006-cage-joey-update-channel.md)。

## 客户端如何更新

1. 应用定期请求 `releases.json` 和 `.sig`，用内置公钥（`internal/appupdate/joey_channel.go`）验签，失败即拒绝。
2. 找到比当前更高的版本后提示用户；用户确认后下载对应平台的安装包（支持断点续传），核对清单里的 SHA-256。
3. 原生更新器（`desktop/JoeyUpdates.swift`、`desktop/windows/JoeyUpdates.cs`）不再要求 Apple / Authenticode 签名，而是核对应用身份、版本、架构后替换，失败时回滚。

只有 `0.2.5-joey.1` 及以后、按本流程打包的版本带更新渠道；更早的开发包需要手动覆盖安装一次。

## 发布签名密钥

```bash
node scripts/release-key.mjs keygen   # 只在首次执行，已存在会拒绝覆盖
node scripts/release-key.mjs public   # 打印公钥，应等于 joey_channel.go 中的 joeyReleasePublicKey
```

私钥在打包机的 `~/.config/cage-joey/release-ed25519.pem`（可用 `CAGE_JOEY_RELEASE_KEY` 指定），权限 0600。**务必离线备份**：丢失后已安装的客户端无法再验证任何更新，所有人都要手动安装带新公钥的版本。不要把私钥放进仓库、镜像或 CI 日志。

## 发布新版本

在打包 Mac 上，于仓库根目录执行：

```bash
# 1. 版本号加一：scripts/joey/VERSION_SUFFIX，例如 joey.1 → joey.2，然后提交
# 2. 打包两个平台并签名暂存到 deploy/joey-cage-site/releases/
bash .agents/skills/cage-joey-packaging/scripts/package-cage-joey.sh release
# 3. 本机预览（可选）
make -C deploy/joey-cage-site image TAG=preview
docker run --rm -p 4173:80 harbor.123u.com/aigc/joey-cage-site:preview   # http://127.0.0.1:4173
# 4. 推镜像并部署到生产（会把新版推给所有用户）
make -C deploy/joey-cage-site docker-allx deploy
```

也可以对已有安装包单独暂存：`make -C deploy/joey-cage-site release VERSION=0.2.5-joey.2 MAC=… WINDOWS=…`。只暂存一个平台时，另一平台在该版本不可下载、也不会更新。

## 部署

| 项目 | 值 |
| --- | --- |
| 镜像 | `harbor.123u.com/aigc/joey-cage-site:<版本>-<时间戳>` |
| Helm release / Namespace | `joey-cage-site` / `joey-cage`（集群 `ai-vc-sh-prod`） |
| Ingress class | `kong` + `ip-restriction` 内网白名单，HTTPS 由集群入口 CLB 终止 |
| 副本 | 2 |

上线前准备：

1. Harbor 中准备 `aigc/joey-cage-site` 镜像仓库。
2. `joey-cage.123u.com` 的 DNS 指向集群入口，并在 CLB 上配置该域名证书。
3. 生产覆盖文件：`cp conf/prod/joey_cage_site.yaml.example conf/prod/joey_cage_site.yaml` 并填写拉取凭据（该文件已被 gitignore）。CD 检测到它才加载。

部署默认使用 `$HOME/.kube/ai-vc-sh-prod.kubeconfig`，可用 `CODO_vc_sh_aigc_prod_kubeconfig` 覆盖。CD 等待就绪，失败自动回滚，超时 10 分钟（镜像含安装包，拉取较慢）。

`ci/build_joey_cage_site.sh` 用于在流水线中从已暂存的 `releases/` 构建推送镜像（需 `CODO_HARBOR_USER`、`CODO_HARBOR_PASSWORD`）。安装包本身只能在打包 Mac 上构建和签名。

## 检查与回滚

```bash
make -C deploy/joey-cage-site test   # 暂存与签名脚本测试
make -C deploy/joey-cage-site lint   # 脚本语法与 Helm 模板
curl -fsS https://joey-cage.123u.com/healthz
curl -fsS https://joey-cage.123u.com/releases/releases.json
```

回滚：`make -C deploy/joey-cage-site deploy TAG=<旧镜像tag>`，或 `helm rollback joey-cage-site <revision> -n joey-cage --wait`。注意客户端只会升级、不会降级：已经装上新版的用户不受回滚影响，回滚只阻止尚未更新的用户拿到新版。
