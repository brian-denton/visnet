// Package web embeds the static frontend assets so the compiled binary is
// fully self-contained. go:embed directives must live in a package whose
// directory can see the embedded path (embed paths can't use ".."), which is
// why this file lives at the repo root rather than inside internal/server.
package web

import "embed"

// FS holds the embedded contents of the web/ directory, including the web/
// prefix. Consumers should use fs.Sub(FS, "web") to get a rooted filesystem.
//
//go:embed web
var FS embed.FS
