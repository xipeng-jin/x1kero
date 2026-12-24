//go:build e2e

// The automation plugin, for UI verification: with MYGO_AUTOMATION set,
// mygo-automation drives the app and takes its screenshots. Only builds
// tagged e2e link it; releases never do (docs/agents/ui-verification.md).

package main

import _ "github.com/egoist/mygo/plugins/automation"
