// Package rexflow holds the plugin's skills that setup copies for the agents
// other than Claude Code, which loads the plugin itself.
package rexflow

import _ "embed"

//go:embed skills/rex-chat/SKILL.md
var ChatSkill []byte

//go:embed skills/rex-hub/SKILL.md
var HubSkill []byte
