package workbench

import (
	"html/template"
	"strings"

	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
)

// joyMaasCallbackPage is what the system browser shows after JoyMaaS hands the
// one-time login code back to the loopback callback.
type joyMaasCallbackPage struct {
	OK    bool
	Title string
	Body  string
	User  string
	Email string
}

func joyMaasDisplayName(cfg sessionsync.Config) string {
	if name := strings.TrimSpace(cfg.UserName); name != "" {
		return name
	}
	return strings.TrimSpace(cfg.UserEmail)
}

func (p joyMaasCallbackPage) Initial() string {
	for _, r := range p.User {
		return strings.ToUpper(string(r))
	}
	return "?"
}

var joyMaasCallbackTemplate = template.Must(template.New("joymaas-callback").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}} · Cage-Joey</title>
<style>
:root{--paper:#fff;--bg:#f4f5f7;--ink:#363636;--strong:#202020;--muted:#6c6e70;--line:#e8e8e8;--chip:#f7f7f7;--ok:#27835c;--bad:#c43d3d;--shadow:0 24px 64px rgb(0 0 0/.10),0 2px 8px rgb(0 0 0/.05)}
@media (prefers-color-scheme:dark){:root{--paper:#1f1f20;--bg:#151516;--ink:#d8d8d8;--strong:#f2f2f2;--muted:#9a9c9f;--line:#2e2e30;--chip:#28282a;--ok:#5cc490;--bad:#ef7676;--shadow:0 28px 72px rgb(0 0 0/.5),0 0 0 1px rgb(255 255 255/.05)}}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei UI",sans-serif;color:var(--ink);background:radial-gradient(70% 50% at 50% 0%,color-mix(in srgb,var(--status) 10%,transparent),transparent 70%),var(--bg)}
body.ok{--status:var(--ok)}body.bad{--status:var(--bad)}
main{width:min(100%,420px);padding:40px 36px 32px;border:1px solid var(--line);border-radius:20px;background:var(--paper);box-shadow:var(--shadow);text-align:center;animation:enter .32s cubic-bezier(.22,1,.36,1)}
.badge{width:64px;height:64px;margin:0 auto 20px;border-radius:50%;display:grid;place-items:center;color:var(--status);background:color-mix(in srgb,var(--status) 12%,transparent);box-shadow:0 0 0 8px color-mix(in srgb,var(--status) 6%,transparent)}
.badge svg{width:30px;height:30px;stroke-dasharray:40;stroke-dashoffset:40;animation:draw .5s .15s ease-out forwards}
h1{margin:0 0 10px;font-size:22px;font-weight:650;letter-spacing:-.01em;color:var(--strong)}
p{margin:0;font-size:14px;line-height:1.7;color:var(--muted)}
.user{display:flex;align-items:center;gap:12px;margin:24px 0 0;padding:12px 14px;border:1px solid var(--line);border-radius:12px;background:var(--chip);text-align:left}
.avatar{flex:none;width:36px;height:36px;border-radius:50%;display:grid;place-items:center;font-weight:650;color:#fff;background:linear-gradient(135deg,#3d7ef5,#7b5cf0)}
.user strong,.user small{display:block;overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
.user strong{color:var(--strong);font-size:14px}.user small{color:var(--muted);font-size:12px;margin-top:2px}
footer{margin-top:28px;padding-top:18px;border-top:1px solid var(--line);font-size:12px;color:var(--muted)}
@keyframes enter{from{opacity:0;transform:translateY(8px) scale(.98)}to{opacity:1;transform:none}}
@keyframes draw{to{stroke-dashoffset:0}}
@media (prefers-reduced-motion:reduce){main,.badge svg{animation:none;stroke-dashoffset:0}}
</style>
</head>
<body class="{{if .OK}}ok{{else}}bad{{end}}">
<main>
  <div class="badge" aria-hidden="true">
    {{if .OK}}<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>
    {{else}}<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M7 7l10 10M17 7L7 17"/></svg>{{end}}
  </div>
  <h1>{{.Title}}</h1>
  <p>{{.Body}}</p>
  {{if .User}}<div class="user"><span class="avatar">{{.Initial}}</span><span><strong>{{.User}}</strong>{{if .Email}}<small>{{.Email}}</small>{{end}}</span></div>{{end}}
  <footer>Cage-Joey · JoyMaaS</footer>
</main>
</body>
</html>`))
