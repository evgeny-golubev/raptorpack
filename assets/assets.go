// Package assets holds the files that setup installs.
package assets

import _ "embed"

//go:embed rex/raptorpack.lua
var RexPlugin []byte
