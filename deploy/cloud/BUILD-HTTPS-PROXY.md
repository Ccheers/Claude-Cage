# 用 HTTP 代理下载构建工具（Cage-Joey）

> Cage-Joey 分叉独有的功能，上游 [README](README.md) 中没有这一节。

如果服务器的构建容器无法直连 GitHub Release 等 HTTPS 下载源，在点击「部署并连接」前，以部署时使用的 SSH 用户登录目标服务器，配置一个构建容器可访问的 HTTP 代理：

```sh
umask 077
proxy_dir="${XDG_CONFIG_HOME:-$HOME/.config}/cage"
mkdir -p "$proxy_dir"
printf '%s\n' 'http://proxy.example.com:3128' > "$proxy_dir/build-https-proxy"
```

将示例换成实际的无凭据 `http://主机:端口` 地址，主机使用域名或 IPv4。手动运行 `build-guest.sh` 时也可用非空的 `CAGE_BUILD_HTTPS_PROXY` 覆盖此文件。文件为空或不存在时沿用原来的下载方式；修改或清空后从下一轮构建生效，不会更改进行中的部署。

代理仅作为 `HTTPS_PROXY` / `https_proxy` 传给 guest 的工具安装进程，不写入镜像环境。此选项不代理宿主下载 Docker、Docker 拉取基础镜像、HTTP Debian 软件源或环境部署后的日常流量，也不替代工作台中的代理设置。

桌面端「SSH 主机」表单中的「首次部署下载代理（可选）」会在部署时作为同一份代理传给远端，优先于服务器上的文件。实现位于 `deploy/cloud/joey-build-guest.sh`，设计见 [ADR-0002](../../context/adr/0002-scoped-https-proxy-for-cloud-guest-builds.md)。
