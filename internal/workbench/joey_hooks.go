package workbench

// Cage-Joey seams in the upstream workbench files. Each upstream file keeps a
// single call or field that points here, so upstream changes rebase cleanly:
//
//   - server.go: Server embeds joeyServerState, serve() calls startJoeyLoops
//     and wires desktop.onActive, handler() calls registerJoeyRoutes and asks
//     joeyPublicAPI / joeyClientShellAPI / joeyBootstrapAPI about paths.
//   - desktop_gateway.go: desktopGateway.onActive, notified from commit().
//
// The features themselves live in session_sync.go, joymaas_auth*.go and
// joymaas_membership.go.

import (
	"net/http"

	"github.com/Lee-xeo/Claude-Cage/internal/remotehost"
)

// joeyServerState is embedded in Server; its fields are promoted, so the
// feature files use s.sessionSync, s.joyMaasAuth and s.joyMaasMembership.
type joeyServerState struct {
	sessionSync       sessionSyncService
	joyMaasAuth       joyMaasAuthState
	joyMaasMembership joyMaasMembershipState
	joeyProxyRecovery joeyProxyRecoveryState
}

// startJoeyLoops starts the background work of a workload-serving controller.
func (s *Server) startJoeyLoops(workload bool, done <-chan struct{}) {
	if !workload {
		return
	}
	s.startJoeyCloudUpgradeNetwork()
	go s.runSessionSyncLoop(done)
	go s.runJoyMaasMembershipLoop(done)
	go s.runJoeyProxyRecoveryLoop(done)
	s.startJoeyProjectRecovery()
}

// joeyRouter is what handler() registers routes on; an interface so the hook
// does not depend on the concrete upstream mux type.
type joeyRouter interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

func (s *Server) registerJoeyRoutes(mux joeyRouter) {
	mux.HandleFunc("GET /api/session-sync", s.getSessionSync)
	mux.HandleFunc("PUT /api/session-sync", s.putSessionSync)
	mux.HandleFunc("PUT /api/session-sync/auth", s.putSessionSyncAuth)
	mux.HandleFunc("POST /api/session-sync/run", s.runSessionSyncNow)
	mux.HandleFunc("GET /api/joymaas/membership", s.getJoyMaasMembership)
	mux.HandleFunc("POST /api/joymaas/membership/sync", s.syncJoyMaasMembershipNow)
	mux.HandleFunc("POST /api/joymaas/membership/accounts/{id}/password/reveal", s.revealJoyMaasMembershipPassword)
	mux.HandleFunc("GET /api/joymaas/membership/accounts/{id}/totp", s.getJoyMaasMembershipTOTP)
	mux.HandleFunc("GET /api/client/joymaas-auth", s.getJoyMaasAuth)
	mux.HandleFunc("POST /api/client/joymaas-auth/start", s.startJoyMaasAuth)
	mux.HandleFunc("POST /api/client/joymaas-auth/cancel", s.cancelJoyMaasAuth)
	mux.HandleFunc("GET /api/client/joymaas-auth/callback", s.callbackJoyMaasAuth)
}

const joyMaasAuthCallbackPath = "/api/client/joymaas-auth/callback"

// joeyPublicAPI reports API paths reached without the workbench session
// cookie: the JoyMaaS browser redirect carries its own one-time state.
func joeyPublicAPI(path string) bool {
	return path == joyMaasAuthCallbackPath
}

// joeyClientShellAPI reports API paths that belong to this computer and use
// local session authentication even while an SSH workload is selected.
func joeyClientShellAPI(path string) bool {
	switch path {
	case "/api/client/joymaas-auth", "/api/client/joymaas-auth/start", "/api/client/joymaas-auth/cancel", joyMaasAuthCallbackPath:
		return true
	}
	return false
}

// joeyBootstrapAPI reports API paths the desktop gateway calls before the
// account is unlocked.
func joeyBootstrapAPI(path string) bool {
	return path == "/api/session-sync/auth"
}

// notifyActive tells the fork that a new desktop target became active.
func (d *desktopGateway) notifyActive(t *desktopTarget) {
	if d.onActive == nil {
		return
	}
	if session, err := t.acquire(); err == nil && session != nil {
		go d.onActive(session)
	}
}

// activeSession returns the SSH session of the active workload, or nil when
// the local controller is active or nothing is connected.
func (g *remoteGateway) activeSession() (*remotehost.Session, error) {
	if g.desktop != nil {
		g.desktop.mu.RLock()
		active := g.desktop.active
		g.desktop.mu.RUnlock()
		if active == nil {
			return nil, nil
		}
		return active.acquire()
	}
	snap := g.manager.Snapshot()
	if snap.State != "connected" || snap.ConnectionID == "" {
		return nil, nil
	}
	return g.manager.Acquire(snap.ConnectionID)
}
