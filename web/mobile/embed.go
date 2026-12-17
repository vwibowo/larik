// Package mobile is Larik's phone app, a PWA that Larik Desktop serves to
// paired phones (internal/desktop/phone.go). It has no build step: the
// files here are what the phone loads.
package mobile

import "embed"

// FS holds the app's files.
//
//go:embed index.html setup.html styles.css app.js api.js mock.js term.js sw.js manifest.json icon.svg icon-*.png icons fonts vendor
var FS embed.FS
