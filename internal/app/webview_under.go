package app

import "github.com/egoist/mygo"

// newWebView makes a web view in w. Every web view of the app is made here:
// on Windows a window's first one leaves the last frame drawn before it
// under all the later ones (dropFrameUnder).
func newWebView(w *mygo.Window, o mygo.WebViewOptions) (*mygo.WebView, error) {
	v, err := w.NewWebView(o)
	if err == nil {
		dropFrameUnder(w)
	}
	return v, err
}
