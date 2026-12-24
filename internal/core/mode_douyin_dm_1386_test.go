package core

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"douyin/internal/dy"
)

// The iOS 私信 page shows a sent picture and answers in text (#1386).
func TestDouyinDMPictureAndSend(t *testing.T) {
	t.Parallel()
	pic, err := dy.DecodeDMChatForTest(27, `{"resource_url":{"oid":"p","thumb_url_list":["https://p.douyinpic.com/small"],"origin_url_list":["https://p.douyinpic.com/whole"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	pic.Msgs[0].Time = time.UnixMilli(1765764001000)
	api := &fakeDYAPI{chats: []dy.Chat{{ID: "0:1:111:222", Peer: dy.User{Name: "小明"}, Msgs: pic.Msgs}}}
	c := startCore(t, Config{})
	m := newTestDYMode(t, api, true)
	m.e.apiBase, m.e.token = c.env.apiBase, c.env.token
	m.dm.fetchBinary = func(_ context.Context, raw string) ([]byte, error) { return []byte(raw), nil }
	c.modes[ModeDouyin].a = m
	const path = "/api/v1/douyin/dms/0:1:111:222"

	var th DMThread
	if st := call(t, c, "GET", path, nil, &th); st != http.StatusOK || len(th.Messages) != 1 || th.Messages[0].Kind != "picture" {
		t.Fatalf("status %d, thread %+v", st, th)
	}
	for suffix, want := range map[string]string{"": "https://p.douyinpic.com/small", "&full=1": "https://p.douyinpic.com/whole"} {
		resp, err := http.Get(th.Messages[0].Image + suffix)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(got) != want {
			t.Fatalf("picture%s = %q, want %q", suffix, got, want)
		}
	}

	if st := call(t, c, "POST", path, DMSendRequest{Text: "  好的 "}, &th); st != http.StatusOK {
		t.Fatalf("send: status %d", st)
	}
	if len(api.sendDMCalls) != 1 || api.sendDMCalls[0].text != "好的" || api.sendDMCalls[0].chat.ID != "0:1:111:222" {
		t.Fatalf("sent %+v", api.sendDMCalls)
	}
	if last := th.Messages[len(th.Messages)-1]; len(th.Messages) != 2 || !last.Mine || last.Text != "好的" {
		t.Fatalf("after sending: %+v", th.Messages)
	}
	call(t, c, "GET", path, nil, &th)
	if len(th.Messages) != 2 {
		t.Fatalf("read again: %+v, want the sent message kept", th.Messages)
	}

	if st := call(t, c, "POST", path, DMSendRequest{Text: " "}, nil); st != http.StatusBadRequest {
		t.Fatalf("empty text: status %d, want 400", st)
	}
	api.sendDMErr = errors.New("私信发送受限")
	if st := call(t, c, "POST", path, DMSendRequest{Text: "再发"}, nil); st < 400 {
		t.Fatalf("refused by Douyin: status %d", st)
	}
	if len(api.sendDMCalls) != 2 {
		t.Fatalf("%d sends, want the refused one tried once", len(api.sendDMCalls))
	}
}
