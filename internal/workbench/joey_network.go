package workbench

import "github.com/Lee-xeo/Claude-Cage/internal/cage"

type joeyNetworkPreferences struct {
	AllowPrivateNetworks bool `json:"allow_private_networks,omitempty"`
}

func applyJoeyNetworkPreferences(c *cage.Config, preferences Preferences) {
	c.AllowPrivateNetworks = preferences.AllowPrivateNetworks
}
