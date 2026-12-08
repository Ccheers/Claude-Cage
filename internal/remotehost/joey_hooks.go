package remotehost

// Cage-Joey seams in the upstream remotehost files:
//   - types.go: HostProfile.BuildHTTPSProxy (separate field block).
//   - store.go: normalizeProfile calls normalizeJoeyProfile.
//   - deploy.go: the cloud install step calls runJoeyInstall.

import (
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

var buildHTTPSProxyPattern = regexp.MustCompile(`^http://([A-Za-z0-9.-]+):([0-9]{1,5})$`)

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
	default:
		return "", false
	}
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
