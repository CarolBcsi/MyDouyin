package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Quitting waits for what is still being written. The other tests have each
// write finish at once (diskWritesWait), and so cannot tell; not parallel, as
// it turns that off.
func TestFlushDiskWritersWaitsForTheWrite(t *testing.T) {
	diskWritesWait = false
	defer func() { diskWritesWait = true }()
	file := filepath.Join(t.TempDir(), "feed-seen.json")
	data := bytes.Repeat([]byte("v1,"), 4<<20)
	a := &app{}
	a.saveInBackground(file, "feed seen", data)
	a.flushDiskWriters()
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("after the flush: %d of %d bytes, %v", len(got), len(data), err)
	}
}
