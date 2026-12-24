package core

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

type parallelBarrierAdapter struct {
	base
	mode        Mode
	signedIn    bool
	accountName string

	infoEntered chan Mode
	infoRelease <-chan struct{}
	authEntered chan Mode
	authRelease <-chan struct{}
}

func (a *parallelBarrierAdapter) Info(ctx context.Context) ModeInfo {
	if a.infoEntered != nil {
		select {
		case a.infoEntered <- a.mode:
		case <-ctx.Done():
			return ModeInfo{}
		}
		select {
		case <-a.infoRelease:
		case <-ctx.Done():
			return ModeInfo{}
		}
	}
	return ModeInfo{Ready: true, SignedIn: a.signedIn}
}

func (a *parallelBarrierAdapter) Auth(ctx context.Context) AuthState {
	if a.authEntered != nil {
		select {
		case a.authEntered <- a.mode:
		case <-ctx.Done():
			return AuthState{}
		}
		select {
		case <-a.authRelease:
		case <-ctx.Done():
			return AuthState{}
		}
	}
	return AuthState{SignedIn: a.signedIn, Account: a.accountName}
}

func TestListModesAndAuthStatusRunInParallelAndPreserveOrder(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	wantOrder := c.allModes()

	targetModes := []Mode{ModeDouyin, ModeHongguo, ModeBili, ModeRenren}
	wantSignedIn := map[Mode]bool{
		ModeDouyin:  true,
		ModeHongguo: false,
		ModeBili:    true,
		ModeRenren:  false,
	}
	infoEntered := make(chan Mode, len(targetModes))
	infoRelease := make(chan struct{})
	authEntered := make(chan Mode, len(targetModes))
	authRelease := make(chan struct{})

	c.modesMu.Lock()
	for _, m := range targetModes {
		c.modes[m] = &lazyMode{
			mode: m,
			a: &parallelBarrierAdapter{
				mode:        m,
				signedIn:    wantSignedIn[m],
				accountName: "acct-" + string(m),
				infoEntered: infoEntered,
				infoRelease: infoRelease,
				authEntered: authEntered,
				authRelease: authRelease,
			},
		}
	}
	c.modesMu.Unlock()

	// 1. Verify GET /api/v1/modes fans out concurrently and preserves allModes() order.
	var modesResp struct {
		Modes []ModeInfo `json:"modes"`
	}
	var wg sync.WaitGroup
	var modesCode int
	wg.Add(1)
	go func() {
		defer wg.Done()
		modesCode = call(t, c, http.MethodGet, "/api/v1/modes", nil, &modesResp)
	}()

	seenInfo := make(map[Mode]bool, len(targetModes))
	deadline := time.After(2 * time.Second)
	for len(seenInfo) < len(targetModes) {
		select {
		case m := <-infoEntered:
			seenInfo[m] = true
		case <-deadline:
			close(infoRelease)
			t.Fatalf("listModes serialized modeInfo calls: only %d/%d entered concurrently (%v)", len(seenInfo), len(targetModes), seenInfo)
		}
	}
	close(infoRelease)
	wg.Wait()

	if modesCode != http.StatusOK {
		t.Fatalf("GET /api/v1/modes status = %d, want 200", modesCode)
	}
	gotOrder := make([]Mode, len(modesResp.Modes))
	infoByMode := make(map[Mode]ModeInfo, len(modesResp.Modes))
	for i, info := range modesResp.Modes {
		gotOrder[i] = info.ID
		infoByMode[info.ID] = info
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("listModes order = %v, want %v", gotOrder, wantOrder)
	}
	for _, m := range targetModes {
		if infoByMode[m].SignedIn != wantSignedIn[m] {
			t.Fatalf("mode %s SignedIn = %v, want %v", m, infoByMode[m].SignedIn, wantSignedIn[m])
		}
	}

	// 2. Verify GET /api/v1/auth/status fans out concurrently and returns every mode's auth state.
	var authResp struct {
		Modes map[Mode]AuthState `json:"modes"`
	}
	var authCode int
	wg.Add(1)
	go func() {
		defer wg.Done()
		authCode = call(t, c, http.MethodGet, "/api/v1/auth/status", nil, &authResp)
	}()

	seenAuth := make(map[Mode]bool, len(targetModes))
	authDeadline := time.After(2 * time.Second)
	for len(seenAuth) < len(targetModes) {
		select {
		case m := <-authEntered:
			seenAuth[m] = true
		case <-authDeadline:
			close(authRelease)
			t.Fatalf("authStatus serialized Auth calls: only %d/%d entered concurrently (%v)", len(seenAuth), len(targetModes), seenAuth)
		}
	}
	close(authRelease)
	wg.Wait()

	if authCode != http.StatusOK {
		t.Fatalf("GET /api/v1/auth/status status = %d, want 200", authCode)
	}
	if len(authResp.Modes) != len(wantOrder) {
		t.Fatalf("authStatus returned %d modes, want %d", len(authResp.Modes), len(wantOrder))
	}
	for _, m := range targetModes {
		st, ok := authResp.Modes[m]
		if !ok {
			t.Fatalf("authStatus missing mode %s", m)
		}
		if st.SignedIn != wantSignedIn[m] || st.Account != "acct-"+string(m) {
			t.Fatalf("authStatus[%s] = %+v, want signedIn=%v account=acct-%s", m, st, wantSignedIn[m], m)
		}
	}
}
