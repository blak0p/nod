package osadapter

import "strings"

// This file holds the WSL (S7) decisions as pure functions over injected
// lookups, so they are tested on any host. Only the exec glue lives in
// adapter_unix.go (WSL is served by the unix builds).

// windowsPowerShellInteropPath is the fixed location of powershell.exe on
// the Windows side when it is not on PATH: WSL mounts the Windows drive
// under /mnt/c, and the Windows PowerShell directory is fixed there.
const windowsPowerShellInteropPath = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"

// wslPromptEnvNames are the prompt texts the Windows dialog needs; on WSL
// they reach the Windows process only when listed in WSLENV.
var wslPromptEnvNames = []string{"NOD_PROMPT_TITLE", "NOD_PROMPT_TEXT"}

// wslPowerShellProgram locates the Windows powershell.exe for interop: on
// PATH when it is there, else at the fixed interop path when that file
// exists. It returns "" when neither is reachable — the caller then falls
// back to the Linux prompt chain.
func wslPowerShellProgram(lookPath func(string) (string, error), fileExists func(string) bool) string {
	if _, err := lookPath("powershell.exe"); err == nil {
		return "powershell.exe"
	}
	if fileExists(windowsPowerShellInteropPath) {
		return windowsPowerShellInteropPath
	}
	return ""
}

// wslDialogEnv returns the environment the WSL dialog command must carry on
// top of the Windows credential-dialog invocation: WSLENV merged with the
// prompt-text names, because Linux environment variables do not reach
// Windows processes unless WSLENV lists them.
func wslDialogEnv(getenv func(string) string) []string {
	return []string{"WSLENV=" + wslMergeWSLENV(getenv("WSLENV"))}
}

// WSLApprovalDialogEnv returns the environment the WSL approval dialog
// command must carry on top of the fixed full-detail approval invocation
// (T3): WSLENV merged with the approval-text names, because Linux
// environment variables do not reach Windows processes unless WSLENV lists
// them (the same mechanism the credential dialog uses, S7).
func WSLApprovalDialogEnv(getenv func(string) string) []string {
	return []string{"WSLENV=" + wslMergeNames(getenv("WSLENV"), windowsApprovalEnvNames())}
}

// wslMergeWSLENV appends the prompt-text names to an existing WSLENV value,
// never dropping its entries and never duplicating a name already listed
// (with or without its flags): WSLENV entries are colon-separated and may
// carry /flags such as FOO/u.
func wslMergeWSLENV(existing string) string {
	return wslMergeNames(existing, wslPromptEnvNames)
}

// wslMergeNames appends the given names to an existing WSLENV value, never
// dropping its entries and never duplicating a name already listed (with or
// without its flags).
func wslMergeNames(existing string, names []string) string {
	merged := existing
	have := map[string]bool{}
	for _, entry := range strings.Split(existing, ":") {
		name, _, _ := strings.Cut(entry, "/")
		if name != "" {
			have[name] = true
		}
	}
	for _, name := range names {
		if have[name] {
			continue
		}
		if merged == "" {
			merged = name
		} else {
			merged += ":" + name
		}
		have[name] = true
	}
	return merged
}
