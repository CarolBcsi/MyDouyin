//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// #959: code that DLLs run as the process exits can no longer fail it. In the
// child that code is the C runtime's abort, which fails with 0xC0000409, as a
// fiber-local storage callback: ExitProcess runs those as it does the DLLs' own.
func TestExitSkipsDLLExitCode(t *testing.T) {
	const env = "DY_TEST_EXIT"
	if how := os.Getenv(env); how != "" {
		windows.SetErrorMode(windows.SEM_FAILCRITICALERRORS | windows.SEM_NOGPFAULTERRORBOX) // no dialog
		kernel32 := windows.NewLazySystemDLL("kernel32.dll")
		abort := windows.NewLazySystemDLL("ucrtbase.dll").NewProc("abort")
		slot, _, _ := kernel32.NewProc("FlsAlloc").Call(abort.Addr())
		if ok, _, err := kernel32.NewProc("FlsSetValue").Call(slot, 1); ok == 0 {
			t.Fatal(err)
		}
		if how == "exit" {
			exit(0)
		}
		os.Exit(0)
	}
	for how, want := range map[string]uint32{"exit": 0, "os.Exit": 0xC0000409} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestExitSkipsDLLExitCode$")
		cmd.Env = append(os.Environ(), env+"="+how)
		err := cmd.Run()
		if _, ran := errors.AsType[*exec.ExitError](err); err != nil && !ran {
			t.Fatal(err)
		}
		if got := uint32(cmd.ProcessState.ExitCode()); got != want {
			t.Errorf("%s: exit code %#x, want %#x", how, got, want)
		}
	}
}
