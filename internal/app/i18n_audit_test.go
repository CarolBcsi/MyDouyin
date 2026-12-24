package app

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// go test -run TestEnglishHasEveryString -i18n.missing=FILE writes the
// strings enText lacks to FILE as Go map lines, to fill in.
var i18nMissing = flag.String("i18n.missing", "", "write the strings enText lacks to this file")

// -i18n.pkgs=../bili,../dy adds packages whose strings reach the window
// (zones, presets, errors in toasts) to what -i18n.missing lists.
var i18nPkgs = flag.String("i18n.pkgs", "", "other package folders to scan, comma-separated")

// DY_I18N_MISSED=FILE go test . lists in FILE each string the tests' views
// showed whose English still has Chinese: what enText lacks, besides the
// titles and names the fixtures hold.
func init() {
	path := os.Getenv("DY_I18N_MISSED")
	if path == "" {
		return
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	trMissed = func(zh, en string) {
		mu.Lock()
		defer mu.Unlock()
		if seen[zh] {
			return
		}
		seen[zh] = true
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		fmt.Fprintf(f, "%s\t%s\n", strconv.Quote(zh), strconv.Quote(en))
		f.Close()
	}
}

// shownString is a Chinese string of the code the window can show: a
// literal, a format, or a template made of a + chain.
type shownString struct {
	key, at string
}

// appSources parses the package's own files, its tests and i18n left out.
func appSources(t *testing.T) (*token.FileSet, []*ast.File) {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if *i18nPkgs != "" {
		for _, dir := range strings.Split(*i18nPkgs, ",") {
			more, _ := filepath.Glob(filepath.Join(dir, "*.go"))
			names = append(names, more...)
		}
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "i18n") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return fset, files
}

func selName(e ast.Expr) (pkg, name string) {
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if id, ok := sel.X.(*ast.Ident); ok {
			return id.Name, sel.Sel.Name
		}
		return "", sel.Sel.Name
	}
	if id, ok := e.(*ast.Ident); ok {
		return "", id.Name
	}
	return "", ""
}

func hanLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

// notShown says whether n, a node holding a literal, keeps it from the
// window: logs, comparisons, switch cases, map keys, strings' and regexp's
// arguments.
func notShown(n ast.Node, lit ast.Expr) bool {
	switch x := n.(type) {
	case *ast.CallExpr:
		pkg, name := selName(x.Fun)
		switch pkg {
		case "log", "strings", "regexp", "bytes", "slices", "utf8", "filepath", "url":
			return true
		case "errors":
			return name != "New"
		}
		switch name {
		case "Printf", "Println", "Fprintf", "Fprintln", "logf", "Key", "Format":
			return true
		}
	case *ast.BinaryExpr:
		return x.Op == token.EQL || x.Op == token.NEQ
	case *ast.CaseClause:
		return slices.Contains(x.List, lit)
	case *ast.IndexExpr:
		return x.Index == lit
	}
	return false
}

// shownStrings collects the Chinese strings of the package's code.
func shownStrings(t *testing.T) []shownString {
	fset, files := appSources(t)
	seen := map[string]bool{}
	var out []shownString
	add := func(key string, at token.Pos) {
		if !hasHan(key) || seen[key] || len([]rune(key)) > 300 { // past 300, a page or a script
			return
		}
		seen[key] = true
		p := fset.Position(at)
		out = append(out, shownString{key, fmt.Sprintf("%s:%d", p.Filename, p.Line)})
	}
	for _, f := range files {
		var stack []ast.Node
		taken := map[ast.Expr]bool{} // literals a chain or format already covered
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return false
			}
			parent := ast.Node(nil)
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			stack = append(stack, n)
			switch x := n.(type) {
			case *ast.BinaryExpr:
				if x.Op != token.ADD {
					break
				}
				if p, ok := parent.(*ast.BinaryExpr); ok && p.Op == token.ADD {
					break // the outermost + has the whole chain
				}
				var ops []ast.Expr
				var flat func(e ast.Expr)
				flat = func(e ast.Expr) {
					if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
						flat(b.X)
						flat(b.Y)
						return
					}
					if p, ok := e.(*ast.ParenExpr); ok {
						flat(p.X)
						return
					}
					ops = append(ops, e)
				}
				flat(x)
				var key strings.Builder
				han, lits := false, true
				for _, op := range ops {
					if s, ok := hanLit(op); ok {
						han = han || hasHan(s)
						key.WriteString(strings.ReplaceAll(s, "%", "%%"))
						taken[op] = true
					} else {
						lits = false
						key.WriteString("%s")
					}
				}
				if !han || (len(stack) > 1 && notShown(parent, x)) {
					break
				}
				k := key.String()
				if lits {
					k = strings.ReplaceAll(k, "%%", "%")
				}
				add(k, x.Pos())
			case *ast.CallExpr:
				pkg, name := selName(x.Fun)
				if pkg == "fmt" && (name == "Sprintf" || name == "Errorf") && len(x.Args) > 0 {
					if s, ok := hanLit(x.Args[0]); ok {
						taken[x.Args[0]] = true
						add(s, x.Pos())
					}
				}
			case *ast.BasicLit:
				if taken[x] || parent != nil && notShown(parent, x) {
					break
				}
				if s, ok := hanLit(x); ok {
					add(s, x.Pos())
				}
			}
			return true
		})
	}
	return out
}

// Every Chinese string the window can show has its English.
func TestEnglishHasEveryString(t *testing.T) {
	var missing []shownString
	for _, s := range shownStrings(t) {
		if en, ok := enText[s.key]; !ok || en == "" {
			missing = append(missing, s)
		}
	}
	if *i18nMissing != "" {
		var b strings.Builder
		for _, s := range missing {
			fmt.Fprintf(&b, "\t%s: \"\", // %s\n", strconv.Quote(s.key), s.at)
		}
		if err := os.WriteFile(*i18nMissing, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range missing {
		if i == 20 {
			t.Errorf("…and %d more", len(missing)-20)
			break
		}
		t.Errorf("%s: no English for %q", s.at, s.key)
	}
}

// What the window shows goes through tl: text, labels, placeholders,
// tooltips, menu items, dialogs and notifications, and selects through
// trSelect.
func TestShownTextGoesThroughTl(t *testing.T) {
	t.Parallel()
	fset, files := appSources(t)
	plain := func(e ast.Expr) bool {
		if s, ok := hanLit(e); ok {
			return !hasHan(s)
		}
		switch x := e.(type) {
		case *ast.BasicLit:
			return true
		case *ast.CallExpr:
			pkg, name := selName(x.Fun)
			// rawStr intentionally bypasses tl() for external novel prose, book
			// titles, author names, and user bookmarks so Chinese prose matching
			// enText keys is never corrupted and trSeen is not churned in English UI.
			if pkg == "" && (name == "tl" || name == "rawStr") || pkg == "strconv" {
				return true
			}
			if pkg == "fmt" && len(x.Args) > 0 {
				s, ok := hanLit(x.Args[0])
				return ok && !hasHan(s)
			}
		}
		return false
	}
	report := func(e ast.Node, what string) {
		t.Errorf("%s: %s shown without tl", fset.Position(e.Pos()), what)
	}
	check := func(e ast.Expr, what string) {
		if !plain(e) {
			report(e, what)
		}
	}
	checkKV := func(cl *ast.CompositeLit) {
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok {
					switch k.Name {
					case "Label", "Title", "Body", "Message", "ToolTip", "Tooltip", "Placeholder", "Description", "Subtitle":
						check(kv.Value, k.Name)
					}
				}
			}
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			// Allowlist rawText / rawRichText helper bodies: external novel
			// prose, book titles, author names, chapter titles, and user
			// bookmarks MUST bypass tl() to avoid corrupting Chinese prose that
			// matches enText keys and churning trSeen when UI language is English.
			if fn, ok := n.(*ast.FuncDecl); ok && fn.Recv == nil && (fn.Name.Name == "rawText" || fn.Name.Name == "rawRichText") {
				return false
			}
			switch x := n.(type) {
			case *ast.CallExpr:
				pkg, name := selName(x.Fun)
				switch {
				case pkg == "ui" && (name == "Text" || name == "Button" || name == "Link") && len(x.Args) >= 2:
					check(x.Args[1], "ui."+name)
				case pkg == "ui" && name == "Checkbox" && len(x.Args) == 3:
					check(x.Args[2], "ui.Checkbox")
				case pkg == "ui" && name == "Select":
					report(x, "ui.Select (use trSelect)")
				case pkg != "ui" && pkg != "mygo" && (name == "Label" || name == "Placeholder" || name == "Tooltip" || name == "Toast") && len(x.Args) == 1:
					if _, ok := x.Fun.(*ast.SelectorExpr); ok {
						check(x.Args[0], name)
					}
				}
			case *ast.CompositeLit:
				pkg, _ := selName(x.Type)
				if pkg == "ui" || pkg == "mygo" {
					checkKV(x)
				}
				if at, ok := x.Type.(*ast.ArrayType); ok {
					elt := at.Elt
					if st, ok := elt.(*ast.StarExpr); ok {
						elt = st.X
					}
					if pkg, _ := selName(elt); pkg == "ui" || pkg == "mygo" {
						for _, el := range x.Elts {
							if cl, ok := el.(*ast.CompositeLit); ok && cl.Type == nil {
								checkKV(cl)
							}
						}
					}
				}
			}
			return true
		})
	}
}
