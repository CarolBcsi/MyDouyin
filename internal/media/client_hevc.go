package media

import "sync/atomic"

var noHEVC atomic.Bool

// SetHEVC tells whether the device this core runs on decodes HEVC at all. An
// Android app knows; a core assumes it does, which left a Chromebook without a
// decoder playing the sound alone (#1431, #1088).
func SetHEVC(ok bool) { noHEVC.Store(!ok) }

// NoHEVC reports a device SetHEVC was told has no HEVC decoder.
func NoHEVC() bool { return noHEVC.Load() }
