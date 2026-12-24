package dy

import (
	"os/exec"
	"strings"
	"testing"
)

// Douyin's verify() settles only when its overlay reports back: one whose
// script does not load leaves it pending, and the panel stood open over
// nothing (#1360). It is "stalled" then; an overlay that shows is waited for,
// however long the user takes.
func TestPassportVerifyOverlay(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to execute the WebView script")
	}
	js := strings.Replace(passportOverlayRun, "__SCRIPT__", PassportVerifyJS(`{"account_flow":"verify","url":"https://cdn.example/verify.js"}`), 1)
	if out, err := exec.CommandContext(t.Context(), node, "-e", js).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

const passportOverlayRun = `
const el = (tag, text, shown) => ({ tagName: tag, innerText: text, querySelectorAll: () => [],
  getBoundingClientRect: () => ({ width: shown ? 400 : 0, height: shown ? 300 : 0 }) });
const getComputedStyle = () => ({ visibility: "visible" });
const innerWidth = 940, innerHeight = 780;
const run = async (verify) => {
  let now = 0;
  const Date = { now: () => now };
  const setTimeout = (fn, ms) => { now += ms; globalThis.setTimeout(fn, 0); };
  const body = { children: [el("DIV", "首页", true)] };
  let known = [];
  const document = { readyState: "complete", body, querySelectorAll: () => known, querySelector: () => null };
  const mods = { 1: function () { return 'x-tt-verify-passport-decision "second_verify" needRetry'; } };
  const req = () => ({ v: () => verify({ body, show: e => { known = [e]; }, after: ms => new Promise(r => {
    const until = now + ms;
    const poll = () => now >= until ? r() : globalThis.setTimeout(() => { now += 100; poll(); }, 0);
    poll();
  }) }) });
  req.m = mods;
  const window = { webpackChunkdouyin_web: { push: ([, , fn]) => fn(req) } };
  Object.setPrototypeOf(window.webpackChunkdouyin_web, Array.prototype);
  window.webpackChunkdouyin_web = Object.assign([], { push: ([, , fn]) => fn(req) });
  const out = await (async () => { __SCRIPT__ })();
  return { state: out.state, now };
};
const want = (name, got, state) => { if (got.state !== state) throw Error(name + ": " + JSON.stringify(got)); };
(async () => {
  want("script never loaded", await run(() => new Promise(() => {})), "stalled");
  want("an unrelated popup is no overlay", await run(({ body }) => { body.children.push(el("DIV", "保存登录信息", true)); return new Promise(() => {}); }), "stalled");
  const slow = await run(async ({ show, after }) => { await after(2000); show(el("DIV", "", true)); await after(60000); return { success: true }; });
  want("a code typed for a minute", slow, "passed");
  if (slow.now < 60000) throw Error("the overlay was not waited for");
  want("an overlay under another name", await run(async ({ body, after }) => { body.children.push(el("DIV", "身份验证", true)); await after(60000); return { success: true }; }), "passed");
  want("cancelled", await run(async ({ show, after }) => { show(el("DIV", "", true)); await after(1000); return { success: false }; }), "failed");
})().catch(e => { console.error(e.message); process.exitCode = 1; });
`
