// Package trace is the session trace inspector that `larik trace` serves to a browser (internal/traceweb). It has
// no build step: the files here are what the browser loads.
package trace

import "embed"

// FS holds the app's files.
//
//go:embed index.html styles.css app.js charts.js icon.svg
var FS embed.FS
