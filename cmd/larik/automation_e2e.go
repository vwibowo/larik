//go:build e2e

package main

// A build with -tags e2e can be driven from another process through
// MyGo's automation protocol, for end-to-end tests: see
// docs/desktop.md, "Driving Desktop in end-to-end tests". Release and
// everyday builds leave it out. Agents use larik desktop control instead.
import _ "github.com/egoist/mygo/plugins/automation"
