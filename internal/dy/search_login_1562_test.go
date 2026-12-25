package dy

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A search told "not signed in", by the page too, leaves cookies.json alone:
// only the check at the next start removes a login Douyin ended. The log says
// what each was told, and when a login went, without the session (#1562).
func TestRefusedSearchKeepsTheLogin1562(t *testing.T) {
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	c, _ := fakeDouyin(func(*http.Request) string { return `{"status_code":2483}` })
	c.configDir = t.TempDir()
	cs := []Cookie{{Name: "sessionid", Value: "test-private"}}
	if err := c.SaveCookies(cs); err != nil {
		t.Fatal(err)
	}
	c.SetWeb(&fakeWeb{replies: []string{reply(`{"status_code":8}`)}, cookies: cs})
	if _, err := c.SearchGeneral("足球", SearchFilter{})(); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("search: %v", err)
	}
	file := filepath.Join(c.configDir, "cookies.json")
	if _, err := os.Stat(file); err != nil || !c.SignedIn() {
		t.Fatalf("the search dropped the login: %v", err)
	}
	if want := generalSearchPath + ": signed in, but told status 2483; the page got status 8"; !strings.Contains(logs.String(), want) {
		t.Fatalf("log %q lacks %q", logs.String(), want)
	}
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) || !strings.Contains(logs.String(), "dy: login removed") {
		t.Fatalf("logout: %v, log %q", err, logs.String())
	}
	if strings.Contains(logs.String(), "test-private") {
		t.Fatal("the log has the session")
	}
}
