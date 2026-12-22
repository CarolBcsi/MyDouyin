package companion

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
)

func TestLegacySinglePairingMigrationAndMultiPeerRegistry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "companion.json")

	// Seed a legacy single-object companion.json as written by older builds.
	legacyKey := hex.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	legacy := Pairing{
		Peer:     Peer{ID: "peer-legacy", Name: "老电脑", Version: Version, Host: "192.168.1.50", Port: 43220},
		DeviceID: "tv-1",
		Key:      legacyKey,
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	c := NewClient(path, "tv-1", "客厅电视")
	active, ok := c.Paired()
	if !ok || active.ID != "peer-legacy" || active.Name != "老电脑" {
		t.Fatalf("legacy Paired() = %+v, %v; want peer-legacy", active, ok)
	}
	saved := c.Saved()
	if len(saved) != 1 || saved[0].Peer.ID != "peer-legacy" || !saved[0].Active {
		t.Fatalf("legacy Saved() = %+v; want 1 active entry", saved)
	}
	if _, keyBytes, err := c.current(); err != nil || hex.EncodeToString(keyBytes) != legacyKey {
		t.Fatalf("legacy key lost after migration: err=%v", err)
	}

	// Pairing a new companion keeps the migrated legacy entry in Saved.
	srvB := NewServer(ServerConfig{Port: freeTCPPort(t), StateDir: t.TempDir(), Name: "MyDouyin NAS"}, Handlers{})
	if err := srvB.Start(); err != nil {
		t.Fatal(err)
	}
	defer srvB.Close()

	code, _ := srvB.NewCode()
	peerB, err := c.Pair(context.Background(), "127.0.0.1", srvB.Port(), code)
	if err != nil {
		t.Fatalf("Pair B: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("companion.json perm = %04o, want 0600", info.Mode().Perm())
		}
	}

	// Reload from disk and verify both companions and their keys survived.
	reloaded := NewClient(path, "tv-1", "客厅电视")
	saved = reloaded.Saved()
	if len(saved) != 2 || saved[0].Peer.ID != peerB.ID || !saved[0].Active || saved[1].Peer.ID != "peer-legacy" || saved[1].Active {
		t.Fatalf("reloaded Saved() = %+v, want [peerB(active), peer-legacy]", saved)
	}

	// Rehost updates a non-active saved peer's host/port on disk too.
	reloaded.Rehost(Peer{ID: "peer-legacy", Name: "老电脑", Host: "192.168.1.99", Port: 43221})
	reloaded2 := NewClient(path, "tv-1", "客厅电视")
	foundLegacy := false
	for _, s := range reloaded2.Saved() {
		if s.Peer.ID == "peer-legacy" {
			foundLegacy = true
			if s.Peer.Host != "192.168.1.99" || s.Peer.Port != 43221 {
				t.Fatalf("rehosted inactive peer = %+v, want 192.168.1.99:43221", s.Peer)
			}
		}
	}
	if !foundLegacy {
		t.Fatal("legacy peer missing after rehost reload")
	}

	// Disconnect clears ActivePeerID while keeping both saved peers intact.
	if err := reloaded2.Disconnect(); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if _, ok := reloaded2.Paired(); ok {
		t.Fatal("Paired() should be false after Disconnect")
	}
	if got := reloaded2.Saved(); len(got) != 2 || got[0].Active || got[1].Active {
		t.Fatalf("Saved() after Disconnect = %+v, want 2 inactive entries", got)
	}

	// Activate restores peerB and works with its preserved X25519 key without re-pairing.
	if _, err := reloaded2.Activate(peerB.ID); err != nil {
		t.Fatalf("Activate B: %v", err)
	}
	ping, err := reloaded2.Ping(context.Background())
	if err != nil || ping.PeerName != "MyDouyin NAS" {
		t.Fatalf("Ping after Activate B = %+v, %v", ping, err)
	}

	// RemoveSaved permanently deletes peerB (wasActive=true) while keeping peer-legacy.
	wasActive, err := reloaded2.RemoveSaved(peerB.ID)
	if err != nil || !wasActive {
		t.Fatalf("RemoveSaved(B) = %v, %v; want true, nil", wasActive, err)
	}
	if _, ok := reloaded2.Paired(); ok {
		t.Fatal("active peer should be cleared after RemoveSaved")
	}
	if got := reloaded2.Saved(); len(got) != 1 || got[0].Peer.ID != "peer-legacy" {
		t.Fatalf("Saved() after RemoveSaved(B) = %+v, want only peer-legacy", got)
	}
}

func TestClientActivateSwitchesLiveStreamWithoutRepairing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := NewServer(ServerConfig{Port: freeTCPPort(t), StateDir: t.TempDir(), Name: "书房电脑"}, Handlers{})
		second := NewServer(ServerConfig{Port: freeTCPPort(t), StateDir: t.TempDir(), Name: "MyDouyin NAS"}, Handlers{})
		mux := http.NewServeMux()
		mux.Handle("first.test/", first.routes())
		mux.Handle("second.test/", second.routes())
		tv := testTV(t, httptest.NewTestServer(t, mux).Client(), "TV-A")

		go tv.Run(t.Context(), nil, nil)
		synctest.Wait()

		pairTV(t, tv, first, "first.test")
		peerA, _ := tv.Paired()
		synctest.Wait()
		if first.Online() != 1 || second.Online() != 0 {
			t.Fatalf("after pair A: online = (%d, %d)", first.Online(), second.Online())
		}

		pairTV(t, tv, second, "second.test")
		synctest.Wait()
		if first.Online() != 0 || second.Online() != 1 {
			t.Fatalf("after pair B: online = (%d, %d)", first.Online(), second.Online())
		}

		// Switch back to A using its stored key — no 6-digit code needed.
		if _, err := tv.Activate(peerA.ID); err != nil {
			t.Fatalf("Activate A: %v", err)
		}
		synctest.Wait()
		if first.Online() != 1 || second.Online() != 0 || !tv.Online() {
			t.Fatalf("after Activate A: server online=(%d, %d) tv.Online=%v", first.Online(), second.Online(), tv.Online())
		}
	})
}
