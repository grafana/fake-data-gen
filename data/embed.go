// Package data embeds the recorded series files.
package data

import "embed"

// FS contains every *.json file in this directory.
//
//go:embed *.json
var FS embed.FS
