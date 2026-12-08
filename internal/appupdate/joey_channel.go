package appupdate

// Cage-Joey update channel gate. Check, Run (update.go) and CheckAbout
// (about.go) each start with a single `if !channelEnabled` guard that returns
// the values built here; see catalog/joey_channel.go for the plan.

import (
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/appupdate/catalog"
	"github.com/Lee-xeo/Claude-Cage/internal/version"
)

// ChannelDisabledMessage explains why no update check ran.
const ChannelDisabledMessage = catalog.ChannelDisabledMessage

// channelEnabled gates every public entry point; tests turn it on to exercise
// the release machinery kept for the Cage-Joey channel.
var channelEnabled = catalog.ChannelEnabled

func channelDisabledState() State {
	return State{CurrentVersion: version.Version, Phase: "current", Message: ChannelDisabledMessage}
}

func channelDisabledAbout() AboutCheck {
	disabled := CheckItem{Status: "disabled"}
	return AboutCheck{Build: version.CurrentBuild(), Source: disabled, Release: disabled, CheckedAt: time.Now().UTC().Format(time.RFC3339)}
}
