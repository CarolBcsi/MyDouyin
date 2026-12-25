package app

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestUIBoldWeightSetting1545(t *testing.T) { // not parallel: every window shares the weight
	t.Cleanup(func() { setUIBoldMax(0) })
	draw := func(weight int) any {
		return ui.NewTester(func(c *ui.Context) {
			ui.Text(c, "Bold 1545").FontSize(24).FontWeight(boldWeight(weight))
		}, 200, 40).Image()
	}
	medium, bold := draw(500), draw(700)

	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true})
	a.loadSettings(file)
	tt := ui.NewTester(a.view, 1200, 900)
	tt.Frame()
	if err := tt.Click("外观与窗口"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, w := range []int{400, 500, 600, 700, 800} {
		if got := boldWeight(w); got != w {
			t.Errorf("默认 draws %d at %d", w, got)
		}
	}
	if err := tt.Click("更细 (500)"); err != nil {
		t.Fatalf("%v; texts %q", err, tt.Texts())
	}
	tt.Frame()
	for w, want := range map[int]int{0: 0, 400: 400, 500: 500, 600: 500, 700: 500} {
		if got := boldWeight(w); got != want {
			t.Errorf("at 500, %d draws at %d, want %d", w, got, want)
		}
	}
	if lighter := draw(700); !reflect.DeepEqual(lighter, medium) || reflect.DeepEqual(lighter, bold) {
		t.Error("bold text did not get lighter")
	}

	flushTestSettings(t, a)
	setUIBoldMax(0)
	(&app{}).loadSettings(file)
	if got := boldWeight(700); got != 500 {
		t.Errorf("after a restart 700 draws at %d, want 500", got)
	}
}

// A weight that can be 600 or more goes through boldWeight, or 界面粗体字重
// would leave that text as it was. danmaku.go shapes bullet comments, which
// have a weight of their own.
func TestBoldTextGoesThroughBoldWeight1545(t *testing.T) {
	t.Parallel()
	fset, files := appSources(t)
	check := func(e ast.Expr) {
		switch x := e.(type) {
		case *ast.BasicLit:
			if w, err := strconv.Atoi(x.Value); err == nil && w < 600 {
				return
			}
		case *ast.CallExpr:
			if _, name := selName(x.Fun); name == "boldWeight" {
				return
			}
		}
		t.Errorf("%s: weight not through boldWeight", fset.Position(e.Pos()))
	}
	for _, f := range files {
		danmaku := filepath.Base(fset.Position(f.Pos()).Filename) == "danmaku.go"
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if _, name := selName(x.Fun); name == "FontWeight" && len(x.Args) == 1 {
					check(x.Args[0])
				}
			case *ast.KeyValueExpr:
				if k, ok := x.Key.(*ast.Ident); ok && k.Name == "Weight" && !danmaku {
					if lit, ok := x.Value.(*ast.BasicLit); ok && lit.Kind == token.INT {
						check(lit)
					}
				}
			}
			return true
		})
	}
}
