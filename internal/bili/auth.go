package bili

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultPassportURL = "https://passport.bilibili.com"
	defaultWebURL      = "https://www.bilibili.com"

	// Bilibili TV OAuth appkey/appsec for passport-tv-login QR authorization.
	tvAuthAppKey = "4409e2ce8ffd12b8"
	tvAuthAppSec = "59b43e04ad6965f34319062b478f83dd"

	// Official Bilibili Web Cookie Refresh RSA-OAEP public key (1024-bit).
	biliCookieRefreshPubKeyPEM = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDLgd2OAkcGVtoE3ThUREbio0Eg
Uc/prcajMKXvkCKFCWhJYJcLkcM2DKKcSeFpD/j6Boy538YXnR6VhcuUJOhH2x71
nzPjfdTcqMz7djHum0qSZA0AyCBDABUqCrfNgCiJ00Ra7GmRj+YCK1NJEuewlb40
JNrRuoEUXpabUzGB8QIDAQAB
-----END PUBLIC KEY-----`
)

var (
	correspondKeyOnce sync.Once
	correspondPubKey  *rsa.PublicKey
	correspondKeyErr  error
	correspondCSRFRe  = regexp.MustCompile(`<div\s+id="1-name">([^<]+)</div>`)
)

func loadCorrespondPubKey() (*rsa.PublicKey, error) {
	correspondKeyOnce.Do(func() {
		block, _ := pem.Decode([]byte(biliCookieRefreshPubKeyPEM))
		if block == nil {
			correspondKeyErr = errors.New("bili: invalid cookie refresh RSA PEM")
			return
		}
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			correspondKeyErr = err
			return
		}
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			correspondKeyErr = errors.New("bili: cookie refresh key is not RSA")
			return
		}
		correspondPubKey = rsaPub
	})
	return correspondPubKey, correspondKeyErr
}

// CorrespondPath encrypts "refresh_<unixMilli>" with Bilibili's RSA-OAEP
// (SHA-256) public key and returns the lowercase hex string for
// /correspond/1/<path>.
func CorrespondPath(ts time.Time) (string, error) {
	pub, err := loadCorrespondPubKey()
	if err != nil {
		return "", err
	}
	plain := fmt.Sprintf("refresh_%d", ts.UnixMilli())
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, []byte(plain), nil)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(ct), nil
}

func (c *Client) sessionFile() string {
	if strings.TrimSpace(c.cfg.ProfileDir) == "" {
		return ""
	}
	return filepath.Join(c.cfg.ProfileDir, "bilibili-session.json")
}

func (c *Client) loadSavedSession() {
	c.loadSavedAccounts()
}

func (c *Client) saveSessionLocked() {
	path := c.sessionFile()
	if path == "" {
		return
	}
	if c.session.SESSDATA == "" {
		_ = os.Remove(path)
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	raw, err := json.MarshalIndent(c.session, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func (c *Client) clearSession() {
	c.mu.Lock()
	mid := c.activeMID
	if mid == "" {
		mid = sessionMID(c.session)
	}
	c.session = Session{}
	c.activeMID = ""
	c.wbiKey = ""
	c.wbiAt = time.Time{}
	if mid != "" {
		// Drop only the invalidated session from saved accounts while keeping other saved accounts intact.
		for i := range c.accounts {
			if c.accounts[i].MID == mid {
				c.accounts = append(c.accounts[:i], c.accounts[i+1:]...)
				break
			}
		}
	}
	c.saveSessionLocked()
	c.saveAccountsLocked()
	c.mu.Unlock()
	c.resetAppFeedState()
}

// LoggedIn reports whether a Bilibili user session cookie is currently stored.
func (c *Client) LoggedIn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return sessionValid(c.session)
}

// CurrentAccount returns the last known signed-in account profile.
func (c *Client) CurrentAccount() Account {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session.Account
}

// HasAppAuth reports whether the active account currently holds a valid App
// OAuth access_key for personalized app.bilibili.com feeds.
func (c *Client) HasAppAuth() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session.HasAppAuth(c.now())
}

func (c *Client) appAccessKey() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.session.HasAppAuth(c.now()) {
		return ""
	}
	return strings.TrimSpace(c.session.AccessKey)
}

// clearAppToken drops only the App OAuth credentials when they match usedKey,
// keeping Web cookies and other saved accounts intact.
func (c *Client) clearAppToken(usedKey string) {
	usedKey = strings.TrimSpace(usedKey)
	if usedKey == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	if strings.TrimSpace(c.session.AccessKey) == usedKey {
		c.session.AccessKey = ""
		c.session.AppRefreshToken = ""
		c.session.AppTokenExpiresAt = time.Time{}
		changed = true
	}
	for i := range c.accounts {
		if strings.TrimSpace(c.accounts[i].Session.AccessKey) == usedKey {
			c.accounts[i].Session.AccessKey = ""
			c.accounts[i].Session.AppRefreshToken = ""
			c.accounts[i].Session.AppTokenExpiresAt = time.Time{}
			changed = true
		}
	}
	if changed {
		c.saveSessionLocked()
		c.saveAccountsLocked()
	}
}

func (c *Client) csrfToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session.BiliJCT
}

// SetSession installs a session directly (useful for tests or session restore).
func (c *Client) SetSession(s Session) {
	c.mu.Lock()
	c.session = s
	c.wbiKey = ""
	c.wbiAt = time.Time{}
	if sessionValid(s) && sessionMID(s) != "" {
		c.upsertAccountLocked(s, true)
	} else if !sessionValid(s) {
		c.activeMID = ""
	}
	c.saveSessionLocked()
	c.saveAccountsLocked()
	c.mu.Unlock()
	c.resetAppFeedState()
}

// QRGenerate requests a new Web login QR code from passport.bilibili.com.
func (c *Client) QRGenerate(ctx context.Context) (QRCode, error) {
	cookie := c.deviceCookieHeader(ctx)
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL       string `json:"url"`
			QRCodeKey string `json:"qrcode_key"`
		} `json:"data"`
	}
	if err := c.doRawJSON(ctx, c.passportURL+"/x/passport-login/web/qrcode/generate", nil, defaultReferer, cookie, &resp); err != nil {
		return QRCode{}, err
	}
	if resp.Code != 0 {
		return QRCode{}, &apiError{Code: resp.Code, Message: resp.Message}
	}
	if resp.Data.URL == "" || resp.Data.QRCodeKey == "" {
		return QRCode{}, errors.New("bili: 登录二维码数据为空")
	}
	return QRCode{URL: resp.Data.URL, Key: resp.Data.QRCodeKey}, nil
}

// QRPoll checks the scan/confirmation state of a generated QR code. On login
// success it persists the returned cookies + refresh_token and loads Account.
func (c *Client) QRPoll(ctx context.Context, key string) (QRPollResult, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return QRPollResult{}, errors.New("bili: empty qrcode_key")
	}
	cookie := c.deviceCookieHeader(ctx)
	u := c.passportURL + "/x/passport-login/web/qrcode/poll?qrcode_key=" + url.QueryEscape(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return QRPollResult{}, err
	}
	req.Header.Set("User-Agent", DefaultUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", defaultReferer)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return QRPollResult{}, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	resp.Body.Close()
	if rerr != nil {
		return QRPollResult{}, rerr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return QRPollResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL          string `json:"url"`
			RefreshToken string `json:"refresh_token"`
			Timestamp    int64  `json:"timestamp"`
			Code         int    `json:"code"`
			Message      string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return QRPollResult{}, fmt.Errorf("解析扫码状态失败：%w", err)
	}
	if payload.Code != 0 {
		return QRPollResult{}, &apiError{Code: payload.Code, Message: payload.Message}
	}

	switch payload.Data.Code {
	case 86101:
		return QRPollResult{Status: QRWaiting, Message: "请使用哔哩哔哩 App 扫码登录"}, nil
	case 86090:
		return QRPollResult{Status: QRScanned, Message: "已扫码，请在手机上点击确认"}, nil
	case 86038:
		return QRPollResult{Status: QRExpired, Message: "二维码已过期，请点击刷新"}, nil
	case 0:
		sess := extractSessionCookies(resp.Cookies(), payload.Data.URL)
		sess.RefreshToken = strings.TrimSpace(payload.Data.RefreshToken)
		if sess.SESSDATA == "" || sess.BiliJCT == "" {
			return QRPollResult{}, errors.New("bili: 登录成功但未返回有效凭证")
		}
		c.mu.Lock()
		c.session = sess
		c.wbiKey = ""
		c.wbiAt = time.Time{}
		if sessionMID(sess) != "" {
			c.upsertAccountLocked(sess, true)
		}
		c.saveSessionLocked()
		c.saveAccountsLocked()
		c.mu.Unlock()
		c.resetAppFeedState()

		acc, _, _ := c.NavAccount(ctx)
		return QRPollResult{Status: QRSuccess, Message: "登录成功", Account: acc}, nil
	default:
		msg := strings.TrimSpace(payload.Data.Message)
		if msg == "" {
			msg = fmt.Sprintf("扫码状态码 %d", payload.Data.Code)
		}
		return QRPollResult{Status: QRWaiting, Message: msg}, nil
	}
}

var _ AppAuthManager = (*Client)(nil)

// AppQRGenerate requests a new Bilibili TV/App OAuth QR code from
// passport.bilibili.com/x/passport-tv-login/qrcode/auth_code.
func (c *Client) AppQRGenerate(ctx context.Context) (QRCode, error) {
	params := map[string]string{
		"appkey":   tvAuthAppKey,
		"local_id": "0",
		"ts":       strconv.FormatInt(c.now().Unix(), 10),
	}
	formBody := signAppParams(params, tvAuthAppKey, tvAuthAppSec)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.passportURL+"/x/passport-tv-login/qrcode/auth_code", strings.NewReader(formBody))
	if err != nil {
		return QRCode{}, err
	}
	req.Header.Set("User-Agent", appFeedUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return QRCode{}, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	resp.Body.Close()
	if rerr != nil {
		return QRCode{}, rerr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return QRCode{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL      string `json:"url"`
			AuthCode string `json:"auth_code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return QRCode{}, fmt.Errorf("解析 APP 授权二维码失败：%w", err)
	}
	if payload.Code != 0 {
		return QRCode{}, &apiError{Code: payload.Code, Message: payload.Message}
	}
	qrURL := strings.TrimSpace(payload.Data.URL)
	authCode := strings.TrimSpace(payload.Data.AuthCode)
	if qrURL == "" || authCode == "" {
		return QRCode{}, errors.New("bili: APP 授权二维码数据为空")
	}
	return QRCode{URL: qrURL, Key: authCode}, nil
}

// AppQRPoll polls passport.bilibili.com/x/passport-tv-login/qrcode/poll for a
// TV/App OAuth QR code. On success it stores the returned access_key (plus
// refresh_token, expiry, and Web cookies when present) per Bilibili account.
func (c *Client) AppQRPoll(ctx context.Context, authCode string) (QRPollResult, error) {
	return c.appQRPoll(ctx, authCode, true)
}

// appQRPoll with adoptWebCookies false only attaches the access_key to the
// matching signed-in account and keeps its Web cookies.
func (c *Client) appQRPoll(ctx context.Context, authCode string, adoptWebCookies bool) (QRPollResult, error) {
	authCode = strings.TrimSpace(authCode)
	if authCode == "" {
		return QRPollResult{}, errors.New("bili: empty auth_code")
	}
	params := map[string]string{
		"appkey":    tvAuthAppKey,
		"auth_code": authCode,
		"local_id":  "0",
		"ts":        strconv.FormatInt(c.now().Unix(), 10),
	}
	formBody := signAppParams(params, tvAuthAppKey, tvAuthAppSec)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.passportURL+"/x/passport-tv-login/qrcode/poll", strings.NewReader(formBody))
	if err != nil {
		return QRPollResult{}, err
	}
	req.Header.Set("User-Agent", appFeedUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return QRPollResult{}, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	resp.Body.Close()
	if rerr != nil {
		return QRPollResult{}, rerr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return QRPollResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			MID          flexInt64 `json:"mid"`
			AccessToken  string    `json:"access_token"`
			RefreshToken string    `json:"refresh_token"`
			ExpiresIn    flexInt64 `json:"expires_in"`
			TokenInfo    struct {
				MID          flexInt64 `json:"mid"`
				AccessToken  string    `json:"access_token"`
				RefreshToken string    `json:"refresh_token"`
				ExpiresIn    flexInt64 `json:"expires_in"`
			} `json:"token_info"`
			CookieInfo struct {
				Cookies []struct {
					Name  string     `json:"name"`
					Value flexString `json:"value"`
				} `json:"cookies"`
			} `json:"cookie_info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return QRPollResult{}, fmt.Errorf("解析 APP 授权状态失败：%w", err)
	}

	switch payload.Code {
	case 86039:
		return QRPollResult{Status: QRWaiting, Message: "请使用哔哩哔哩 App 扫码授权"}, nil
	case 86090:
		return QRPollResult{Status: QRScanned, Message: "已扫码，请在手机上点击确认"}, nil
	case 86038:
		return QRPollResult{Status: QRExpired, Message: "二维码已过期，请点击刷新"}, nil
	case 0:
		accessKey := strings.TrimSpace(payload.Data.TokenInfo.AccessToken)
		if accessKey == "" {
			accessKey = strings.TrimSpace(payload.Data.AccessToken)
		}
		if accessKey == "" {
			return QRPollResult{}, errors.New("bili: 授权成功但未返回有效 access_key")
		}
		appRefresh := strings.TrimSpace(payload.Data.TokenInfo.RefreshToken)
		if appRefresh == "" {
			appRefresh = strings.TrimSpace(payload.Data.RefreshToken)
		}
		expiresIn := int64(payload.Data.TokenInfo.ExpiresIn)
		if expiresIn <= 0 {
			expiresIn = int64(payload.Data.ExpiresIn)
		}
		var expiresAt time.Time
		if expiresIn > 0 {
			expiresAt = c.now().Add(time.Duration(expiresIn) * time.Second)
		}
		midNum := int64(payload.Data.TokenInfo.MID)
		if midNum <= 0 {
			midNum = int64(payload.Data.MID)
		}

		// Collect returned Web cookies from both cookie_info.cookies and Set-Cookie headers.
		cookieSess := extractSessionCookies(resp.Cookies(), "")
		for _, ck := range payload.Data.CookieInfo.Cookies {
			name := strings.TrimSpace(ck.Name)
			val := strings.TrimSpace(string(ck.Value))
			if val == "" {
				continue
			}
			switch name {
			case "SESSDATA":
				cookieSess.SESSDATA = val
			case "bili_jct":
				cookieSess.BiliJCT = val
			case "DedeUserID":
				cookieSess.DedeUserID = val
			case "DedeUserID__ckMd5":
				cookieSess.DedeUserIDMd5 = val
			case "sid":
				cookieSess.SID = val
			case "b_nut":
				cookieSess.BNut = val
			}
		}
		if midNum <= 0 && cookieSess.DedeUserID != "" {
			midNum = parseMIDInt64(cookieSess.DedeUserID)
		}
		midStr := ""
		if midNum > 0 {
			midStr = strconv.FormatInt(midNum, 10)
		}

		needNav := false
		resetFeed := false
		c.mu.Lock()
		prevMID := c.activeMID
		if adoptWebCookies && cookieSess.SESSDATA != "" {
			if cookieSess.DedeUserID == "" && midStr != "" {
				cookieSess.DedeUserID = midStr
			}
			if midNum > 0 {
				cookieSess.Account.MID = midNum
			}
			cookieSess.AccessKey = accessKey
			cookieSess.AppRefreshToken = appRefresh
			cookieSess.AppTokenExpiresAt = expiresAt
			c.session = cookieSess
			c.wbiKey = ""
			c.wbiAt = time.Time{}
			if sessionMID(cookieSess) != "" {
				c.upsertAccountLocked(cookieSess, true)
			}
			c.saveSessionLocked()
			c.saveAccountsLocked()
			needNav = true
			resetFeed = true
		} else {
			// Server returned access_key without Web cookies: attach to matching saved or active Web session.
			matched := false
			if midStr != "" {
				for i := range c.accounts {
					if c.accounts[i].MID == midStr && sessionValid(c.accounts[i].Session) {
						c.accounts[i].Session.AccessKey = accessKey
						c.accounts[i].Session.AppRefreshToken = appRefresh
						c.accounts[i].Session.AppTokenExpiresAt = expiresAt
						c.accounts[i].UpdatedAt = c.now()
						if c.activeMID != midStr {
							c.wbiKey = ""
							c.wbiAt = time.Time{}
						}
						c.activeMID = midStr
						c.session = c.accounts[i].Session
						matched = true
						break
					}
				}
				if !matched && sessionValid(c.session) {
					curMID := sessionMID(c.session)
					if curMID == "" || curMID == midStr {
						if c.session.DedeUserID == "" {
							c.session.DedeUserID = midStr
						}
						if c.session.Account.MID <= 0 && midNum > 0 {
							c.session.Account.MID = midNum
						}
						c.session.AccessKey = accessKey
						c.session.AppRefreshToken = appRefresh
						c.session.AppTokenExpiresAt = expiresAt
						c.upsertAccountLocked(c.session, true)
						matched = true
					}
				}
				if !matched {
					c.mu.Unlock()
					return QRPollResult{}, errors.New("bili: 扫码账号与当前登录账号不一致，且未返回网页登录凭证")
				}
			} else if sessionValid(c.session) {
				c.session.AccessKey = accessKey
				c.session.AppRefreshToken = appRefresh
				c.session.AppTokenExpiresAt = expiresAt
				if sessionMID(c.session) != "" {
					c.upsertAccountLocked(c.session, true)
				}
			} else {
				c.mu.Unlock()
				return QRPollResult{}, errors.New("bili: 授权成功但未返回有效登录凭证")
			}
			c.saveSessionLocked()
			c.saveAccountsLocked()
			needNav = c.session.Account.Name == ""
			resetFeed = c.activeMID != prevMID
		}
		acc := c.session.Account
		c.mu.Unlock()
		if resetFeed {
			c.resetAppFeedState()
		}

		if needNav {
			if navAcc, ok, _ := c.NavAccount(ctx); ok {
				acc = navAcc
			}
		}
		return QRPollResult{Status: QRSuccess, Message: "APP 授权成功", Account: acc}, nil
	default:
		if payload.Code < 0 {
			return QRPollResult{}, &apiError{Code: payload.Code, Message: payload.Message}
		}
		msg := strings.TrimSpace(payload.Message)
		if msg == "" {
			msg = fmt.Sprintf("扫码状态码 %d", payload.Code)
		}
		return QRPollResult{Status: QRWaiting, Message: msg}, nil
	}
}

func (c *Client) resetAppAuthCooldown() {
	c.appAuthMu.Lock()
	c.appAuthMID = ""
	c.appAuthAt = time.Time{}
	c.appAuthMu.Unlock()
}

// ensureAppToken returns the active account's App access_key and whether it was
// freshly derived during this call, deriving one from its Web login when missing
// so a Web login alone opens the personalized App feed. A failed attempt is not
// repeated for the same account for 10 minutes.
func (c *Client) ensureAppToken(ctx context.Context) (string, bool) {
	if ak := c.appAccessKey(); ak != "" {
		return ak, false
	}
	c.appAuthMu.Lock()
	defer c.appAuthMu.Unlock()
	if ak := c.appAccessKey(); ak != "" {
		return ak, false
	}
	c.mu.RLock()
	sess := c.session
	c.mu.RUnlock()
	mid := sessionMID(sess)
	if !sessionValid(sess) || sess.BiliJCT == "" || mid == "" {
		return "", false
	}
	if mid == c.appAuthMID && c.now().Sub(c.appAuthAt) < 10*time.Minute {
		return "", false
	}
	c.appAuthMID, c.appAuthAt = mid, c.now()
	if err := c.appAuthWithWeb(ctx, sess); err != nil {
		log.Printf("bili: app token derivation failed for mid=%s: %v", mid, err)
		return "", false
	}
	log.Printf("bili: app token derived from web session for mid=%s", mid)
	return c.appAccessKey(), true
}

// appAuthWithWeb confirms a fresh TV auth code with sess's Web cookies, the way
// the phone does after scanning, then polls it for the access_key.
func (c *Client) appAuthWithWeb(ctx context.Context, sess Session) error {
	qr, err := c.AppQRGenerate(ctx)
	if err != nil {
		return err
	}
	form := url.Values{"auth_code": {qr.Key}, "csrf": {sess.BiliJCT}, "scanning_type": {"3"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.passportURL+"/x/passport-tv-login/h5/qrcode/confirm", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", DefaultUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.passportURL+"/")
	req.Header.Set("Origin", c.passportURL)
	req.Header.Set("Cookie", c.cookieHeaderForSession(ctx, sess))
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	resp.Body.Close()
	if rerr != nil {
		return rerr
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if env.Code != 0 {
		return &apiError{Code: env.Code, Message: env.Message}
	}
	res, err := c.appQRPoll(ctx, qr.Key, false)
	if err != nil {
		return err
	}
	if res.Status != QRSuccess {
		return errors.New("bili: " + res.Message)
	}
	return nil
}

func extractSessionCookies(cookies []*http.Cookie, callbackURL string) Session {
	var s Session
	apply := func(name, val string) {
		val = strings.TrimSpace(val)
		if val == "" {
			return
		}
		switch name {
		case "SESSDATA":
			if s.SESSDATA == "" {
				s.SESSDATA = val
			}
		case "bili_jct":
			if s.BiliJCT == "" {
				s.BiliJCT = val
			}
		case "DedeUserID":
			if s.DedeUserID == "" {
				s.DedeUserID = val
			}
		case "DedeUserID__ckMd5":
			if s.DedeUserIDMd5 == "" {
				s.DedeUserIDMd5 = val
			}
		case "sid":
			if s.SID == "" {
				s.SID = val
			}
		case "b_nut":
			if s.BNut == "" {
				s.BNut = val
			}
		}
	}
	for _, ck := range cookies {
		apply(ck.Name, ck.Value)
	}
	if u, err := url.Parse(strings.TrimSpace(callbackURL)); err == nil {
		q := u.Query()
		for _, k := range []string{"SESSDATA", "bili_jct", "DedeUserID", "DedeUserID__ckMd5", "sid", "b_nut"} {
			apply(k, q.Get(k))
		}
	}
	return s
}

func isBiliCookieDomain(domain string) bool {
	host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	return host == "" || host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com")
}

func parseImportedCookies(raw string) (sess Session, buvid3, buvid4 string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Session{}, "", ""
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unquoted string
		if json.Unmarshal([]byte(s), &unquoted) == nil {
			s = strings.TrimSpace(unquoted)
		}
	} else if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}

	rootRank := map[string]bool{}
	apply := func(domain, name, val string) {
		if !isBiliCookieDomain(domain) {
			return
		}
		name = strings.TrimSpace(name)
		val = strings.TrimSpace(strings.Trim(val, `"`))
		if name == "" || val == "" {
			return
		}
		host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
		isRoot := host == "bilibili.com"
		setField := func(dst *string, key string) {
			if *dst == "" || (isRoot && !rootRank[key]) {
				*dst = val
				if isRoot {
					rootRank[key] = true
				}
			}
		}
		switch name {
		case "SESSDATA":
			setField(&sess.SESSDATA, "SESSDATA")
		case "bili_jct":
			setField(&sess.BiliJCT, "bili_jct")
		case "DedeUserID":
			setField(&sess.DedeUserID, "DedeUserID")
		case "DedeUserID__ckMd5":
			setField(&sess.DedeUserIDMd5, "DedeUserID__ckMd5")
		case "sid":
			setField(&sess.SID, "sid")
		case "b_nut":
			setField(&sess.BNut, "b_nut")
		case "buvid3":
			setField(&buvid3, "buvid3")
		case "buvid4":
			setField(&buvid4, "buvid4")
		case "ac_time_value", "refresh_token":
			setField(&sess.RefreshToken, "refresh_token")
		}
	}

	var applyJSONArray func(data []byte) bool
	applyJSONArray = func(data []byte) bool {
		var items []struct {
			Domain string     `json:"domain"`
			Name   string     `json:"name"`
			Value  flexString `json:"value"`
		}
		if json.Unmarshal(data, &items) != nil {
			return false
		}
		for _, it := range items {
			apply(it.Domain, it.Name, string(it.Value))
		}
		return true
	}

	applyHeaderPairs := func(line string) {
		for _, part := range strings.Split(line, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			apply("", k, v)
		}
	}

	if strings.HasPrefix(s, "[") && applyJSONArray([]byte(s)) {
		return sess, buvid3, buvid4
	}
	if strings.HasPrefix(s, "{") {
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(s), &m) == nil {
			for k, rawVal := range m {
				trimmed := strings.TrimSpace(string(rawVal))
				if strings.EqualFold(k, "cookies") && strings.HasPrefix(trimmed, "[") {
					applyJSONArray(rawVal)
					continue
				}
				var fs flexString
				if json.Unmarshal(rawVal, &fs) == nil {
					if strings.EqualFold(k, "cookie") || strings.EqualFold(k, "cookies") {
						applyHeaderPairs(string(fs))
					} else {
						apply("", k, string(fs))
					}
				}
			}
			return sess, buvid3, buvid4
		}
	}

	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "#httponly_") {
			line = line[len("#httponly_"):]
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		if fields := strings.Split(line, "\t"); len(fields) >= 7 {
			apply(fields[0], fields[5], fields[6])
			continue
		} else if len(fields) == 2 && !strings.ContainsAny(fields[0], "=;") {
			apply("", fields[0], fields[1])
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "cookie:") {
			line = strings.TrimSpace(line[len("cookie:"):])
		}
		applyHeaderPairs(line)
	}
	return sess, buvid3, buvid4
}

// ImportCookie parses raw Bilibili cookies (HTTP Cookie header, Cookie-Editor
// JSON array/object, Netscape cookies.txt, or newline-separated key=value
// lines), validates them against /x/web-interface/nav without disturbing any
// existing saved accounts on failure, and activates/upserts the verified
// account into multi-account storage on success.
func (c *Client) ImportCookie(ctx context.Context, raw string) (Account, error) {
	if strings.TrimSpace(raw) == "" {
		return Account{}, errors.New("请先粘贴包含 SESSDATA 的 B 站 Cookie")
	}
	cand, impB3, impB4 := parseImportedCookies(raw)
	if cand.SESSDATA == "" {
		return Account{}, errors.New("未在 Cookie 中找到 SESSDATA，请检查粘贴内容")
	}

	b3, b4 := c.ensureBuvid(ctx)
	if b3 == "" && impB3 != "" {
		b3, b4 = impB3, impB4
	}
	cookie := buildCookieHeader(b3, b4, cand)

	acc, ok, err := c.fetchNavAccount(ctx, cookie)
	if err != nil {
		return Account{}, fmt.Errorf("验证 Cookie 失败：%w", err)
	}
	if !ok {
		return Account{}, errors.New("Cookie 无效或已过期，请重新获取并包含有效的 SESSDATA")
	}

	cand.Account = acc
	cand.DedeUserID = strconv.FormatInt(acc.MID, 10)

	c.mu.Lock()
	if c.buvid3 == "" && impB3 != "" {
		c.buvid3 = impB3
		c.buvid4 = impB4
		c.saveDeviceLocked()
	}
	c.upsertAccountLocked(cand, true)
	c.saveSessionLocked()
	c.saveAccountsLocked()
	c.mu.Unlock()
	c.resetAppFeedState()
	return acc, nil
}

// fetchNavAccount queries /x/web-interface/nav using cookie without mutating
// the client's stored session or accounts, while refreshing WBI keys when present.
func (c *Client) fetchNavAccount(ctx context.Context, cookie string) (Account, bool, error) {
	var resp struct {
		Code int `json:"code"`
		Data struct {
			IsLogin   bool      `json:"isLogin"`
			MID       flexInt64 `json:"mid"`
			Uname     string    `json:"uname"`
			Face      string    `json:"face"`
			Money     float64   `json:"money"`
			VIPType   flexInt64 `json:"vipType"`
			VIPStatus flexInt64 `json:"vipStatus"`
			VIP       struct {
				Type   flexInt64 `json:"type"`
				Status flexInt64 `json:"status"`
				Label  struct {
					Text string `json:"text"`
				} `json:"label"`
			} `json:"vip"`
			LevelInfo struct {
				CurrentLevel flexInt64 `json:"current_level"`
			} `json:"level_info"`
			VIPLabel struct {
				Text string `json:"text"`
			} `json:"vip_label"`
			WbiImg struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
		} `json:"data"`
	}
	if err := c.doRawJSON(ctx, c.baseURL+"/x/web-interface/nav", nil, defaultReferer, cookie, &resp); err != nil {
		return Account{}, false, err
	}

	if imgKey, subKey := extractWBIKey(resp.Data.WbiImg.ImgURL), extractWBIKey(resp.Data.WbiImg.SubURL); imgKey != "" && subKey != "" {
		if mixin := wbiMixinKey(imgKey, subKey); len(mixin) == 32 {
			c.mu.Lock()
			c.wbiKey = mixin
			c.wbiAt = c.now()
			c.mu.Unlock()
		}
	}

	if resp.Code != 0 || !resp.Data.IsLogin || resp.Data.MID <= 0 {
		return Account{}, false, nil
	}

	vipType := 0
	vipStatus := 0
	if resp.Data.VIPStatus == 1 || resp.Data.VIP.Status == 1 {
		vipStatus = 1
		vipType = int(resp.Data.VIPType)
		if vipType == 0 {
			vipType = int(resp.Data.VIP.Type)
		}
		if vipType == 0 {
			vipType = 1
		}
	}
	vipLabel := strings.TrimSpace(resp.Data.VIPLabel.Text)
	if vipLabel == "" {
		vipLabel = strings.TrimSpace(resp.Data.VIP.Label.Text)
	}
	return Account{
		MID:       int64(resp.Data.MID),
		Name:      strings.TrimSpace(resp.Data.Uname),
		Avatar:    NormalizeImageURL(resp.Data.Face),
		Level:     int(resp.Data.LevelInfo.CurrentLevel),
		VIPType:   vipType,
		VIPStatus: vipStatus,
		VIPLabel:  vipLabel,
		Coins:     resp.Data.Money,
	}, true, nil
}

// NavAccount fetches /x/web-interface/nav to verify the stored login state,
// populate the signed-in Account profile, and refresh cached WBI keys.
func (c *Client) NavAccount(ctx context.Context) (Account, bool, error) {
	acc, ok, err := c.fetchNavAccount(ctx, c.cookieHeader(ctx))
	if err != nil {
		return Account{}, false, err
	}
	if !ok {
		if c.LoggedIn() {
			c.clearSession()
		}
		return Account{}, false, nil
	}
	c.mu.Lock()
	c.session.Account = acc
	if c.session.DedeUserID == "" && acc.MID > 0 {
		c.session.DedeUserID = strconv.FormatInt(acc.MID, 10)
	}
	c.upsertAccountLocked(c.session, true)
	c.saveSessionLocked()
	c.saveAccountsLocked()
	c.mu.Unlock()
	return acc, true, nil
}

// CheckAndRefreshCookie checks /x/passport-login/web/cookie/info and performs
// the 4-step RSA-OAEP cookie refresh flow when Bilibili requests rotation.
func (c *Client) CheckAndRefreshCookie(ctx context.Context) (bool, error) {
	c.mu.RLock()
	sess := c.session
	c.mu.RUnlock()
	if sess.SESSDATA == "" || sess.BiliJCT == "" || sess.RefreshToken == "" {
		return false, nil
	}

	cookie := c.cookieHeader(ctx)
	var infoResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Refresh   bool  `json:"refresh"`
			Timestamp int64 `json:"timestamp"`
		} `json:"data"`
	}
	if err := c.doRawJSON(ctx, c.passportURL+"/x/passport-login/web/cookie/info", map[string]string{
		"csrf": sess.BiliJCT,
	}, defaultReferer, cookie, &infoResp); err != nil {
		return false, err
	}
	if infoResp.Code != 0 {
		return false, &apiError{Code: infoResp.Code, Message: infoResp.Message}
	}
	if !infoResp.Data.Refresh {
		return false, nil
	}

	ts := c.now()
	if infoResp.Data.Timestamp > 0 {
		ts = time.UnixMilli(infoResp.Data.Timestamp)
	}
	correspond, err := CorrespondPath(ts)
	if err != nil {
		return false, err
	}

	// Step 2: Fetch refresh_csrf from https://www.bilibili.com/correspond/1/<hex>
	cReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.webURL+"/correspond/1/"+correspond, nil)
	if err != nil {
		return false, err
	}
	cReq.Header.Set("User-Agent", DefaultUA)
	cReq.Header.Set("Referer", defaultReferer)
	cReq.Header.Set("Cookie", cookie)
	cResp, err := c.http.Do(cReq)
	if err != nil {
		return false, err
	}
	htmlBody, rerr := io.ReadAll(io.LimitReader(cResp.Body, maxJSONBodyBytes))
	cResp.Body.Close()
	if rerr != nil {
		return false, rerr
	}
	if cResp.StatusCode < 200 || cResp.StatusCode >= 300 {
		return false, fmt.Errorf("bili correspond HTTP %d", cResp.StatusCode)
	}
	m := correspondCSRFRe.FindSubmatch(htmlBody)
	if len(m) < 2 || strings.TrimSpace(string(m[1])) == "" {
		return false, errors.New("bili: 未获取到 refresh_csrf")
	}
	refreshCSRF := strings.TrimSpace(string(m[1]))

	// Step 3: POST /x/passport-login/web/cookie/refresh
	form := url.Values{
		"csrf":          {sess.BiliJCT},
		"refresh_csrf":  {refreshCSRF},
		"source":        {"main_web"},
		"refresh_token": {sess.RefreshToken},
	}
	rReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.passportURL+"/x/passport-login/web/cookie/refresh", strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	rReq.Header.Set("User-Agent", DefaultUA)
	rReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rReq.Header.Set("Referer", defaultReferer)
	rReq.Header.Set("Origin", defaultWebURL)
	rReq.Header.Set("Cookie", cookie)
	rResp, err := c.http.Do(rReq)
	if err != nil {
		return false, err
	}
	rBody, rerr := io.ReadAll(io.LimitReader(rResp.Body, maxJSONBodyBytes))
	rResp.Body.Close()
	if rerr != nil {
		return false, rerr
	}
	if rResp.StatusCode < 200 || rResp.StatusCode >= 300 {
		return false, fmt.Errorf("bili cookie refresh HTTP %d", rResp.StatusCode)
	}
	var refreshPayload struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			RefreshToken string `json:"refresh_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rBody, &refreshPayload); err != nil {
		return false, err
	}
	if refreshPayload.Code != 0 {
		return false, &apiError{Code: refreshPayload.Code, Message: refreshPayload.Message}
	}

	nextSess := extractSessionCookies(rResp.Cookies(), "")
	if nextSess.SESSDATA == "" {
		nextSess.SESSDATA = sess.SESSDATA
	}
	if nextSess.BiliJCT == "" {
		nextSess.BiliJCT = sess.BiliJCT
	}
	if nextSess.DedeUserID == "" {
		nextSess.DedeUserID = sess.DedeUserID
	}
	if nextSess.DedeUserIDMd5 == "" {
		nextSess.DedeUserIDMd5 = sess.DedeUserIDMd5
	}
	nextSess.RefreshToken = strings.TrimSpace(refreshPayload.Data.RefreshToken)
	if nextSess.RefreshToken == "" {
		nextSess.RefreshToken = sess.RefreshToken
	}
	nextSess.AccessKey = sess.AccessKey
	nextSess.AppRefreshToken = sess.AppRefreshToken
	nextSess.AppTokenExpiresAt = sess.AppTokenExpiresAt
	nextSess.Account = sess.Account

	oldRefreshToken := sess.RefreshToken
	c.mu.Lock()
	c.session = nextSess
	c.wbiKey = ""
	c.wbiAt = time.Time{}
	c.upsertAccountLocked(nextSess, true)
	c.saveSessionLocked()
	c.saveAccountsLocked()
	c.mu.Unlock()
	c.resetAppAuthCooldown()

	// Step 4: Confirm refresh with NEW cookie + NEW csrf and OLD refresh_token.
	confirmForm := url.Values{
		"csrf":          {nextSess.BiliJCT},
		"refresh_token": {oldRefreshToken},
	}
	newCookie := c.cookieHeader(ctx)
	confReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.passportURL+"/x/passport-login/web/confirm/refresh", strings.NewReader(confirmForm.Encode()))
	if err == nil {
		confReq.Header.Set("User-Agent", DefaultUA)
		confReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		confReq.Header.Set("Referer", defaultReferer)
		confReq.Header.Set("Origin", defaultWebURL)
		confReq.Header.Set("Cookie", newCookie)
		if confResp, cerr := c.http.Do(confReq); cerr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(confResp.Body, 64<<10))
			confResp.Body.Close()
		}
	}
	return true, nil
}

// Logout signs out of Bilibili Web (best-effort) and clears local credentials.
func (c *Client) Logout(ctx context.Context) error {
	csrf := c.csrfToken()
	cookie := c.cookieHeader(ctx)
	if csrf != "" && cookie != "" {
		form := url.Values{"biliCSRF": {csrf}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.passportURL+"/login/exit/v2", strings.NewReader(form.Encode()))
		if err == nil {
			req.Header.Set("User-Agent", DefaultUA)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Referer", defaultReferer)
			req.Header.Set("Cookie", cookie)
			if resp, err := c.http.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
				resp.Body.Close()
			}
		}
	}
	c.mu.Lock()
	mid := c.activeMID
	if mid == "" {
		mid = sessionMID(c.session)
	}
	if mid == "" || !c.removeAccountLocked(mid) {
		c.session = Session{}
		c.activeMID = ""
		c.wbiKey = ""
		c.wbiAt = time.Time{}
		c.saveSessionLocked()
		c.saveAccountsLocked()
	}
	c.mu.Unlock()
	c.resetAppFeedState()
	return nil
}
