package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
	"go.yaml.in/yaml/v3"
)

const (
	joyMaasProxySourceID     = "joymaas-membership"
	joyMaasProxySourceName   = "JoyMaaS 托管代理"
	joyMaasMembershipFile    = "joymaas-membership.json"
	joyMaasSyncInterval      = 5 * time.Minute
	joyMaasSyncCheckInterval = 15 * time.Second
)

type joyMaasMembershipState struct {
	mu      sync.Mutex
	syncing bool
	cache   *joyMaasMembershipCache
}

// joyMaasMembershipCache is persisted privately (0600) on the control host.
// It NEVER stores proxy credentials or account passwords.
type joyMaasMembershipCache struct {
	Version       string                          `json:"version"`
	SyncedAt      time.Time                       `json:"synced_at,omitempty"`
	LastError     string                          `json:"last_error,omitempty"`
	DefaultNodeID string                          `json:"default_node_id,omitempty"`
	AppliedProxy  bool                            `json:"applied_proxy"`
	Accounts      []sessionsync.MembershipAccount `json:"accounts"`
}

func (s *Server) joyMaasMembershipCachePath() string {
	return filepath.Join(s.profile, joyMaasMembershipFile)
}

func (s *Server) loadJoyMaasMembershipCache() joyMaasMembershipCache {
	s.joyMaasMembership.mu.Lock()
	defer s.joyMaasMembership.mu.Unlock()
	if s.joyMaasMembership.cache != nil {
		cp := *s.joyMaasMembership.cache
		cp.Accounts = append([]sessionsync.MembershipAccount(nil), s.joyMaasMembership.cache.Accounts...)
		return cp
	}
	var loaded joyMaasMembershipCache
	if b, err := os.ReadFile(s.joyMaasMembershipCachePath()); err == nil {
		if json.Unmarshal(b, &loaded) == nil {
			if loaded.Accounts == nil {
				loaded.Accounts = []sessionsync.MembershipAccount{}
			}
			s.joyMaasMembership.cache = &loaded
			cp := loaded
			cp.Accounts = append([]sessionsync.MembershipAccount(nil), loaded.Accounts...)
			return cp
		}
	}
	loaded.Accounts = []sessionsync.MembershipAccount{}
	return loaded
}

func (s *Server) saveJoyMaasMembershipCache(c joyMaasMembershipCache) {
	if c.Accounts == nil {
		c.Accounts = []sessionsync.MembershipAccount{}
	}
	// Guarantee no proxy credentials are ever written to this cache file.
	sanitized := make([]sessionsync.MembershipAccount, len(c.Accounts))
	for i, acc := range c.Accounts {
		acc.Proxy = acc.Proxy.Sanitized()
		sanitized[i] = acc
	}
	c.Accounts = sanitized

	s.joyMaasMembership.mu.Lock()
	cp := c
	cp.Accounts = append([]sessionsync.MembershipAccount(nil), sanitized...)
	s.joyMaasMembership.cache = &cp
	s.joyMaasMembership.mu.Unlock()

	if data, err := json.MarshalIndent(c, "", "  "); err == nil {
		_ = managedproxy.Write(s.joyMaasMembershipCachePath(), data)
	}
}

type builtJoyMaasProxies struct {
	yamlData        []byte
	nodeNameByProxy map[int64]string
	defaultProxyID  int64
	proxyCount      int
}

// buildJoyMaasMihomoYAML converts user-assigned HTTP/HTTPS/SOCKS5 proxies into
// standard Mihomo YAML, deduplicated by proxy ID and sorted deterministically.
// Default exit priority: first enabled Claude account with a proxy (by account ID asc),
// falling back to the first enabled account of any type with a proxy (by account ID asc).
func buildJoyMaasMihomoYAML(accounts []sessionsync.MembershipAccount) (builtJoyMaasProxies, error) {
	sortedAccounts := append([]sessionsync.MembershipAccount(nil), accounts...)
	sort.Slice(sortedAccounts, func(i, j int) bool { return sortedAccounts[i].ID < sortedAccounts[j].ID })

	unique := make(map[int64]*sessionsync.MembershipProxy)
	var defaultClaudeProxy int64
	var defaultAnyProxy int64
	for _, acc := range sortedAccounts {
		if !acc.Enabled || acc.Proxy == nil || acc.Proxy.ID <= 0 {
			continue
		}
		if _, exists := unique[acc.Proxy.ID]; !exists {
			unique[acc.Proxy.ID] = acc.Proxy
		}
		if defaultAnyProxy == 0 {
			defaultAnyProxy = acc.Proxy.ID
		}
		if defaultClaudeProxy == 0 && strings.EqualFold(acc.AccountType, "claude") {
			defaultClaudeProxy = acc.Proxy.ID
		}
	}

	out := builtJoyMaasProxies{
		nodeNameByProxy: make(map[int64]string, len(unique)),
		defaultProxyID:  defaultClaudeProxy,
		proxyCount:      len(unique),
	}
	if out.defaultProxyID == 0 {
		out.defaultProxyID = defaultAnyProxy
	}
	if len(unique) == 0 {
		return out, nil
	}

	proxyIDs := make([]int64, 0, len(unique))
	for id := range unique {
		proxyIDs = append(proxyIDs, id)
	}
	sort.Slice(proxyIDs, func(i, j int) bool { return proxyIDs[i] < proxyIDs[j] })

	proxies := make([]map[string]any, 0, len(proxyIDs))
	for _, pid := range proxyIDs {
		p := unique[pid]
		scheme := strings.ToLower(strings.TrimSpace(p.Scheme))
		nodeType := ""
		tlsFlag := false
		defaultPort := 0
		switch scheme {
		case "http":
			nodeType = "http"
			defaultPort = 80
		case "https":
			nodeType = "http"
			tlsFlag = true
			defaultPort = 443
		case "socks5":
			nodeType = "socks5"
			defaultPort = 1080
		default:
			continue
		}
		host := strings.TrimSpace(p.Host)
		if host == "" {
			continue
		}
		port := p.Port
		if port <= 0 || port > 65535 {
			port = defaultPort
		}
		displayName := strings.TrimSpace(p.Name)
		if displayName == "" {
			displayName = host
		}
		nodeName := fmt.Sprintf("JoyMaaS · %s (#%d)", displayName, p.ID)
		if len(nodeName) > 200 {
			nodeName = fmt.Sprintf("JoyMaaS · Proxy #%d", p.ID)
		}
		entry := map[string]any{
			"name":   nodeName,
			"type":   nodeType,
			"server": host,
			"port":   port,
		}
		if tlsFlag {
			entry["tls"] = true
		}
		if p.Username != "" {
			entry["username"] = p.Username
			if p.Password != "" {
				entry["password"] = p.Password
			}
		}
		proxies = append(proxies, entry)
		out.nodeNameByProxy[p.ID] = nodeName
	}

	if len(proxies) == 0 {
		out.proxyCount = 0
		out.defaultProxyID = 0
		return out, nil
	}
	doc := map[string]any{"proxies": proxies}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return out, err
	}
	out.yamlData = raw
	out.proxyCount = len(proxies)
	if _, ok := out.nodeNameByProxy[out.defaultProxyID]; !ok {
		out.defaultProxyID = proxyIDs[0]
	}
	return out, nil
}

func findJoyMaasSource(p managedproxy.Store) (*managedproxy.Source, int) {
	for i := range p.Sources {
		if p.Sources[i].ID == joyMaasProxySourceID {
			return &p.Sources[i], i
		}
	}
	return nil, -1
}

// routeReferencesJoyMaas reports whether any part of the configured route
// references a node from the JoyMaaS-managed proxy source.
func routeReferencesJoyMaas(p managedproxy.Store) bool {
	if p.UsesSource(joyMaasProxySourceID) {
		return true
	}
	src, idx := findJoyMaasSource(p)
	if idx < 0 {
		return false
	}
	managedIDs := make(map[string]bool, len(src.Nodes))
	for _, n := range src.Nodes {
		managedIDs[n.ID] = true
	}
	if managedIDs[p.Selected] {
		return true
	}
	for _, id := range p.Chain {
		if managedIDs[id] {
			return true
		}
	}
	for _, hop := range p.RouteHops {
		if managedIDs[hop.NodeID] {
			return true
		}
	}
	return false
}

// isJoyMaasManagedRoute reports whether the store has no route configured yet,
// or whether its configured route exclusively uses JoyMaaS-managed nodes
// (no custom manual hops or relay groups from other sources).
func isJoyMaasManagedRoute(p managedproxy.Store) bool {
	if p.Selected == "" && len(p.Chain) == 0 && len(p.RouteHops) == 0 {
		return true
	}
	src, idx := findJoyMaasSource(p)
	if idx < 0 {
		return false
	}
	managedIDs := make(map[string]bool, len(src.Nodes))
	for _, n := range src.Nodes {
		managedIDs[n.ID] = true
	}
	if len(p.RouteHops) > 0 {
		for _, hop := range p.RouteHops {
			if hop.Relay != nil || !managedIDs[hop.NodeID] {
				return false
			}
		}
		return true
	}
	if len(p.Chain) > 0 {
		for _, id := range p.Chain {
			if !managedIDs[id] {
				return false
			}
		}
		return true
	}
	return managedIDs[p.Selected]
}

// syncJoyMaasMembershipOnce fetches assigned accounts & proxies from JoyMaaS,
// updates the sanitized local cache, and reconciles managedproxy automatically.
// When manual is false (background tick), it silently skips proxy mutations if
// another operation holds s.op; when manual is true, it waits briefly via lockCompletion.
func (s *Server) syncJoyMaasMembershipOnce(ctx context.Context, force bool, manual bool) (joyMaasMembershipCache, error) {
	s.joyMaasMembership.mu.Lock()
	if s.joyMaasMembership.syncing {
		s.joyMaasMembership.mu.Unlock()
		return s.loadJoyMaasMembershipCache(), nil
	}
	s.joyMaasMembership.syncing = true
	s.joyMaasMembership.mu.Unlock()
	defer func() {
		s.joyMaasMembership.mu.Lock()
		s.joyMaasMembership.syncing = false
		s.joyMaasMembership.mu.Unlock()
	}()

	prev := s.loadJoyMaasMembershipCache()
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil {
		return prev, err
	}
	if !cfg.HasValidOAuth(time.Now()) {
		return prev, errors.New("未登录 JoyMaaS 或登录态已过期")
	}

	client := s.joyMaasAuth.apiClient()
	cfg = client.EnsureFreshOAuthToken(ctx, s.profile, cfg)
	snap, err := client.FetchMemberships(ctx, cfg, true)
	if err != nil {
		prev.LastError = err.Error()
		s.saveJoyMaasMembershipCache(prev)
		return prev, err
	}

	built, err := buildJoyMaasMihomoYAML(snap.List)
	if err != nil {
		prev.LastError = err.Error()
		s.saveJoyMaasMembershipCache(prev)
		return prev, err
	}

	// Check whether managedproxy update is needed.
	storeSnapshot, loadErr := managedproxy.Load(s.profile)
	_, hasManagedSource := findJoyMaasSource(storeSnapshot)
	needsProxyReconcile := force ||
		snap.Version != prev.Version ||
		(built.proxyCount > 0 && hasManagedSource < 0) ||
		(built.proxyCount == 0 && hasManagedSource >= 0) ||
		(built.proxyCount > 0 && storeSnapshot.Selected == "" && len(storeSnapshot.Chain) == 0 && len(storeSnapshot.RouteHops) == 0)

	nextCache := joyMaasMembershipCache{
		Version:       snap.Version,
		SyncedAt:      time.Now().UTC(),
		LastError:     "",
		DefaultNodeID: prev.DefaultNodeID,
		AppliedProxy:  prev.AppliedProxy,
		Accounts:      snap.List,
	}

	if loadErr != nil {
		nextCache.LastError = loadErr.Error()
		s.saveJoyMaasMembershipCache(nextCache)
		return nextCache, loadErr
	}

	if needsProxyReconcile {
		if manual {
			if err := s.lockCompletion(ctx); err != nil {
				nextCache.LastError = "其他代理或环境任务正在执行，请稍后再同步"
				s.saveJoyMaasMembershipCache(nextCache)
				return nextCache, err
			}
		} else {
			if s.busy() || !s.op.TryLock() {
				// Save updated accounts list; retry proxy reconcile on next tick.
				nextCache.Version = prev.Version // keep version stale so next tick reconciles
				s.saveJoyMaasMembershipCache(nextCache)
				return nextCache, nil
			}
		}
		defaultNodeID, applied, reconcileErr := s.reconcileJoyMaasProxyLocked(ctx, built)
		s.op.Unlock()
		if reconcileErr != nil {
			nextCache.LastError = reconcileErr.Error()
			nextCache.Version = prev.Version // allow retry on next sync
			s.saveJoyMaasMembershipCache(nextCache)
			return nextCache, reconcileErr
		}
		nextCache.DefaultNodeID = defaultNodeID
		nextCache.AppliedProxy = applied
	}

	s.saveJoyMaasMembershipCache(nextCache)
	return nextCache, nil
}

// reconcileJoyMaasProxyLocked updates the managedproxy store (and applies live
// when appropriate) while caller holds s.op.
func (s *Server) reconcileJoyMaasProxyLocked(ctx context.Context, built builtJoyMaasProxies) (defaultNodeID string, applied bool, err error) {
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		return "", false, err
	}
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		return "", false, err
	}

	wasManaged := isJoyMaasManagedRoute(p)
	prevSelected := p.Selected
	_, existingIdx := findJoyMaasSource(p)

	// Case 1: Admin revoked all proxies for this user.
	if built.proxyCount == 0 {
		if existingIdx < 0 {
			return "", false, nil
		}
		usingManaged := routeReferencesJoyMaas(p)
		if usingManaged && wasManaged {
			_ = s.closeProxyGate("JoyMaaS 分配的代理已收回，外网已关闭")
			_ = stopProxyCore(s.profile)
			p.Selected = ""
			p.Chain = nil
			p.RouteHops = nil
			p.Revision = ""
			p.Sources = append(p.Sources[:existingIdx], p.Sources[existingIdx+1:]...)
			if err := p.Save(s.profile); err != nil {
				return "", false, err
			}
			cfg.ProxyRevision = ""
			_ = writePrivate(s.configPath, cfg)
			return "", false, nil
		}
		// User is using a manual route or mixed chain: only drop source if unused.
		if !usingManaged {
			p.Sources = append(p.Sources[:existingIdx], p.Sources[existingIdx+1:]...)
			if err := p.Save(s.profile); err != nil {
				return "", false, err
			}
		}
		return "", false, nil
	}

	// Case 2: At least one assigned proxy exists.
	if _, err := p.ImportDroppingRoute(joyMaasProxySourceName, "", built.yamlData, joyMaasProxySourceID, 0, ""); err != nil {
		return "", false, err
	}
	src, srcIdx := findJoyMaasSource(p)
	if srcIdx < 0 || len(src.Nodes) == 0 {
		return "", false, errors.New("导入 JoyMaaS 代理节点后列表为空")
	}

	defaultNodeName := built.nodeNameByProxy[built.defaultProxyID]
	defaultNodeID = src.Nodes[0].ID
	for _, n := range src.Nodes {
		if n.Name == defaultNodeName {
			defaultNodeID = n.ID
			break
		}
	}

	// If user had a manual route (not unconfigured and not exclusively JoyMaaS),
	// keep user's active route untouched and only persist the updated managed source.
	if !wasManaged {
		if _, coreErr := proxyCorePath(); coreErr == nil {
			if err := validateProxyCore(ctx, s.profile, p.ForNodeValidation(defaultNodeID)); err != nil {
				return defaultNodeID, false, err
			}
		}
		if err := p.Save(s.profile); err != nil {
			return defaultNodeID, false, err
		}
		return defaultNodeID, false, nil
	}

	// Select target node: keep previous JoyMaaS node if still present, otherwise use defaultNodeID.
	targetNodeID := defaultNodeID
	if prevSelected != "" {
		for _, n := range src.Nodes {
			if n.ID == prevSelected {
				targetNodeID = prevSelected
				break
			}
		}
	}
	p.Selected = targetNodeID
	p.Chain = nil
	p.RouteHops = nil

	// Apply live if bundled mihomo core is available; otherwise save selected route for when core is ready.
	if _, coreErr := proxyCorePath(); coreErr == nil {
		if err := s.applyProxy(p, cfg, nil, true); err != nil {
			return defaultNodeID, false, err
		}
		return defaultNodeID, true, nil
	}
	if err := p.Save(s.profile); err != nil {
		return defaultNodeID, false, err
	}
	return defaultNodeID, false, nil
}

// triggerJoyMaasMembershipSyncAsync fires a non-blocking sync after OAuth login or auth push.
func (s *Server) triggerJoyMaasMembershipSyncAsync() {
	if s.desktopEntry && s.clientOnly {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if _, err := s.syncJoyMaasMembershipOnce(ctx, true, false); err != nil {
			diagnostics.Log("warn", "joymaas-membership", "同步 JoyMaaS 会员与代理失败："+err.Error())
		} else {
			diagnostics.Log("info", "joymaas-membership", "已自动同步 JoyMaaS 会员账号与托管代理")
		}
	}()
}

// runJoyMaasMembershipLoop runs on the control host (both Local Mode and SSH Cloud Mode),
// syncing assigned membership accounts and proxies immediately on startup and every 5 minutes.
func (s *Server) runJoyMaasMembershipLoop(done <-chan struct{}) {
	ticker := time.NewTicker(joyMaasSyncCheckInterval)
	defer ticker.Stop()

	var lastAttempt time.Time
	runIfDue := func() {
		cfg, err := sessionsync.LoadConfig(s.profile)
		if err != nil || !cfg.HasValidOAuth(time.Now()) {
			return
		}
		if !lastAttempt.IsZero() && time.Since(lastAttempt) < joyMaasSyncInterval {
			return
		}
		lastAttempt = time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		_, err = s.syncJoyMaasMembershipOnce(ctx, false, false)
		cancel()
		if err != nil && !errors.Is(err, context.Canceled) {
			diagnostics.Log("warn", "joymaas-membership", "定时同步 JoyMaaS 会员与代理失败："+err.Error())
		}
	}

	// Attempt an initial sync shortly after control host startup.
	runIfDue()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			runIfDue()
		}
	}
}

// ---------------------------------------------------------------------------
// Control Host HTTP APIs for Cage UI
// ---------------------------------------------------------------------------

func (s *Server) buildJoyMaasMembershipReply(cache joyMaasMembershipCache) map[string]any {
	cfg, _ := sessionsync.LoadConfig(s.profile)
	authenticated := cfg.HasValidOAuth(time.Now())
	var syncedAt any
	if !cache.SyncedAt.IsZero() {
		syncedAt = cache.SyncedAt.UTC()
	}
	proxyCount := 0
	if p, err := managedproxy.Load(s.profile); err == nil {
		if src, idx := findJoyMaasSource(p); idx >= 0 {
			proxyCount = len(src.Nodes)
		}
	}
	accounts := cache.Accounts
	if accounts == nil {
		accounts = []sessionsync.MembershipAccount{}
	}
	return map[string]any{
		"authenticated":     authenticated,
		"version":           cache.Version,
		"synced_at":         syncedAt,
		"last_error":        cache.LastError,
		"managed_source_id": joyMaasProxySourceID,
		"default_node_id":   cache.DefaultNodeID,
		"applied_proxy":     cache.AppliedProxy,
		"proxy_count":       proxyCount,
		"accounts":          accounts,
	}
}

func (s *Server) getJoyMaasMembership(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cache := s.loadJoyMaasMembershipCache()
	jsonReply(w, s.buildJoyMaasMembershipReply(cache))
}

func (s *Server) syncJoyMaasMembershipNow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	cache, err := s.syncJoyMaasMembershipOnce(ctx, true, true)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errJobBusy) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	jsonReply(w, s.buildJoyMaasMembershipReply(cache))
}

func (s *Server) revealJoyMaasMembershipPassword(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	accountID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || accountID <= 0 {
		http.Error(w, "无效的会员账号 ID", http.StatusBadRequest)
		return
	}
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil || !cfg.HasValidOAuth(time.Now()) {
		http.Error(w, "未登录 JoyMaaS 或登录态已过期", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	client := s.joyMaasAuth.apiClient()
	cfg = client.EnsureFreshOAuthToken(ctx, s.profile, cfg)
	pw, err := client.RevealMembershipPassword(ctx, cfg, accountID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	jsonReply(w, map[string]any{"password": pw})
}

func (s *Server) getJoyMaasMembershipTOTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	accountID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || accountID <= 0 {
		http.Error(w, "无效的会员账号 ID", http.StatusBadRequest)
		return
	}
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil || !cfg.HasValidOAuth(time.Now()) {
		http.Error(w, "未登录 JoyMaaS 或登录态已过期", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	client := s.joyMaasAuth.apiClient()
	cfg = client.EnsureFreshOAuthToken(ctx, s.profile, cfg)
	codes, err := client.FetchMembershipTOTP(ctx, cfg, accountID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	jsonReply(w, codes)
}
