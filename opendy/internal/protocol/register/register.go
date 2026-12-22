// Package register builds and parses the anonymous device registration call.
package register

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/margbug01/opendy/internal/protocol/sign"
	"github.com/margbug01/opendy/sdk/model"
)

// UserAgent returns the App's User-Agent on d.
func UserAgent(d model.Device) string {
	return fmt.Sprintf("%s/%s (Linux; U; Android %s; zh_CN; %s; Build/%s; Cronet/TTNetVersion:8d40f833 2026-03-03 QuicVersion:21ac1950 2025-11-18)",
		PackageName, ManifestVersionCode, d.OSVersion, d.Model, d.Build)
}

// NewProfile creates the client-side identifiers of a device that is not registered yet.
func NewProfile(now time.Time) (*model.Profile, error) {
	var b [72]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return &model.Profile{
		CDID: uuid(b[0:16]), ClientUDID: uuid(b[16:32]), OAID: uuid(b[32:48]), ReqID: uuid(b[48:64]),
		OpenUDID: hex.EncodeToString(b[64:72]), CreatedAt: now,
	}, nil
}

func uuid(b []byte) string {
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// BuildRequest returns the query, encrypted body and headers of a registration call.
func BuildRequest(p *model.Profile, d model.Device, nowMillis int64) (rawQuery string, body []byte, headers map[string]string, err error) {
	if p == nil {
		return "", nil, nil, errors.New("register: nil profile")
	}
	millis := strconv.FormatInt(nowMillis, 10)
	manifest, _ := strconv.Atoi(ManifestVersionCode)
	update, _ := strconv.Atoi(UpdateVersionCode)
	version, _ := strconv.Atoi(VersionCode)
	aid, _ := strconv.Atoi(AppID)
	payload, err := json.Marshal(map[string]any{
		"magic_tag": "ss_app_log",
		"_gen_time": nowMillis,
		"header": map[string]any{
			"display_name": "抖音", "aid": aid, "package": PackageName, "channel": d.Channel,
			"app_version": VersionName, "app_version_minor": "", "version_code": version,
			"manifest_version_code": manifest, "update_version_code": update,
			"os": "Android", "device_platform": "android", "os_version": d.OSVersion, "os_api": d.OSAPI,
			"device_model": d.Model, "device_brand": d.Brand, "device_manufacturer": d.Brand,
			"cpu_abi": "arm64-v8a", "language": "zh", "region": "CN", "access": "wifi",
			"timezone": 8, "tz_name": "Asia/Shanghai", "tz_offset": 28800,
			"cdid": p.CDID, "openudid": p.OpenUDID, "clientudid": p.ClientUDID, "req_id": p.ReqID,
			"device_id": p.DeviceID, "install_id": p.InstallID,
			"ipv6_list": []string{}, "sim_serial_number": []string{},
			"oaid_may_support": true,
			"oaid": map[string]any{
				"id": p.OAID, "req_id": p.OAID, "hw_id_version_code": "", "take_ms": "12",
				"is_track_limited": "false", "query_times": "1", "time": millis,
			},
			"guest_mode": 0, "is_system_app": 0, "sdk_flavor": "china",
		},
	})
	if err != nil {
		return "", nil, nil, err
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err = zw.Write(payload); err == nil {
		err = zw.Close()
	}
	if err != nil {
		return "", nil, nil, err
	}
	body = ttEncrypt(zipped.Bytes())
	rawQuery = sign.EncodeQuery([][2]string{
		{"aid", AppID}, {"app_name", AppName}, {"channel", d.Channel}, {"device_platform", "android"}, {"os", "android"},
		{"version_code", VersionCode}, {"version_name", VersionName},
		{"manifest_version_code", ManifestVersionCode}, {"update_version_code", UpdateVersionCode},
		{"tt_data", "a"}, {"_rticket", millis},
	})
	ts := uint32(nowMillis / 1000)
	return rawQuery, body, map[string]string{
		"User-Agent":   UserAgent(d),
		"Content-Type": "application/octet-stream;tt-data=a",
		"X-Khronos":    strconv.FormatUint(uint64(ts), 10),
		"X-Gorgon":     sign.Gorgon(rawQuery, body, "", ts),
	}, nil
}

// ParseResponse reads the ids the server assigned.
func ParseResponse(body []byte) (Response, error) {
	var r struct {
		DeviceID    json.Number `json:"device_id"`
		DeviceIDStr string      `json:"device_id_str"`
		InstallID   json.Number `json:"install_id"`
		InstallStr  string      `json:"install_id_str"`
		DeviceToken string      `json:"device_token"`
		KlinkEGDI   string      `json:"klink_egdi"`
		ServerTime  int64       `json:"server_time"`
		NewUser     int         `json:"new_user"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Response{}, fmt.Errorf("register: %w", err)
	}
	out := Response{
		DeviceID: pick(r.DeviceIDStr, r.DeviceID), InstallID: pick(r.InstallStr, r.InstallID),
		DeviceToken: r.DeviceToken, KlinkEGDI: r.KlinkEGDI, ServerTime: r.ServerTime, NewUser: r.NewUser,
	}
	if out.DeviceID == "" || out.InstallID == "" {
		return Response{}, errors.New("register: server assigned no device id")
	}
	return out, nil
}

func pick(s string, n json.Number) string {
	if s == "" {
		s = n.String()
	}
	if s == "0" {
		return ""
	}
	return s
}

var (
	ttSalt   = unhex("4dd4c2e6b83162090e52b3c7a6733ba41cb2462b829ab58a196b39db57177524f49baf7f08e8d68d26a72e37c1a95a2f1f05a51892aef2949732b62a38aadd58")
	ttPrefix = unhex("3176c9b6d71579d7e82179c9e7cbde787b54d541bad3b15f2e8fed92293fa25a")
	ttHeader = unhex("746305100000")
)

// ttEncrypt wraps data in the App log envelope: AES-128-CBC over
// sha512(data)||data, with the key derived from a prefix sent in the clear.
func ttEncrypt(data []byte) []byte {
	seed := sha512.Sum512(ttPrefix)
	key := sha512.Sum512(append(seed[:], ttSalt...))
	digest := sha512.Sum512(data)
	plain := append(digest[:], data...)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, _ := aes.NewCipher(key[:16])
	cipher.NewCBCEncrypter(block, key[16:32]).CryptBlocks(plain, plain)
	return append(append(append([]byte{}, ttHeader...), ttPrefix...), plain...)
}

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}
