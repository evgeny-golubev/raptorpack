// Package raptorpack holds the plugin's skills that setup copies for the agents
// other than Claude Code, which loads the plugin itself.
package raptorpack

import _ "embed"

//go:embed skills/raptorpack-chat/SKILL.md
var ChatSkill []byte

//go:embed skills/raptorpack-hub/SKILL.md
var HubSkill []byte
