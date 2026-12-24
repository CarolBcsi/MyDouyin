package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestFQImportTXTAndReadInPip(t *testing.T) {
	a, tt := newFQTestApp(t, nil)
	a.switchMode(modeFanqie)
	a.fqSelectRoot(fqRootShelf)
	path := filepath.Join(t.TempDir(), "孤舟.txt")
	if err := os.WriteFile(path, []byte("第一章 夜\n夜雨\n第二章 晨\n晨光"), 0600); err != nil {
		t.Fatal(err)
	}
	old := fqOpenDialogFn
	t.Cleanup(func() { fqOpenDialogFn = old })
	fqOpenDialogFn = func(mygo.OpenDialogOptions) ([]string, error) { return []string{path}, nil }
	tt.Frame()
	if err := tt.Click("导入 TXT"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return tt.HasText("孤舟") }, "import TXT")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("孤舟"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return tt.HasText("第二章 晨") }, "local directory")
	if err := tt.Click("第二章 晨"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && tt.HasText("第二章 晨") }, "local chapter")
	if err := tt.Click("小窗"); err != nil || !a.pipOn {
		t.Fatalf("open pip %v", err)
	}
	pt := ui.NewTester(a.pipView, 340, 300)
	pt.Frame()
	if !pt.HasText("第二章 晨") {
		t.Fatalf("missing chapter in pip %v", pt.Texts())
	}
	if err := pt.Click("隐身模式"); err != nil || !a.stealth.on {
		t.Fatalf("enable stealth %v", err)
	}
	if err := pt.Click("关闭隐身模式"); err != nil || a.stealth.on {
		t.Fatalf("disable stealth %v", err)
	}
	if err := pt.Click("回到主窗口"); err != nil || a.pipOn {
		t.Fatalf("return %v", err)
	}
	tt.Frame()
	if !tt.HasText("第二章 晨") {
		t.Fatal("lost reader after return")
	}
}
