//go:build nodtestwindow

package main

import (
	"nod/core/internal/testguard"
	"nod/core/window"
)

// Test builds only (`go build -tags nodtestwindow`): the approval window is a
// fake that approves with the test password and draws nothing. Never set
// this tag on a release build.
func init() { window.Open = testguard.FakeWindow }
