package remotehost

// Cage-Joey seams in the upstream remotehost files:
//   - types.go: HostProfile.BuildHTTPSProxy (separate field block).
//   - store.go: normalizeProfile calls normalizeJoeyProfile.
//   - deploy.go: the cloud install step calls runJoeyInstall, and cloud entry
//     returns call maybeJoeyUpgradeCloud to keep managed Linux hosts current.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/version"
	"golang.org/x/crypto/ssh"
)

var buildHTTPSProxyPattern = regexp.MustCompile(`^http://([A-Za-z0-9.-]+):([0-9]{1,5})$`)
var joeyLocalVersion = func() string { return version.Version }
var joeyUpgradeEntryPollInterval = 500 * time.Millisecond

// normalizeJoeyProfile validates the fork's HostProfile fields.
func normalizeJoeyProfile(p *HostProfile) error {
	p.BuildHTTPSProxy = strings.TrimSpace(p.BuildHTTPSProxy)
	if p.Platform == "windows" {
		p.BuildHTTPSProxy = ""
	} else if p.BuildHTTPSProxy != "" && !validBuildHTTPSProxy(p.BuildHTTPSProxy) {
		return failure("invalid_profile", "首次部署下载代理需填写无凭据的 http://主机:端口 地址")
	}
	return nil
}

func validBuildHTTPSProxy(value string) bool {
	if value == "" || hasControl(value) {
		return false
	}
	match := buildHTTPSProxyPattern.FindStringSubmatch(value)
	if match == nil {
		return false
	}
	host, portText := match[1], match[2]
	if len(host) > 253 || strings.Contains(host, "..") {
		return false
	}
	if ip := net.ParseIP(host); ip == nil || ip.To4() == nil {
		if !hostnamePattern.MatchString(host) {
			return false
		}
	}
	port, err := strconv.Atoi(portText)
	return err == nil && port >= 1 && port <= 65535
}

// runJoeyInstall runs the remote lifecycle install with the upload on stdin.
// It forwards the profile's build proxy to lifecycle.sh and turns the
// CAGE_STAGE checkpoints the script writes to stderr into phases.
func runJoeyInstall(client *ssh.Client, p HostProfile, digest string, input io.Reader, phase func(string)) ([]byte, error) {
	installArgs := []string{digest}
	if p.BuildHTTPSProxy != "" {
		installArgs = append(installArgs, p.BuildHTTPSProxy)
	}
	stageWriter := newStageProgressWriter(phase)
	out, err := runSSHWithStderr(client, lifecycleCommand(p, "install", installArgs...), input, stageWriter)
	stageWriter.Flush()
	return out, err
}

// runSSHWithStderr is runSSH (deploy.go) with stderr sent to a writer.
func runSSHWithStderr(client *ssh.Client, command string, input io.Reader, stderr io.Writer) ([]byte, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	out := &limitedOutput{limit: 64 << 10}
	if stderr == nil {
		stderr = io.Discard
	}
	session.Stdout, session.Stderr, session.Stdin = out, stderr, input
	err = session.Run(command)
	return out.Bytes(), err
}

// stageProgressWriter extracts CAGE_STAGE:<id>[:<pct>] checkpoint markers from
// remote deployment stderr while discarding arbitrary tool output and bounding
// per-line buffering.
type stageProgressWriter struct {
	phase    func(string)
	buf      []byte
	overflow bool
	last     string
}

const stageProgressLineLimit = 256

func newStageProgressWriter(phase func(string)) *stageProgressWriter {
	return &stageProgressWriter{phase: phase}
}

func parseCloudStage(line string) (string, bool) {
	const prefix = "CAGE_STAGE:"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	body := strings.TrimSpace(line[len(prefix):])
	if body == "" {
		return "", false
	}
	stage, extra, hasExtra := strings.Cut(body, ":")
	switch stage {
	case "cloud_engine_download":
		if !hasExtra {
			return stage, true
		}
		pct, err := strconv.Atoi(extra)
		if err != nil || pct < 0 || pct > 100 {
			return "", false
		}
		return "cloud_engine_download_" + strconv.Itoa(pct), true
	case "cloud_engine_start", "cloud_base_image", "cloud_build_base", "cloud_build_tools", "cloud_build_commit", "cloud_setup":
		if hasExtra {
			return "", false
		}
		return stage, true
	case "cloud_upgrade_stop", "cloud_upgrade_install", "cloud_upgrade_start":
		if hasExtra {
			return "", false
		}
		return stage, true
	default:
		return "", false
	}
}

// joeyCloudUpgradeNeeded reports whether the remote managed cloud host is
// running an older version than the local Cage-Joey client. It never requests
// a downgrade.
func joeyCloudUpgradeNeeded(remoteVersion, localVersion string) bool {
	remoteVersion = strings.TrimSpace(remoteVersion)
	localVersion = strings.TrimSpace(localVersion)
	if remoteVersion == "" || localVersion == "" || remoteVersion == localVersion {
		return false
	}
	return !version.AtLeast(remoteVersion, localVersion)
}

type upgradeUploadProgress struct {
	sent, size int64
	last       int
	phase      func(string)
}

func (p *upgradeUploadProgress) Write(data []byte) (int, error) {
	p.sent += int64(len(data))
	if p.size > 0 {
		percent := int(p.sent * 100 / p.size)
		if percent > 100 {
			percent = 100
		}
		if percent >= p.last+5 || percent == 100 {
			p.last = percent
			p.phase("cloud_upgrade_upload_" + strconv.Itoa(percent))
		}
	}
	return len(data), nil
}

func joeyUpgradeError(err error) error {
	var exited *ssh.ExitError
	if errors.As(err, &exited) {
		switch exited.ExitStatus() {
		case 67:
			return failure("cloud_upgrade_busy", "云端 Cage 正在由另一连接升级，请稍后重试")
		case 79:
			return failure("cloud_upgrade_failed", "云端 Cage 升级后启动失败，已自动回滚到旧版本；请检查服务器用户服务日志")
		case 81:
			return failure("cloud_upgrade_stop_failed", "旧版 Cage 环境停止失败，请检查云端服务日志后重试")
		}
	}
	return deploymentError(err)
}

// maybeJoeyUpgradeCloud checks whether an already-deployed managed Linux cloud
// host is running an older Cage version than this client. If a matching local
// cloud-linux-<arch>.tar kit is bundled with the client, it safely stops the
// environment, atomically swaps cage/mihomo (rolling back on startup failure),
// restarts the user service, and returns a fresh entry manifest.
func maybeJoeyUpgradeCloud(ctx context.Context, client *ssh.Client, p HostProfile, entryOut []byte, phase func(string), payloadDir string) ([]byte, error) {
	if p.Platform != "linux" || p.Executable != "cage" {
		return entryOut, nil
	}
	var manifest ServerManifest
	if err := json.NewDecoder(bytes.NewReader(entryOut)).Decode(&manifest); err != nil {
		return entryOut, nil
	}
	if manifest.Platform != "linux" || manifest.Runtime != "container" {
		return entryOut, nil
	}
	if !joeyCloudUpgradeNeeded(manifest.Version, joeyLocalVersion()) {
		return entryOut, nil
	}

	probeOut, err := runSSH(client, lifecycleCommand(p, "upgrade-probe"), nil)
	if err != nil {
		return entryOut, nil
	}
	var arch string
	switch strings.TrimSpace(string(probeOut)) {
	case "managed:amd64":
		arch = "amd64"
	case "managed:arm64":
		arch = "arm64"
	default:
		return entryOut, nil
	}

	if payloadDir == "" {
		binary, err := os.Executable()
		if err != nil {
			return entryOut, nil
		}
		payloadDir = filepath.Dir(binary)
	}
	payload := filepath.Join(payloadDir, "cloud-linux-"+arch+".tar")
	sum, err := os.ReadFile(payload + ".sha256")
	if err != nil {
		return entryOut, nil
	}
	digest := strings.TrimSpace(string(sum))
	if !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(digest) {
		return entryOut, nil
	}
	file, err := os.Open(payload)
	if err != nil {
		return entryOut, nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return entryOut, nil
	}

	input := io.TeeReader(file, &upgradeUploadProgress{size: info.Size(), phase: phase})
	phase("cloud_upgrade_upload_0")
	stageWriter := newStageProgressWriter(phase)
	_, err = runSSHWithStderr(client, lifecycleCommand(p, "upgrade", digest), input, stageWriter)
	stageWriter.Flush()
	if err != nil {
		return nil, joeyUpgradeError(err)
	}

	phase("server_handshake")
	for i := 0; i < 40; i++ {
		if fresh, err := runSSH(client, lifecycleCommand(p, "entry"), nil); err == nil {
			return fresh, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(joeyUpgradeEntryPollInterval):
		}
	}
	return nil, failure("server_start_timeout", "云端 Cage 升级后已请求启动，但连接入口尚未就绪，请检查用户服务日志后重连")
}

func (w *stageProgressWriter) emitLine(line string) {
	if w.phase == nil {
		return
	}
	mapped, ok := parseCloudStage(strings.TrimSuffix(line, "\r"))
	if !ok || mapped == w.last {
		return
	}
	w.last = mapped
	w.phase(mapped)
}

func (w *stageProgressWriter) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' {
			if !w.overflow {
				w.emitLine(string(w.buf))
			}
			w.buf = w.buf[:0]
			w.overflow = false
			continue
		}
		if w.overflow {
			continue
		}
		if len(w.buf) >= stageProgressLineLimit {
			w.buf = w.buf[:0]
			w.overflow = true
			continue
		}
		w.buf = append(w.buf, b)
	}
	return len(p), nil
}

func (w *stageProgressWriter) Flush() {
	if !w.overflow && len(w.buf) > 0 {
		w.emitLine(string(w.buf))
	}
	w.buf = w.buf[:0]
	w.overflow = false
}
