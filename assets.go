package noerd

import "embed"

// files are the app configs, translations, themes manifest and fonts of the
// noerd core, embedded so the module works from the module cache and in a
// built binary.
//
//go:embed app-configs resources public
var files embed.FS
