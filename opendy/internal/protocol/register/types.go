package register

const (
	DefaultRegisterOrigin = "https://log.snssdk.com"
	RegisterPath          = "/service/2/device_register/"
	AppID                 = "1128"
	AppName               = "aweme"
	PackageName           = "com.ss.android.ugc.aweme"
	VersionName           = "41.6.0"
	VersionCode           = "410600"
	ManifestVersionCode   = "410601"
	UpdateVersionCode     = "41060100"
)

type Response struct {
	DeviceID    string
	InstallID   string
	DeviceToken string
	KlinkEGDI   string
	ServerTime  int64
	NewUser     int
}
