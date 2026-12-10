//go:build windows

package main

import (
	"os"
)

// cancelSignals lists the signals that cancel an in-flight `nod exec`.
// Windows has no SIGTERM/SIGHUP delivery to a console process; only
// os.Interrupt (CTRL_C_EVENT / CTRL_BREAK_EVENT via the console) is
// available. Adapters cancel by killing the nod process, whose tree kill
// (taskkill /T /F) then takes the command tree down with it.
func cancelSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
