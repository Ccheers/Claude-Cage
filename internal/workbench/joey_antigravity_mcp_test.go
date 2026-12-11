package workbench

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runJoeyAntigravityConfig(t *testing.T, home, token, action string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	entry := []byte(`{"type":"http","url":"http://127.0.0.1:18962/","headers":{"Authorization":"Bearer ` + token + `"}}`)
	input := joeyHostToolsConfigInput(hostToolsConfigInputMode(entry, false), token, action)
	cmd := exec.Command(python, "-", "computer", action)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	cmd.Stdin = strings.NewReader(string(input))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run host tools config script: %v\n%s", err, output)
	}
}

func TestJoeyAntigravityMCPConfigFollowsHostToolsLifecycle(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".gemini", "config")
	configPath := filepath.Join(configDir, "mcp_config.json")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`{"mcpServers":{"notes":{"command":"notes"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runJoeyAntigravityConfig(t, home, "secret-token", "add")

	var config struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	data, err := os.ReadFile(configPath)
	if err != nil || json.Unmarshal(data, &config) != nil {
		t.Fatalf("read Antigravity config: %v\n%s", err, data)
	}
	if config.Servers["notes"]["command"] != "notes" {
		t.Fatalf("existing MCP server was lost: %s", data)
	}
	computer := config.Servers["computer"]
	if computer["serverUrl"] != "http://127.0.0.1:18962/" {
		t.Fatalf("computer server URL = %v", computer["serverUrl"])
	}
	headers, ok := computer["headers"].(map[string]any)
	if !ok || headers["Authorization"] != "Bearer secret-token" {
		t.Fatalf("computer authorization header = %v", computer["headers"])
	}
	if info, err := os.Stat(configPath); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("Antigravity config permissions: %v %v", info, err)
	}

	runJoeyAntigravityConfig(t, home, "", "remove")
	config = struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}{}
	data, err = os.ReadFile(configPath)
	if err != nil || json.Unmarshal(data, &config) != nil {
		t.Fatalf("read removed Antigravity config: %v\n%s", err, data)
	}
	if _, exists := config.Servers["computer"]; exists || config.Servers["notes"]["command"] != "notes" {
		t.Fatalf("remove did not preserve unrelated config: %s", data)
	}
}

func TestJoeyAntigravityMCPConfigPreservesConflictsAndUserEdits(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".gemini", "config")
	configPath := filepath.Join(configDir, "mcp_config.json")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userEntry := `{"command":"my-computer"}`
	if err := os.WriteFile(configPath, []byte(`{"mcpServers":{"computer":`+userEntry+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runJoeyAntigravityConfig(t, home, "secret-token", "add")
	data, err := os.ReadFile(configPath)
	var config struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err != nil || json.Unmarshal(data, &config) != nil || config.Servers["computer"]["command"] != "my-computer" {
		t.Fatalf("existing computer server was overwritten: %v\n%s", err, data)
	}
	if _, err := os.Stat(filepath.Join(configDir, ".cage-mcp-managed.json")); !os.IsNotExist(err) {
		t.Fatalf("conflicting user server was claimed: %v", err)
	}

	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	runJoeyAntigravityConfig(t, home, "secret-token", "add")
	if err := os.WriteFile(configPath, []byte(`{"mcpServers":{"computer":{"command":"user-edited"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runJoeyAntigravityConfig(t, home, "", "remove")
	data, err = os.ReadFile(configPath)
	config = struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}{}
	if err != nil || json.Unmarshal(data, &config) != nil || config.Servers["computer"]["command"] != "user-edited" {
		t.Fatalf("user edit was removed: %v\n%s", err, data)
	}
}

func TestJoeyAntigravityConfigErrorDoesNotBlockClaudeConfig(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "mcp_config.json"), []byte("{invalid"), 0o600); err != nil {
		t.Fatal(err)
	}

	runJoeyAntigravityConfig(t, home, "secret-token", "add")
	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil || !strings.Contains(string(data), "secret-token") {
		t.Fatalf("Antigravity config error blocked Claude config: %v\n%s", err, data)
	}
}
