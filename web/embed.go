// Package web embeds the static browser UI into the binary.
package web

import "embed"

// FS holds the multi-page static UI assets and vendored hls.js.
//
//go:embed index.html series.html player.html lists.html settings.html style.css common.js catalog.js series.js player.js lists.js settings.js hls.min.js
var FS embed.FS
