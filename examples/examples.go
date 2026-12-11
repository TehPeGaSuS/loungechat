// Package examples holds sample files; the ones LoungeChat also uses itself
// are embedded here.
package examples

import _ "embed"

// Slaps is the built-in phrase list for /slap.
//
//go:embed slaps.toml
var Slaps string
