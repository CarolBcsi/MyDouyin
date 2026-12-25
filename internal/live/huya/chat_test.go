package huya

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"douyin/internal/live"
)

const chatCookie = "yyuid=1234567; udb_passdata=PASS; udb_biztoken=BIZ; guid=G1"

// fakeHuyaSocket plays Huya's web socket for one send: it answers the
// cookie check with validate and sendMessage with status/toast, and keeps
// what it was sent.
type fakeHuyaSocket struct {
	validate   int64
	status     int64
	toast      string
	launchGUID string
	topRet     int64
	sendEmpty  bool

	mu          sync.Mutex
	launchCount int
	verify      tarsFields // WSVerifyCookieReq
	wup         tarsFields // the RequestPacket
	send        tarsFields // SendMessageReq
	user        tarsFields // its UserId
	wupLen      int        // the WUP's length prefix
	wupRaw      int        // its actual size
}

func (f *fakeHuyaSocket) serve(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	for {
		_, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var cmd tarsFields
		tarsReadFields(data, &cmd)
		typ, _ := cmd.getInt(0)
		body, _ := cmd.getBytes(1)
		f.mu.Lock()
		switch typ {
		case wsCmdVerifyCookieReq:
			tarsReadFields(body, &f.verify)
			var rsp []byte
			rsp = TarsWriteInt(rsp, 0, f.validate)
			f.mu.Unlock()
			_ = conn.Write(r.Context(), websocket.MessageBinary, wsCommand(wsCmdVerifyCookieRsp, rsp))
			continue
		case wsCmdWupReq:
			f.wupLen, f.wupRaw = int(binary.BigEndian.Uint32(body)), len(body)
			tarsReadFields(body[4:], &f.wup)
			fn, _ := f.wup.getStr(6)
			buf, _ := f.wup.getBytes(7)
			if fn == "wsLaunch" {
				f.launchCount++
				guid := f.launchGUID
				f.mu.Unlock()
				var rsp []byte
				rsp = TarsWriteStr(rsp, 0, guid)
				out := wsCommand(wsCmdWupRsp, encodeWup("launch", "wsLaunch", "tRsp", tarsWriteStruct(nil, 0, rsp), 1))
				_ = conn.Write(r.Context(), websocket.MessageBinary, out)
				continue
			}
			var wrap tarsFields
			tarsReadFields(tarsReadBytesMap(buf)["tReq"], &wrap)
			req, _ := wrap.getBytes(0)
			tarsReadFields(req, &f.send)
			user, _ := f.send.getBytes(0)
			tarsReadFields(user, &f.user)

			var rsp []byte
			rsp = TarsWriteInt(rsp, 0, f.status)
			rsp = tarsWriteStruct(rsp, 1, nil)
			rsp = TarsWriteStr(rsp, 2, f.toast)
			topRet := f.topRet
			sendEmpty := f.sendEmpty
			f.mu.Unlock()
			if sendEmpty {
				empty := encodeWup("liveui", "sendMessage", "tRsp", nil, 1)
				if err := conn.Write(r.Context(), websocket.MessageBinary, wsCommand(wsCmdWupRsp, empty)); err != nil {
					return
				}
			}
			if topRet != 0 {
				var pkt []byte
				pkt = TarsWriteInt(pkt, 1, 3)
				pkt = TarsWriteInt(pkt, 4, 1)
				pkt = TarsWriteStr(pkt, 5, "liveui")
				pkt = TarsWriteStr(pkt, 6, "sendMessage")
				pkt = TarsWriteBytes(pkt, 7, tarsWriteBytesMap(nil, 0, "", TarsWriteInt(nil, 0, topRet)))
				framed := append(binary.BigEndian.AppendUint32(nil, uint32(4+len(pkt))), pkt...)
				_ = conn.Write(r.Context(), websocket.MessageBinary, wsCommand(wsCmdWupRsp, framed))
				continue
			}
			out := wsCommand(wsCmdWupRsp, encodeWup("liveui", "sendMessage", "tRsp", tarsWriteStruct(nil, 0, rsp), 1))
			_ = conn.Write(r.Context(), websocket.MessageBinary, out)
			continue
		}
		f.mu.Unlock()
	}
}

func newChatProvider(t *testing.T, sock *fakeHuyaSocket, cookie string) *Provider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(sock.serve))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasPrefix(req.URL.String(), "https://mp.huya.com/cache.php?") {
			return &http.Response{StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(buildMobileResponseJSON(defaultMobileRates(), "ON")))}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	p := NewProvider(client, func() string { return cookie })
	p.wsURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	return p
}

func TestHuyaSendChatVerifiesCookieThenSends(t *testing.T) {
	sock := &fakeHuyaSocket{}
	p := newChatProvider(t, sock, chatCookie)
	if !p.CanChat() {
		t.Fatal("CanChat with yyuid and udb_passdata")
	}
	msg, err := p.SendChat(t.Context(), "10188", "主播加油")
	if err != nil {
		t.Fatal(err)
	}
	if msg.Platform != live.PlatformHuya || msg.Text != "主播加油" || msg.ID != "" {
		t.Fatalf("receipt %+v", msg)
	}

	if uid, _ := sock.verify.getInt(0); uid != 1234567 {
		t.Errorf("verify lUid = %d", uid)
	}
	if ck, _ := sock.verify.getStr(2); ck != chatCookie {
		t.Errorf("verify sCookie = %q", ck)
	}
	if autoReg, ok := sock.verify.getInt(4); !ok || autoReg != 1 {
		t.Errorf("verify bAutoRegisterUid = (%d, %v), want (1, true)", autoReg, ok)
	}
	if ua, _ := sock.verify.getStr(1); ua != chatHuyaUA {
		t.Errorf("verify sUA = %q, want %q", ua, chatHuyaUA)
	}
	if sock.wupLen != sock.wupRaw {
		t.Errorf("WUP length prefix %d, packet %d bytes", sock.wupLen, sock.wupRaw)
	}
	if v, _ := sock.wup.getInt(1); v != 3 {
		t.Errorf("WUP version %d", v)
	}
	servant, _ := sock.wup.getStr(5)
	fn, _ := sock.wup.getStr(6)
	if servant != "liveui" || fn != "sendMessage" {
		t.Errorf("WUP call %s.%s", servant, fn)
	}
	if text, _ := sock.send.getStr(3); text != "主播加油" {
		t.Errorf("sContent = %q", text)
	}
	// The presenter is the room's anchor uid (998877 in the mock room).
	for _, tag := range []byte{1, 2, 8} {
		if v, _ := sock.send.getInt(tag); v != 998877 {
			t.Errorf("SendMessageReq tag %d = %d", tag, v)
		}
	}
	if _, ok := sock.send.getBytes(10); !ok {
		t.Errorf("SendMessageReq missing tag 10 (tSenceFormat)")
	}
	if v, ok := sock.send.getInt(11); !ok || v != 0 {
		t.Errorf("SendMessageReq tag 11 (iMessageMode) = (%d, %v)", v, ok)
	}
	if uid, _ := sock.user.getInt(0); uid != 1234567 {
		t.Errorf("UserId.lUid = %d", uid)
	}
	if guid, _ := sock.user.getStr(1); guid != "G1" {
		t.Errorf("UserId.sGuid = %q", guid)
	}
	if dev, ok := sock.user.getStr(6); !ok || dev != "chrome" {
		t.Errorf("UserId.sDeviceInfo = (%q, %v), want chrome", dev, ok)
	}
	if _, ok := sock.user.getStr(7); !ok {
		t.Errorf("UserId missing tag 7 (sQIMEI)")
	}
	if ua, _ := sock.user.getStr(3); ua != chatHuyaUA {
		t.Errorf("UserId.sHuYaUA = %q, want %q", ua, chatHuyaUA)
	}
	if ck, _ := sock.user.getStr(4); ck != chatCookie {
		t.Errorf("UserId.sCookie = %q", ck)
	}
}

func TestHuyaSendChatLaunchesGUIDWhenMissing(t *testing.T) {
	cookieNoGUID := "yyuid=1234567; udb_biztoken=BIZ"
	sock := &fakeHuyaSocket{launchGUID: "0123456789abcdef0123456789abcdef"}
	p := newChatProvider(t, sock, cookieNoGUID)
	if _, err := p.SendChat(t.Context(), "10188", "你好"); err != nil {
		t.Fatal(err)
	}
	if sock.launchCount != 1 {
		t.Fatalf("launchCount = %d, want 1", sock.launchCount)
	}
	if g, _ := sock.verify.getStr(3); g != sock.launchGUID {
		t.Errorf("verify sGuid = %q, want %q", g, sock.launchGUID)
	}
	if g, _ := sock.user.getStr(1); g != sock.launchGUID {
		t.Errorf("UserId.sGuid = %q, want %q", g, sock.launchGUID)
	}

	sockFallback := &fakeHuyaSocket{}
	pFallback := newChatProvider(t, sockFallback, cookieNoGUID)
	if _, err := pFallback.SendChat(t.Context(), "10188", "你好"); err != nil {
		t.Fatal(err)
	}
	if g, _ := sockFallback.verify.getStr(3); len(g) != 32 {
		t.Errorf("fallback verify sGuid len = %d (%q), want 32", len(g), g)
	}
}

func TestHuyaDanmakuAuthenticatesAndDecodesSelfOnlyPush(t *testing.T) {
	verified := make(chan int64, 1)
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var cmd tarsFields
			tarsReadFields(data, &cmd)
			typ, _ := cmd.getInt(0)
			body, _ := cmd.getBytes(1)
			if typ == wsCmdVerifyCookieReq {
				var req tarsFields
				tarsReadFields(body, &req)
				autoReg, _ := req.getInt(4)
				select {
				case verified <- autoReg:
				default:
				}
				_ = conn.Write(r.Context(), websocket.MessageBinary, wsCommand(wsCmdVerifyCookieRsp, TarsWriteInt(nil, 0, 0)))

				// Push a self-only message (ePushType=7, sGroupId="").
				var user []byte
				user = TarsWriteStr(user, 2, "GZ")
				var notice []byte
				notice = tarsWriteStruct(notice, 0, user)
				notice = TarsWriteStr(notice, 3, "123")
				var push []byte
				push = TarsWriteInt(push, 0, 7)    // ePushType = 7 (self-only)
				push = TarsWriteInt(push, 1, 1400) // uri = 1400
				push = TarsWriteBytes(push, 2, notice)
				push = TarsWriteInt(push, 3, 2)
				push = TarsWriteStr(push, 4, "") // empty groupId
				_ = conn.Write(r.Context(), websocket.MessageBinary, wsCommand(7, push))
				<-done
				return
			}
		}
	}))
	defer srv.Close()
	defer close(done)

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasPrefix(req.URL.String(), "https://mp.huya.com/cache.php?") {
			return &http.Response{StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(buildMobileResponseJSON(defaultMobileRates(), "ON")))}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	p := NewProvider(client, func() string { return "yyuid=1234567; udb_biztoken=BIZ" })
	p.wsURL = "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got := make(chan live.DanmakuMsg, 1)
	go func() {
		_ = p.ConnectDanmaku(ctx, "10188", func(m live.DanmakuMsg) {
			if !m.SuperChat {
				select {
				case got <- m:
				default:
				}
			}
		})
	}()

	select {
	case autoReg := <-verified:
		if autoReg != 1 {
			t.Fatalf("receive WS bAutoRegisterUid = %d, want 1", autoReg)
		}
	case <-ctx.Done():
		t.Fatal("receive WS did not send WSVerifyCookieReq")
	}
	select {
	case m := <-got:
		if m.User != "GZ" || m.Text != "123" {
			t.Fatalf("got self-only push %+v, want GZ: 123", m)
		}
	case <-ctx.Done():
		t.Fatal("did not receive ePushType=7 self-only danmaku")
	}
}

func TestHuyaSendChatFailures(t *testing.T) {
	t.Run("cookie refused", func(t *testing.T) {
		p := newChatProvider(t, &fakeHuyaSocket{validate: 1}, chatCookie)
		if _, err := p.SendChat(t.Context(), "10188", "hi"); !errors.Is(err, live.ErrChatLoginExpired) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("message refused", func(t *testing.T) {
		p := newChatProvider(t, &fakeHuyaSocket{status: 5, toast: "您已被禁言"}, chatCookie)
		_, err := p.SendChat(t.Context(), "10188", "hi")
		var rej *live.ChatRejected
		if !errors.As(err, &rej) || rej.Code != 5 || rej.Msg != "您已被禁言" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("phone not bound", func(t *testing.T) { // #1564: the reply has no words of its own
		p := newChatProvider(t, &fakeHuyaSocket{status: 905}, chatCookie)
		_, err := p.SendChat(t.Context(), "10188", "hi")
		if err == nil || !strings.Contains(err.Error(), "绑定手机号") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing status before rejection", func(t *testing.T) {
		p := newChatProvider(t, &fakeHuyaSocket{sendEmpty: true, status: 5}, chatCookie)
		_, err := p.SendChat(t.Context(), "10188", "hi")
		var rej *live.ChatRejected
		if !errors.As(err, &rej) || rej.Code != 5 {
			t.Fatalf("expected rejection after incomplete receipt, got %v", err)
		}
	})
	t.Run("wup top-level error", func(t *testing.T) {
		p := newChatProvider(t, &fakeHuyaSocket{topRet: -101}, chatCookie)
		_, err := p.SendChat(t.Context(), "10188", "hi")
		var rej *live.ChatRejected
		if !errors.As(err, &rej) || rej.Code != -101 {
			t.Fatalf("expected wup top-level rejection, got %v", err)
		}
	})
	t.Run("signed out", func(t *testing.T) {
		// A uid alone (no udb_* login) can't chat.
		p := newChatProvider(t, &fakeHuyaSocket{}, "yyuid=1234567")
		if p.CanChat() {
			t.Fatal("CanChat without a udb login")
		}
		if _, err := p.SendChat(t.Context(), "10188", "hi"); !errors.Is(err, live.ErrChatSignedOut) {
			t.Fatalf("err = %v", err)
		}
	})
}
