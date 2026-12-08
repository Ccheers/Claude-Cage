package workbench

import "github.com/Lee-xeo/Claude-Cage/internal/appupdate"

// Upstream workbench tests expect upstream's GitHub update channel. The
// package already has a TestMain, so switch in an init of this test file.
func init() { appupdate.UseUpstreamChannelForTests() }
