package dy

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/sign"
	"github.com/coder/websocket"
)

func TestLiveRoomStripsLoggedInCookiesAndRetriesEmptyBody(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		enterReqs  []*http.Request
		ttwidMints atomic.Int32
		enterCalls atomic.Int32
	)

	roomPayload := `{
		"status_code": 0,
		"data": {
			"room_status": 0,
			"data": [{
				"id_str": "7399001122",
				"status": 2,
				"title": "匿名WAF测试",
				"owner": {"id_str": "66", "nickname": "测试主播", "sec_uid": "sec-66", "web_rid": "909090"},
				"stats": {"user_count_str": "888"},
				"stream_url": {
					"live_core_sdk_data": {
						"pull_data": {
							"options": {
								"default_quality": {"name": "原画", "sdk_key": "origin"},
								"qualities": [
									{"name": "超清", "sdk_key": "hd", "level": 3},
									{"name": "禁用档", "sdk_key": "uhd_disabled", "level": 9, "disable": 1},
									{"name": "原画", "sdk_key": "origin", "level": 6},
									{"name": "蓝光HEVC", "sdk_key": "uhd", "level": 5}
								]
							},
							"stream_data": "{\"data\":{\"uhd_disabled\":{\"main\":{\"hls\":\"http://cdn.test/disabled.m3u8\",\"sdk_params\":\"{\\\"VCodec\\\":\\\"h264\\\"}\"}},\"origin\":{\"main\":{\"hls\":\"http://cdn.test/origin.m3u8\",\"flv\":\"http://cdn.test/origin.flv\",\"sdk_params\":\"{\\\"VCodec\\\":\\\"h264\\\"}\"}},\"uhd\":{\"main\":{\"hls\":\"http://cdn.test/uhd.m3u8\",\"flv\":\"http://cdn.test/uhd.flv\",\"sdk_params\":\"{\\\"VCodec\\\":\\\"bytevc1\\\"}\"}},\"hd\":{\"main\":{\"hls\":\"http://cdn.test/hd.m3u8\",\"sdk_params\":\"{\\\"VCodec\\\":\\\"h264\\\"}\"}}}}"
						}
					}
				}
			}]
		}
	}`

	c := &Client{
		signer: sign.New(ua),
		http: &http.Client{Transport: livePollTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "live.douyin.com" && req.URL.Path == "/" {
				if ck := req.Header.Get("Cookie"); ck != "" {
					t.Errorf("anonymous ttwid bootstrap leaked cookie: %q", ck)
				}
				n := ttwidMints.Add(1)
				hdr := make(http.Header)
				hdr.Add("Set-Cookie", "ttwid=ANON_LIVE_"+string(rune('0'+n))+"; Path=/; Domain=.douyin.com; HttpOnly")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			if req.URL.Host == "live.douyin.com" && req.URL.Path == "/webcast/room/web/enter/" {
				mu.Lock()
				enterReqs = append(enterReqs, req)
				mu.Unlock()
				call := enterCalls.Add(1)
				// Simulate empty WAF body on 1st attempt to verify fresh-ttwid retry.
				respBody := roomPayload
				if call == 1 {
					respBody = ""
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(respBody)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		})},
	}

	// Store a logged-in session full of sensitive cookies that would trigger Douyin's ticket-guard WAF empty body.
	c.login.Store(&login{
		cookie: "sessionid=SECRET_SESS; sid_tt=SECRET_SID; uid_tt=SECRET_UID; bd_ticket_guard_client_data=GUARD_DATA; ttwid=LOGGED_IN_TTWID",
	})

	v, err := c.LiveRoom(context.Background(), "909090")
	if err != nil {
		t.Fatalf("LiveRoom: %v", err)
	}

	mu.Lock()
	reqs := append([]*http.Request(nil), enterReqs...)
	mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 web/enter attempts (initial empty + refreshed retry), got %d", len(reqs))
	}

	wantCookies := []string{
		"ttwid=ANON_LIVE_1; __ac_nonce=0123407cc00a9e438deb4",
		"ttwid=ANON_LIVE_2; __ac_nonce=0123407cc00a9e438deb4",
	}
	for i, req := range reqs {
		ck := req.Header.Get("Cookie")
		if strings.Contains(ck, "sessionid") || strings.Contains(ck, "bd_ticket_guard") || strings.Contains(ck, "LOGGED_IN_TTWID") {
			t.Fatalf("attempt %d leaked logged-in cookies: %q", i, ck)
		}
		if ck != wantCookies[i] {
			t.Fatalf("attempt %d Cookie = %q, want %q", i, ck, wantCookies[i])
		}
		gotUA := req.Header.Get("User-Agent")
		q := req.URL.Query()
		if !strings.Contains(gotUA, "Chrome/") || strings.Contains(gotUA, "Edg/") || q.Get("browser_name") != "Chrome" {
			t.Fatalf("attempt %d UA/query mismatch: ua=%q browser_name=%q", i, gotUA, q.Get("browser_name"))
		}
	}

	if v.Live == nil || len(v.Live.Streams) != 3 {
		t.Fatalf("expected 3 enabled quality tiers (disabled skipped), got %+v", v.Live)
	}
	if v.Live.Streams[0].SDKKey != "origin" || v.Live.Streams[0].Codec != "h264" || !v.Live.Streams[0].H264 {
		t.Fatalf("stream[0] expected origin h264, got %+v", v.Live.Streams[0])
	}
	if v.Live.Streams[1].SDKKey != "uhd" || v.Live.Streams[1].Codec != "hevc" || v.Live.Streams[1].H264 {
		t.Fatalf("stream[1] expected uhd hevc, got %+v", v.Live.Streams[1])
	}
	if v.Live.Streams[2].SDKKey != "hd" || v.Live.Streams[2].Codec != "h264" || !v.Live.Streams[2].H264 {
		t.Fatalf("stream[2] expected hd h264, got %+v", v.Live.Streams[2])
	}
}

func TestResolveLiveShareOfflineReflowRedirectChain(t *testing.T) {
	t.Parallel()
	var reflowQueriedRoomID string
	c := &Client{
		http: &http.Client{Transport: livePollTransport(func(req *http.Request) (*http.Response, error) {
			u := req.URL.String()
			switch {
			case u == "https://v.douyin.com/iOfflineShare/":
				if !strings.Contains(req.Header.Get("User-Agent"), "Mobile") {
					t.Errorf("expected mobile User-Agent on short-link hop, got %q", req.Header.Get("User-Agent"))
				}
				hdr := make(http.Header)
				hdr.Set("Location", "https://webcast.amemv.com/douyin/webcast/reflow/73881122334455?u_code=abc&sec_uid=MS4w")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil

			case strings.HasPrefix(u, "https://webcast.amemv.com/douyin/webcast/reflow/73881122334455"):
				// Offline rooms redirect to the Douyin live plaza root, losing room_id if auto-followed!
				hdr := make(http.Header)
				hdr.Set("Location", "https://live.douyin.com/")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil

			case u == "https://live.douyin.com/":
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("<html>plaza</html>"))}, nil

			case req.URL.Host == "webcast.amemv.com" && req.URL.Path == "/webcast/room/reflow/info/":
				reflowQueriedRoomID = req.URL.Query().Get("room_id")
				body := `{"status_code":0,"data":{"room":{"id_str":"73881122334455","status":4,"owner":{"web_rid":"66554433","nickname":"下播主播真名"}}}}`
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil

			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})},
	}

	paste := "5- 长按复制此条消息，打开抖音搜索 https://v.douyin.com/iOfflineShare/ 【备用名】正在直播"
	webRID, nickname, err := c.ResolveLiveShare(context.Background(), paste)
	if err != nil {
		t.Fatalf("ResolveLiveShare: %v", err)
	}
	if reflowQueriedRoomID != "73881122334455" {
		t.Fatalf("expected reflow/info queried with room_id=73881122334455, got %q", reflowQueriedRoomID)
	}
	if webRID != "66554433" || nickname != "下播主播真名" {
		t.Fatalf("ResolveLiveShare = (%q, %q), want (66554433, 下播主播真名)", webRID, nickname)
	}
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func buildTestChatPushFrame(t *testing.T, logID uint64, internalExt string, needAck bool, msgID uint64, user, text string) []byte {
	t.Helper()
	common := pb(nil).uint(2, msgID)
	userPB := pb(nil).str(3, user)
	chatPayload := pb(nil).bytes(1, common).bytes(2, userPB).str(3, text)
	msgEntry := pb(nil).str(1, "WebcastChatMessage").bytes(2, chatPayload).uint(3, msgID)

	respPB := pb(nil).bytes(1, msgEntry).str(5, internalExt)
	if needAck {
		respPB = respPB.uint(9, 1)
	}
	gz := gzipBytes(t, respPB)
	return []byte(pb(nil).uint(2, logID).str(7, "msg").bytes(8, gz))
}

func TestLiveWSStubAndPushFrameGunzipAckAndReconnect(t *testing.T) {
	t.Parallel()
	// 1. Verify X-MS-STUB MD5 helper matches upstream format.
	wantRaw := "live_id=1,aid=6383,version_code=180800,webcast_sdk_version=1.0.14-beta.0,room_id=73001,sub_room_id=,sub_channel_id=,did_rule=3,user_unique_id=7319000000000000123,device_platform=web,device_type=,ac=,identity=audience"
	sum := md5.Sum([]byte(wantRaw))
	if got, want := LiveWSStub("73001", "7319000000000000123"), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("LiveWSStub = %q, want %q", got, want)
	}

	// 2. Verify 4 MiB gzip bomb protection on DecodeLivePushFrame.
	overLimit := gzipBytes(t, bytes.Repeat([]byte{0x08, 0x01}, (2<<20)+1024)) // > 4 MiB unzipped
	bombFrame := []byte(pb(nil).uint(2, 99).bytes(8, overLimit))
	if _, _, err := DecodeLivePushFrame(bombFrame); err == nil {
		t.Fatal("expected >4 MiB gzip PushFrame to fail decode limit")
	}

	// 3. End-to-end WebSocket test: heartbeat, gunzip, mandatory need_ack ACK frame, and reconnect.
	var (
		connNum  atomic.Int32
		signReqs atomic.Int32
	)
	ackCh := make(chan []field, 4)
	hbCh := make(chan []byte, 4)
	msgCh := make(chan LiveMessage, 8)

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("room_id") != "73001" || !strings.HasPrefix(q.Get("signature"), "XBOGUS_") {
			http.Error(w, "missing params", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Cookie") != "ttwid=ANON_WS" || r.Header.Get("Origin") != "https://live.douyin.com" {
			http.Error(w, "bad headers", http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		n := connNum.Add(1)
		if n == 1 {
			// Send gzipped PushFrame requiring ACK, read client's ACK + HB, then drop socket to trigger reconnect.
			frame1 := buildTestChatPushFrame(t, 424242, "ext_seq_1", true, 9001, "观众A", "第一条抖音弹幕")
			_ = conn.Write(r.Context(), websocket.MessageBinary, frame1)

			for range 2 {
				rctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
				_, incoming, rerr := conn.Read(rctx)
				cancel()
				if rerr != nil {
					break
				}
				if bytes.Equal(incoming, []byte{0x3a, 0x02, 'h', 'b'}) {
					select {
					case hbCh <- incoming:
					default:
					}
					continue
				}
				if fs, ferr := fields(incoming); ferr == nil && string(protoField(fs, 7).raw) == "ack" {
					ackCh <- fs
				}
			}
			_ = conn.Close(websocket.StatusGoingAway, "drop")
			return
		}

		// Reconnected socket: send second chat message (need_ack=false) and stay open until client closes.
		frame2 := buildTestChatPushFrame(t, 424243, "ext_seq_2", false, 9002, "观众B", "重连后抖音弹幕")
		_ = conn.Write(r.Context(), websocket.MessageBinary, frame2)
		<-r.Context().Done()
	}))
	defer wsSrv.Close()

	c := &Client{http: wsSrv.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stop, err := c.LiveConnectWS(ctx, LiveWSConfig{
		RoomID:            "73001",
		Cookie:            "ttwid=ANON_WS",
		WSURL:             "ws" + strings.TrimPrefix(wsSrv.URL, "http"),
		HeartbeatInterval: 25 * time.Millisecond,
		Backoff:           func(context.Context, int) error { return nil },
		Sign: func(_ context.Context, realRoomID, uid, stub string) (string, error) {
			signReqs.Add(1)
			if stub != LiveWSStub(realRoomID, uid) {
				t.Errorf("unexpected stub %q", stub)
			}
			return "XBOGUS_" + stub[:8], nil
		},
	}, func(msgs []LiveMessage) {
		for _, m := range msgs {
			msgCh <- m
		}
	})
	if err != nil {
		t.Fatalf("LiveConnectWS: %v", err)
	}
	defer stop()

	// Verify mandatory ACK PushFrame fields (field 2 = 424242, field 7 = "ack", field 8 = "ext_seq_1").
	select {
	case ackFields := <-ackCh:
		if gotLog := protoField(ackFields, 2).v; gotLog != 424242 {
			t.Fatalf("ACK log_id = %d, want 424242", gotLog)
		}
		if gotType := string(protoField(ackFields, 7).raw); gotType != "ack" {
			t.Fatalf("ACK payload_type = %q, want ack", gotType)
		}
		if gotExt := string(protoField(ackFields, 8).raw); gotExt != "ext_seq_1" {
			t.Fatalf("ACK internal_ext = %q, want ext_seq_1", gotExt)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for mandatory need_ack ACK frame")
	}

	// Verify 0x3a 0x02 'h' 'b' heartbeat was sent.
	select {
	case hb := <-hbCh:
		if !bytes.Equal(hb, []byte{0x3a, 0x02, 'h', 'b'}) {
			t.Fatalf("unexpected heartbeat bytes: %x", hb)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for heartbeat frame")
	}

	// Verify both pre-drop and post-reconnect gzipped messages arrived.
	var gotTexts []string
	for len(gotTexts) < 2 {
		select {
		case m := <-msgCh:
			gotTexts = append(gotTexts, m.User+":"+m.Text)
		case <-ctx.Done():
			t.Fatalf("timed out waiting for reconnected messages, got %v", gotTexts)
		}
	}
	if gotTexts[0] != "观众A:第一条抖音弹幕" || gotTexts[1] != "观众B:重连后抖音弹幕" {
		t.Fatalf("unexpected decoded messages: %v", gotTexts)
	}
	if signReqs.Load() < 2 {
		t.Fatalf("expected Sign callback invoked on initial connect and reconnect, got %d", signReqs.Load())
	}
}
