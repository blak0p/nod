//go:build nodtestchain

package prompt

// Test builds only (`go build -tags nodtestchain`): CollectApproval uses the
// system-dialog chain with the fake dialog programs instead of the window.
// Never set this tag on a release build.
func init() { useChainForTests = true }
