// Package assets holds the files that setup installs.
package assets

import _ "embed"

//go:embed rex/raptorpack.lua
var RexPlugin []byte

// In the plugins, the string "RAPTORPACK_BINARY" stands for raptorpack's path.

//go:embed hooks/pi-raptorpack.ts
var PiPlugin []byte

//go:embed hooks/opencode-raptorpack.ts
var OpenCodePlugin []byte

// PiStatus is the same as agents/pi-rex-status.ts, which 1.x users installed by hand.
//
//go:embed hooks/pi-rex-status.ts
var PiStatus []byte
