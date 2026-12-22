// Package sign builds the App request headers that Douyin accepts without the
// native library: X-Gorgon 0404, X-Khronos, X-Ladon, X-Argus and X-SS-STUB.
package sign

// SignedRequest is a query string with the headers that sign it.
type SignedRequest struct {
	Query     string
	Headers   map[string]string
	Timestamp uint32
}

// Options carries the identity a signature is bound to.
type Options struct {
	DeviceID    string
	InstallID   string
	VersionName string
	DeviceType  string
	Cookie      string
}
