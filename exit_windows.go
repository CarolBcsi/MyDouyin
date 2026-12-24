//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// exit ends the process without unloading its DLLs. os.Exit, and returning
// from main, call ExitProcess, which stops every other thread wherever it is
// and then runs the exit code of each DLL loaded: the GPU drivers', and those
// overlays inject. One of them failing there shows Windows' error dialog
// (0xC0000409) after a shutdown that went well (#959). By now the app has
// saved its state and shut its media and web views down, and Windows frees
// the rest.
func exit(code int) {
	_ = windows.TerminateProcess(windows.CurrentProcess(), uint32(code))
	os.Exit(code)
}
