package dy

import (
	"bytes"
	"io"
	"net/http"
	"testing"
)

func TestOlderMessages1396(t *testing.T) {
	t.Parallel()
	var request []byte
	page := pb(nil).bytes(1, pb(nil).uint(4, 99).uint(6, 7).str(8, `{"text":"hello"}`).str(14, "me")).
		bytes(1, pb(nil).uint(4, 98).uint(6, 8).str(8, `{"itemId":"42","content_title":"sunrise"}`)).uint(2, 98)
	c := &Client{http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/message/get_by_conversation" || r.Method != "POST" {
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		request, _ = io.ReadAll(r.Body)
		body := pb(nil).bytes(6, pb(nil).bytes(301, page))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}}
	c.login.Store(&login{cookie: "sessionid=mock"})
	ch := Chat{ID: "group", ShortID: 7, Group: true, InboxType: 2, ownerSession: imSession(c.cookies()), ownerSecUID: "me"}
	msgs, next, err := c.OlderMessages(ch, 100)
	if err != nil || next != 98 || len(msgs) != 2 || msgs[0].Share.Title != "sunrise" || msgs[1].Text != "hello" || !msgs[1].Mine {
		t.Fatalf("messages=%+v next=%d err=%v", msgs, next, err)
	}
	env := decodeFieldsMap(t, request)
	body := decodeFieldsMap(t, decodeFieldsMap(t, env[8].raw)[301].raw)
	if env[1].v != 301 || env[6].v != 2 || string(body[1].raw) != ch.ID || body[2].v != 2 || body[3].v != 7 || body[4].v != 1 || body[5].v != 100 || body[6].v != 50 {
		t.Fatal("wrong group history request")
	}
	page = pb(nil).uint(2, 80).uint(3, 0)
	if _, next, err = c.OlderMessages(ch, next); err != nil || next != 0 {
		t.Fatalf("end of history: %d, %v", next, err)
	}
	request = nil
	c.login.Store(&login{cookie: "sessionid=other"})
	if _, _, err := c.OlderMessages(ch, 100); err != ErrNeedLogin || request != nil {
		t.Fatal("old chat used after account switch")
	}
}
