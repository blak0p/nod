//go:build !windows

package main

import (
	"os"
	"syscall"
)

// cancelSignals lists the signals that cancel an in-flight `nod exec`: the
// adapter cancels a call by signalling the nod process, and the core must
// cancel its context so the runner kills the whole process tree instead of
// leaving orphans. os.Interrupt covers SIGINT; SIGTERM and SIGHUP are the
// signals adapters and shells actually use to stop a child.
func cancelSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}
