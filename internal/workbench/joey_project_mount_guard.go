package workbench

import (
	_ "embed"

	"al.essio.dev/pkg/shellescape"
)

//go:embed joey_project_mount_guard.py
var joeyProjectMountGuard string

func joeyGuardProjectMountCommand(path string) string {
	return `set -eu; uid=$(id -u); gid=$(id -g); test "$uid" -ne 0 && ` +
		"timeout --kill-after=1s 5s sudo -n /usr/bin/python3 -I -c " + shellescape.Quote(joeyProjectMountGuard) +
		" " + shellescape.Quote(guestPath(path)) + ` && printf '%s\n' "$uid" "$gid"`
}
