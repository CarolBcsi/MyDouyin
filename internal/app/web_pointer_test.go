package app

import (
	"testing"

	"github.com/MoeForge/moejs"
)

type pointerMoveEvent struct {
	Type    string `json:"type"`
	ClientX int    `json:"clientX"`
	ClientY int    `json:"clientY"`
}

func runPointerScript(t *testing.T, rt *moejs.Runtime, name, src string) moejs.Value {
	t.Helper()
	sc, err := moejs.CompileScript(name, src)
	if err != nil {
		t.Fatalf("CompileScript(%s): %v", name, err)
	}
	val, err := rt.RunScript(sc)
	if err != nil {
		t.Fatalf("RunScript(%s): %v", name, err)
	}
	return val
}

// pointerDocument runs pointerSeenJS in a document of its own, as WebKit
// preloads it, with a DOM of what the scripts touch, and returns it.
func pointerDocument(t *testing.T) *moejs.Runtime {
	t.Helper()
	rt := moejs.NewRuntime(moejs.Options{})
	runPointerScript(t, rt, "dom.js", `
var window = globalThis, innerWidth = 800, innerHeight = 600;
var listeners = [], given = [];
function addEventListener(type, fn) { listeners.push({ type, fn }); }
function MouseEvent(type, init) { Object.assign(this, init, { type, isTrusted: false }); }
function setTimeout(fn) { fn(); }
var document = { dispatchEvent(e) { given.push(e); listeners.forEach(l => l.type === e.type && l.fn(e)); return true; } };
function realMove() { listeners.forEach(l => l.type === "mousemove" && l.fn({ type: "mousemove", isTrusted: true })); }
`)
	runPointerScript(t, rt, "pointer_seen.js", pointerSeenJS)
	return rt
}

func givenPointerMoves(t *testing.T, rt *moejs.Runtime) []pointerMoveEvent {
	t.Helper()
	val := runPointerScript(t, rt, "given.js", "given")
	var out []pointerMoveEvent
	if err := rt.Unmarshal(val, &out); err != nil {
		t.Fatalf("Unmarshal(given): %v", err)
	}
	return out
}

// warm runs pointerWarmJS as page runs it, a script that may await, and
// returns how many moves the document was given in all.
func warm(t *testing.T, rt *moejs.Runtime) int {
	t.Helper()
	runPointerScript(t, rt, "pointer_warm.js", "(async () => {\n"+pointerWarmJS+"\n})()")
	return len(givenPointerMoves(t, rt))
}

// A document that saw no move of the pointer gets one, once, which lets
// Douyin's SDK send its requests (#363, #421).
func TestPointerWarmGivesOneMovePerDocument(t *testing.T) {
	t.Parallel()
	rt := pointerDocument(t)
	if n := warm(t, rt); n != 1 {
		t.Fatalf("%d moves given to a document that saw none, want 1", n)
	}
	moves := givenPointerMoves(t, rt)
	if len(moves) != 1 || moves[0].Type != "mousemove" || moves[0].ClientX != 400 || moves[0].ClientY != 300 {
		t.Errorf("given %+v, want one mousemove at (400, 300)", moves)
	}
	if n := warm(t, rt); n != 1 {
		t.Errorf("%d moves given after the page was asked again, want still 1", n)
	}
	if n := warm(t, pointerDocument(t)); n != 1 {
		t.Errorf("%d moves given to the next document, want 1", n)
	}
}

// A document the real pointer moved over gets no move of ours: a captcha
// there sees the user's alone.
func TestPointerWarmLeavesRealMovesAlone(t *testing.T) {
	t.Parallel()
	rt := pointerDocument(t)
	runPointerScript(t, rt, "real_move.js", "realMove()")
	if n := warm(t, rt); n != 0 {
		t.Errorf("%d moves given to a document the pointer moved over, want 0", n)
	}
}
