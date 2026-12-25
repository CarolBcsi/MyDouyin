package app

import "golang.org/x/sys/unix"

// osVersion is macOS's version, as 关于本机 shows it.
func osVersion() string {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return "macOS"
	}
	return "macOS " + v
}

// gpuNames is the chip, whose GPU an Apple Silicon Mac plays on; an Intel
// Mac's CPU, which says which generation it is.
func gpuNames() []string {
	if v, err := unix.Sysctl("machdep.cpu.brand_string"); err == nil && v != "" {
		return []string{v}
	}
	return nil
}

func gpuIDs() []string { return nil }

func processResources() string { return goAndPlayerResources() }

func displayDiagnostics() []string { return nil }
