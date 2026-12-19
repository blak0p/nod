package window

import "golang.org/x/sys/windows"

// preloadLibrary loads the verified DLL by absolute path, resolving its own
// dependencies only from its directory and the system directories (never
// the current directory). The handle is kept for the life of the process.
func preloadLibrary(path string) error {
	_, err := windows.LoadLibraryEx(path, 0,
		windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	return err
}
