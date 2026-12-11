package workbench

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed joey_antigravity_mcp_config.py
var joeyAntigravityMCPConfigScript string

func joeyHostToolsConfigInput(input, token, action string) []byte {
	entry := map[string]any{}
	if action != "remove" {
		entry = map[string]any{
			"serverUrl": fmt.Sprintf("http://127.0.0.1:%d/", hostToolsPort),
			"headers":   map[string]string{"Authorization": "Bearer " + token},
		}
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return []byte(input)
	}
	return []byte(input + "\nANTIGRAVITY_ENTRY = " + string(encoded) + "\n" + joeyAntigravityMCPConfigScript +
		"\ntry:\n    sync_antigravity_mcp_config(Path.home(), sys.argv[2], ANTIGRAVITY_ENTRY)\n" +
		"except (OSError, ValueError, TypeError) as error:\n    print('Antigravity MCP config was not synchronized:', error, file=sys.stderr)\n")
}
