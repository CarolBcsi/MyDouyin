package dy

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"douyin/internal/sign"
)

func decodeFieldsMap(t *testing.T, raw []byte) map[int]field {
	t.Helper()
	fs, err := fields(raw)
	if err != nil {
		t.Fatalf("fields: %v", err)
	}
	out := make(map[int]field, len(fs))
	for _, f := range fs {
		out[f.n] = f
	}
	return out
}

func TestChatDecodesReadIndexAndMessageIndices(t *testing.T) {
	t.Parallel()
	person := func(uid uint64, sec string) []byte { return pb(nil).uint(1, uid).str(5, sec) }
	setting := pb(nil).uint(4, 100).uint(5, 250).uint(8, 2)
	info := pb(nil).str(1, "0:1:1:2").uint(2, 42).
		bytes(6, pb(nil).bytes(1, person(1, "me")).bytes(1, person(2, "them"))).
		bytes(51, setting)
	msg := func(serverID, idx, idxV2, kind, from uint64, content string, ms uint64) []byte {
		return pb(nil).uint(3, serverID).uint(4, idx).uint(6, kind).uint(7, from).
			str(8, content).uint(10, ms).uint(17, idxV2)
	}
	conv := pb(nil).bytes(1, info).
		bytes(2, msg(9001, 200, 20, 7, 2, `{"text":"hello"}`, 2000)).
		bytes(2, msg(9002, 300, 30, 1, 1, `{"tips":""}`, 3000)) // empty tip skipped from Msgs but advances LastIndex

	ch, err := chat(conv, "me")
	if err != nil {
		t.Fatal(err)
	}
	if ch.ReadIndex != 250 || ch.MinIndex != 100 || ch.InboxType != 2 {
		t.Fatalf("setting info: ReadIndex=%d MinIndex=%d InboxType=%d", ch.ReadIndex, ch.MinIndex, ch.InboxType)
	}
	if ch.LastIndex != 300 || ch.LastIndexV2 != 30 || ch.LastMsgIndex() != 300 {
		t.Fatalf("last indices: LastIndex=%d LastIndexV2=%d LastMsgIndex=%d", ch.LastIndex, ch.LastIndexV2, ch.LastMsgIndex())
	}
	if len(ch.Msgs) != 1 || ch.Msgs[0].ServerID != 9001 || ch.Msgs[0].Index != 200 || ch.Msgs[0].IndexV2 != 20 {
		t.Fatalf("msgs = %+v", ch.Msgs)
	}
}

func TestChatsMergesReadAndLastIndicesAcrossPages(t *testing.T) {
	t.Parallel()
	page1 := pb(nil).bytes(1, pb(nil).
		bytes(1, pb(nil).str(1, "c1").uint(2, 11).bytes(51, pb(nil).uint(4, 10).uint(5, 100))).
		bytes(2, pb(nil).uint(4, 200).uint(6, 7).uint(7, 2).str(8, `{"text":"first"}`).uint(10, 1000))).
		uint(2, 1).uint(3, 5)
	page2 := pb(nil).bytes(1, pb(nil).
		bytes(1, pb(nil).str(1, "c1").bytes(51, pb(nil).uint(4, 20).uint(5, 250))).
		bytes(2, pb(nil).uint(4, 300).uint(6, 7).uint(7, 2).str(8, `{"text":"second"}`).uint(10, 2000).uint(17, 30)))
	pages := []pb{page1, page2}
	calls := 0
	c := &Client{signer: sign.New(ua), http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch r.URL.Path {
		case "/aweme/v1/web/user/profile/self/":
			body = []byte(`{"status_code":0,"user":{"sec_uid":"me"}}`)
		case "/v1/message/get_message_by_init":
			body = pb(nil).uint(3, 0).bytes(6, pb(nil).bytes(2043, pages[calls]))
			calls++
		default:
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}}
	c.login.Store(&login{cookie: "sessionid=s"})
	got, err := c.Chats()
	if err != nil || len(got) != 1 {
		t.Fatalf("Chats = %+v, %v", got, err)
	}
	if got[0].ReadIndex != 250 || got[0].MinIndex != 20 || got[0].LastIndex != 300 || got[0].LastIndexV2 != 30 {
		t.Fatalf("merged chat = %+v", got[0])
	}
}

func TestMarkChatReadProtocolAndValidation(t *testing.T) {
	t.Parallel()
	var gotPath, gotCookie string
	var gotRaw []byte
	var calls int
	respStatus := http.StatusOK
	respBody := pb(nil).uint(3, 0)
	respHeader := http.Header{}

	c := &Client{signer: sign.New(ua), http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		calls++
		gotPath = r.URL.Path
		gotCookie = r.Header.Get("Cookie")
		gotRaw, _ = io.ReadAll(r.Body)
		return &http.Response{StatusCode: respStatus, Status: http.StatusText(respStatus), Header: respHeader.Clone(), Body: io.NopCloser(bytes.NewReader(respBody))}, nil
	})}}
	c.login.Store(&login{cookie: "sessionid=s"})
	session := imSession(c.cookies())

	for _, tc := range []struct {
		name  string
		chat  Chat
		wantT uint64
		wantI uint64
	}{
		{
			name: "single chat uses default inbox 1",
			chat: Chat{
				ID: "0:1:1:2", ShortID: 42, ReadIndex: 100, ownerSession: session,
				Msgs: []Message{{Index: 250, Text: "hi", Time: time.UnixMilli(2000)}},
			},
			wantT: 1, wantI: 1,
		},
		{
			name: "group chat preserves inbox type and LastIndex",
			chat: Chat{
				ID: "0:2:77", ShortID: 77, InboxType: 2, Group: true, ReadIndex: 100, LastIndex: 500, ownerSession: session,
			},
			wantT: 2, wantI: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, gotRaw = 0, nil
			if err := c.MarkChatRead(tc.chat); err != nil {
				t.Fatalf("MarkChatRead: %v", err)
			}
			if calls != 1 || gotPath != "/v3/conversation/mark_read" || gotCookie != "sessionid=s" {
				t.Fatalf("calls=%d path=%q cookie=%q", calls, gotPath, gotCookie)
			}
			env := decodeFieldsMap(t, gotRaw)
			if env[1].v != imCmdMarkConversationReadV3 || env[6].v != tc.wantI {
				t.Fatalf("envelope cmd=%d inbox=%d", env[1].v, env[6].v)
			}
			reqBody := decodeFieldsMap(t, env[8].raw)
			markField, ok := reqBody[imBodyMarkConversationRead]
			if !ok {
				t.Fatalf("missing RequestBody field %d: %v", imBodyMarkConversationRead, reqBody)
			}
			mark := decodeFieldsMap(t, markField.raw)
			if string(mark[1].raw) != tc.chat.ID || mark[2].v != tc.chat.ShortID ||
				mark[3].v != tc.wantT || mark[4].v != tc.chat.LastMsgIndex() || mark[5].v != 0 {
				t.Fatalf("mark body = %+v", mark)
			}
		})
	}

	// Idempotent no-ops: already read or missing IDs/indices send nothing.
	calls = 0
	for _, noop := range []Chat{
		{ID: "", ShortID: 1, LastIndex: 10},
		{ID: "c1", ShortID: 0, LastIndex: 10},
		{ID: "c1", ShortID: 1, LastIndex: 0},
		{ID: "c1", ShortID: 1, ReadIndex: 200, LastIndex: 200},
		{ID: "c1", ShortID: 1, ReadIndex: 250, LastIndex: 200},
	} {
		if err := c.MarkChatRead(noop); err != nil {
			t.Fatalf("noop %+v returned err: %v", noop, err)
		}
	}
	if calls != 0 {
		t.Fatalf("no-op cases sent %d requests", calls)
	}

	// Account mismatch is rejected before any network call.
	mismatch := Chat{ID: "c1", ShortID: 1, LastIndex: 200, ownerSession: "other-session"}
	if err := c.MarkChatRead(mismatch); !errors.Is(err, ErrNeedLogin) || calls != 0 {
		t.Fatalf("session mismatch: err=%v calls=%d", err, calls)
	}

	// Empty proto3 all-zero response succeeds; gateway errors propagate.
	valid := Chat{ID: "c1", ShortID: 1, LastIndex: 200, ownerSession: session}
	respBody = nil
	if err := c.MarkChatRead(valid); err != nil {
		t.Fatalf("empty 200 reply failed: %v", err)
	}
	respBody = pb(nil).uint(3, 8).str(4, "need login")
	if err := c.MarkChatRead(valid); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("status 8: %v, want ErrNeedLogin", err)
	}
	respBody = pb(`{"status_code":8}`)
	if err := c.MarkChatRead(valid); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("JSON status 8: %v, want ErrNeedLogin", err)
	}
	respBody = pb(nil).uint(3, 500).str(4, "internal")
	if err := c.MarkChatRead(valid); err == nil {
		t.Fatal("non-zero status succeeded")
	}
	respStatus = http.StatusUnauthorized
	respBody = nil
	if err := c.MarkChatRead(valid); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("HTTP 401: %v, want ErrNeedLogin", err)
	}
}
