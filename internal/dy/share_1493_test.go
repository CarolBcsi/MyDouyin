package dy

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"douyin/internal/sign"
)

// sendAnswer is what /v1/message/send answers, with the check a message got.
func sendAnswer(status, id, state uint64, check string) string {
	info := pb(nil).uint(1, id).uint(3, state).str(6, check)
	body := pb(nil).bytes(100, info)
	return base64.StdEncoding.EncodeToString(pb(nil).uint(1, 100).uint(3, status).str(4, "").bytes(6, body))
}

const (
	oldIdentity = `{"status_code":7914,"extra":"{\"identity_token_check_status\":\"fail\"}","status_msg":{"msg_content":{"tips":"设备身份已失效"}}}`
	wantsVerify = `{"status_code":10000,"decision_conf":"{\"code\":\"10000\",\"type\":\"verify\"}"}`
)

// #1493: Douyin's page sends a turned down message again by itself, so the
// share waits for that answer instead of calling the first one a failure.
func TestShareWaitsForThePageToSendAgain(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to execute the WebView script")
	}
	t.Setenv("HOME", t.TempDir())
	w := &fakeWeb{replies: []string{`{"dry":true}`}}
	c := &Client{}
	c.SetWeb(w)
	c.ShareTo(Video{ID: "1"}, Sharee{ID: "sec-1", Name: "张三"}, false)
	m := shareDeadline.FindStringSubmatch(w.scripts[0])
	if m == nil {
		t.Fatal("the share script is not told its deadline")
	}
	sent, old, ticket, verify := sendAnswer(0, 7, 0, ""), sendAnswer(0, 7, 3, oldIdentity), sendAnswer(3, 0, 0, ""), sendAnswer(0, 7, 3, wantsVerify)
	script := shareListDOM + `
async function run(answers) {
  now = 0;
  const Date = {now: () => ` + m[1] + ` - 45000 + now};
  const pending = [];
  // Time passes in the script's sleeps: answers come as it does.
  const tick = globalThis.setTimeout;
  const setTimeout = (fn, ms) => { now += ms; for (const p of pending.splice(0)) (p.at <= now ? p.run() : pending.push(p)); fn(); };
  class XMLHttpRequest {
    open() {}
    addEventListener(_, fn) { this.done = fn; }
    getResponseHeader(h) { return this.headers?.[h] ?? null; }
    send() {}
  }
  const window = {}, icon = new Element('span'), input = new HTMLInputElement('input'), button = new Element('button', '分享');
  input.type = 'text';
  // As Douyin's page: each message is its own request, the next one begun after a turned down answer.
  const post = (i) => {
    const a = answers[i];
    if (!a) return;
    pending.push({at: now + a.begin, run() {
      const x = new XMLHttpRequest();
      x.open('POST', 'https://imapi.douyin.com/v1/message/send');
      x.send();
      pending.push({at: now + a.takes, run() {
        x.status = a.http || 200; x.headers = a.headers;
        x.response = Uint8Array.from(atob(a.body), c => c.charCodeAt(0)).buffer;
        x.done();
        post(i + 1);
      }});
    }});
  };
  button.click = () => post(0);
  const row = new Element('div', '', new Element('div', '', new Element('img'), new Element('span', '张三'), button));
  const list = new Element('div', '', row);
  list.scrollHeight = list.clientHeight = 100;
  const document = new Element('div', '', new Element('div', '', new Element('span', '分享给朋友'), input, list));
  document.querySelector = () => icon;
  const result = await (async () => {` + w.scripts[0] + `})();
  return {result, end: now};
}
const want = (label, ok, got) => { if (!ok) throw Error(label + ': ' + JSON.stringify(got)); };
(async () => {
  const [sent, old, ticket, verify] = ` + string(mustJSON([]string{sent, old, ticket, verify})) + `;
  let got = await run([{begin: 100, takes: 300, body: sent}]);
  want('sent at once', got.result.receipt?.body === sent && got.end < 1500, got);
  got = await run([{begin: 100, takes: 300, body: old}, {begin: 2000, takes: 4000, body: sent}]);
  want('new identity', got.result.receipt?.body === sent, got);
  got = await run([{begin: 100, takes: 300, body: ticket}, {begin: 500, takes: 300, body: sent}]);
  want('new ticket', got.result.receipt?.body === sent, got);
  got = await run([{begin: 100, takes: 300, body: old}]);
  want('not sent again', got.result.receipt?.body === old && got.end < 8000, got);
  got = await run([{begin: 100, takes: 300, body: old}, {begin: 2000, takes: 60000, body: sent}]);
  want('second answer never came', got.result.clicked === true && !got.result.receipt, got);
  got = await run([{begin: 100, takes: 300, body: verify}]);
  want('verification asked', got.result.receipt?.body === verify && got.end < 1500, got);
  got = await run([{begin: 100, takes: 300, http: 403, body: '', headers: {'x-vc-bdturing-parameters': 'Y2FwdGNoYQ=='}}]);
  want('verification in a header', got.result.receipt?.captcha === 'Y2FwdGNoYQ==' && got.end < 1500, got);
})().catch(e => { console.error(e); process.exitCode = 1; });`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("share script: %v: %s", err, out)
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// #1493: what Douyin wants before it takes a share comes back as such, for
// the app to open it, not as a failure to send.
func TestShareSaysWhatDouyinWants(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reply := func(r map[string]any) string { return string(mustJSON(map[string]any{"receipt": r})) }
	signedIn := []Cookie{{Name: "sessionid", Value: "s"}}
	for _, tc := range []struct {
		name    string
		reply   string
		cookies []Cookie
		want    error
		script  string // what the verification is asked with
	}{
		{name: "sent", reply: reply(map[string]any{"http": 200, "body": sendAnswer(0, 7, 0, "")}), cookies: signedIn},
		{name: "verification in the receipt", reply: reply(map[string]any{"http": 200, "body": sendAnswer(0, 7, 3, wantsVerify)}), cookies: signedIn, want: ErrVerify, script: base64.StdEncoding.EncodeToString([]byte(`{"code":"10000","type":"verify"}`))},
		{name: "verification in a header", reply: reply(map[string]any{"http": 403, "captcha": "Y2FwdGNoYQ=="}), cookies: signedIn, want: ErrVerify, script: "Y2FwdGNoYQ=="},
		{name: "signed out", cookies: []Cookie{{Name: "ttwid", Value: "t"}}, want: ErrNeedLogin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &fakeWeb{replies: []string{tc.reply}, cookies: tc.cookies}
			c := &Client{signer: sign.New(ua), http: &http.Client{Transport: funcRT(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })}}
			c.SetWeb(w)
			err := c.ShareTo(Video{ID: "1"}, Sharee{ID: "sec-1", Name: "张三"}, false)
			if !errors.Is(err, tc.want) || tc.want == nil && err != nil {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.want == ErrNeedLogin && len(w.loads)+len(w.scripts) != 0 {
				t.Errorf("the page was driven signed out: %v", w.loads)
			}
			var challenge *IMVerifyError
			if errors.As(err, &challenge) != (tc.script != "") || challenge != nil && !strings.Contains(challenge.Script(), tc.script) {
				t.Errorf("challenge = %+v", challenge)
			}
		})
	}
}
