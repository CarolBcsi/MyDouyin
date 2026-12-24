package media

import "testing"

func TestLiveCountsTrackOpenAndClose(t *testing.T) {
	t.Parallel()
	a0, tot0 := LiveCounts()
	noteLiveOpen()
	noteLiveOpen()
	if a1, tot1 := LiveCounts(); a1-a0 != 2 || tot1-tot0 != 2 {
		t.Fatalf("after 2 opens: delta active=%d total=%d, want 2 and 2", a1-a0, tot1-tot0)
	}
	noteLiveClose()
	noteLiveClose()
	if a2, tot2 := LiveCounts(); a2 != a0 || tot2-tot0 != 2 {
		t.Fatalf("after 2 closes: active=%d (base %d) delta total=%d, want base and 2", a2, a0, tot2-tot0)
	}
}
