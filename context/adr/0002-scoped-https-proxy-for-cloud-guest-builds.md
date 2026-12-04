---
status: accepted
date: 2026-12-04
---

# 云端构建下载代理仅作用域限定于工具安装子进程

云端首次部署构建客机镜像时，若配置了 `build_https_proxy`（或远端 `~/.config/cage/build-https-proxy`），`build-guest.sh` 仅在 `docker exec --env HTTPS_PROXY --env https_proxy` 执行工具安装脚本时注入该代理，不写入容器环境变量元数据、不修改 Docker daemon、不干扰 HTTP APT 镜像测速，也不影响运行期工作台代理。

## Considered Options

- **写入 Docker daemon 或容器全局 `ENV`**：会把企业内网构建代理固化到最终镜像和运行期环境中，违反 Cage 的网络隔离和防凭据/内网信息泄漏约束。
- **通过宿主机监听脚本抢写容器配置**：存在竞态条件且难以维护。
- **仅在 `docker exec` 工具安装进程传参，且仅接受无凭据的 `http://host:port`（采纳）**：安装完成后容器镜像保持纯净，不留任何内网代理痕迹。

## Consequences

- 通过 `docker inspect` 查看构建容器元数据时，会显示未配置 HTTPS 代理；这是刻意设计，排查代理是否生效需检查工具安装子进程环境或下载日志。
- 相关实现见提交 `4d9f01a`、`745b11f`。
