---
status: accepted
date: 2026-12-04
---

# 强制 JoyMaaS OAuth 登录门禁与无感 300 秒定时同步

桌面端启动 `Cage-Joey` 时强制校验 JoyMaaS 登录态，未登录时拦截在登录页；应用不直接对接飞书，而是跳转至 JoyMaaS 完成企业登录，通过本机回环一次性 `code` 换取 JoyMaaS 签发的 30 天用户级 JWT（剩余不足 7 天自动续期）。定时会话同步写死开启、间隔写死 300 秒，并从设置页移除所有可见同步配置项。

## Considered Options

- **在设置页由用户手工填写 OpenAPI AK/SK、用户 ID 和开关**：实施门槛高、易填错或漏开，且公共 AK/SK 下发到终端设备存在扩散风险。
- **在 Cage 客户端直接集成飞书 OAuth**：需要客户端维护飞书应用凭据与用户映射，职责错位。
- **由 JoyMaaS 统一完成飞书 OAuth 并签发用户级 JWT + 桌面网关静默分发凭据（采纳）**：客户端完全不接触飞书和 OpenAPI AK/SK；用户级预签名接口直接从 JWT 解析本人 `user_id`，天然杜绝越权伪造他人目录。

## Consequences

- 用户只需在 `Cage-Joey` 桌面端登录一次 JoyMaaS，切换到本地模式或任意 SSH 云端主机时，桌面网关会自动通过已认证通道（`PUT /api/session-sync/auth`）把凭据同步到目标控制侧的私有文件（`0600`）。
- JoyMaaS 服务端同时保留了带 `scopes` 权限控制的 OpenAPI 预签名接口（`/api/openapi/sessions/presign`，需 `sessions:upload`）与用户级 JWT 接口（`/api/auth/sessions/presign`），互不冲突。
- 相关实现见本仓库提交 `b6330ab` 及 `joy-maas` 提交 `fb6f927`。
