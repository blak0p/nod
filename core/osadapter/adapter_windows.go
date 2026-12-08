//go:build windows

package osadapter

// AdapterFor returns the adapter for a detected platform. The Windows build
// is served by the T1 stub, whose every operation fails with the clear
// not-supported error; T2 implements the real adapter (PowerShell shell,
// tree kill, sudo elevation, credential dialog).
func AdapterFor(p Platform) Adapter { return notSupportedAdapter{} }
