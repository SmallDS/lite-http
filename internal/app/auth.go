package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func localHost(host string) bool { return host == "127.0.0.1" || host == "localhost" || host == "::1" }
func callbackOK(s string) bool {
	u, e := url.Parse(s)
	if e != nil || u.Host == "" || s != u.Scheme+"://"+u.Host+"/admin/callback" || u.User != nil {
		return false
	}
	if u.Port() != "" {
		n, e := strconv.Atoi(u.Port())
		if e != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return u.Scheme == "http" && localHost(u.Hostname()) || u.Scheme == "https" && domain(u.Hostname())
}

// Nginx replaces both headers at the Unix socket boundary.
func (a *App) origin(r *http.Request) string {
	peer := r.Header.Get("X-Lite-Peer")
	scheme := r.Header.Get("X-Lite-Scheme")
	origin := scheme + "://" + r.Host
	if !callbackOK(origin + "/admin/callback") {
		return ""
	}
	if scheme == "http" {
		for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Real-IP", "X-Forwarded-Proto"} {
			if r.Header.Get(name) != "" {
				return ""
			}
		}
		if net.ParseIP(peer).IsLoopback() || peer != "" && peer == a.gateway {
			return origin
		}
	} else {
		s := a.cfg.Site
		c, ok := a.cfg.Certs[s.Certificate]
		u, _ := url.Parse(origin)
		if ok && c.Trusted && !c.Staging && time.Now().Before(c.End) && u.Hostname() == s.Domain {
			return origin
		}
	}
	return ""
}
func cookieName(origin string) string {
	if strings.HasPrefix(origin, "https:") {
		return "__Host-lite"
	}
	return "lite-local"
}
func setCookie(w http.ResponseWriter, origin, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName(origin) + name, Value: value, Secure: strings.HasPrefix(origin, "https:"), HttpOnly: true, SameSite: http.SameSiteLaxMode, Path: "/", MaxAge: age})
}
func cookie(r *http.Request, origin, name string) string {
	if c, e := r.Cookie(cookieName(origin) + name); e == nil {
		return c.Value
	}
	return ""
}
func (a *App) allow() bool {
	now := time.Now()
	if now.After(a.window) {
		a.attempts = 0
		a.window = now.Add(time.Minute)
	}
	for id, f := range a.flows {
		if now.After(f.Until) {
			delete(a.flows, id)
		}
	}
	for id, s := range a.sessions {
		if now.After(s.Until) {
			delete(a.sessions, id)
		}
	}
	a.attempts++
	return a.attempts <= 20
}

func (a *App) start(w http.ResponseWriter, r *http.Request, origin string, setup bool) {
	if !a.allow() {
		fail(w, 429, "尝试过多，请稍后重试")
		return
	}
	f := flow{ClientID: a.cfg.ClientID, Secret: a.keys.ClientSecret, Callback: a.cfg.Callback, Setup: setup, Verifier: random(), Binding: random(), Until: time.Now().Add(10 * time.Minute)}
	if setup {
		var p struct{ Token, ClientID, Secret, Callback string }
		if !decode(w, r, &p) {
			return
		}
		if a.token == "" || time.Now().After(a.expires) || subtle.ConstantTimeCompare([]byte(a.token), []byte(p.Token)) != 1 {
			fail(w, 403, "令牌无效或已过期")
			return
		}
		f.ClientID, f.Secret, f.Callback = p.ClientID, p.Secret, p.Callback
	} else if a.cfg.Admin == 0 {
		fail(w, 403, "尚未初始化")
		return
	}
	if !callbackOK(f.Callback) || f.Callback != origin+"/admin/callback" || f.ClientID == "" || f.Secret == "" {
		fail(w, 400, "请从回调地址所在的站点打开面板，并核对 OAuth 配置")
		return
	}
	if setup {
		a.token = ""
	}
	state := random()
	a.flows[state] = f
	setCookie(w, origin, "-flow", f.Binding, 600)
	hash := sha256.Sum256([]byte(f.Verifier))
	q := url.Values{"client_id": {f.ClientID}, "redirect_uri": {f.Callback}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"}, "scope": {""}}
	respond(w, map[string]string{"URL": a.oauthBase + "/authorize?" + q.Encode()})
}

func (a *App) github(f flow, code string) (int64, error) {
	post := url.Values{"client_id": {f.ClientID}, "client_secret": {f.Secret}, "code": {code}, "redirect_uri": {f.Callback}, "code_verifier": {f.Verifier}}
	req, e := http.NewRequest("POST", a.oauthBase+"/access_token", strings.NewReader(post.Encode()))
	if e != nil {
		return 0, e
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, e := a.clientHTTP.Do(req)
	if e != nil {
		return 0, e
	}
	defer res.Body.Close()
	var token struct {
		Value string `json:"access_token"`
	}
	invalid := errors.New("GitHub 授权失败")
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&token) != nil || token.Value == "" {
		return 0, invalid
	}
	req, e = http.NewRequest("GET", a.userURL, nil)
	if e != nil {
		return 0, e
	}
	req.Header.Set("Authorization", "Bearer "+token.Value)
	res, e = a.clientHTTP.Do(req)
	if e != nil {
		return 0, e
	}
	defer res.Body.Close()
	var user struct{ ID int64 }
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&user) != nil || user.ID <= 0 {
		return 0, invalid
	}
	return user.ID, nil
}

func (a *App) callback(w http.ResponseWriter, r *http.Request, origin string) {
	state := r.URL.Query().Get("state")
	f, ok := a.flows[state]
	if !ok || f.Binding != cookie(r, origin, "-flow") || f.Callback != origin+"/admin/callback" || time.Now().After(f.Until) {
		fail(w, 403, "授权状态无效，请返回面板重试")
		return
	}
	delete(a.flows, state)
	setCookie(w, origin, "-flow", "", -1)
	code := r.URL.Query().Get("code")
	var id int64
	if code != "" {
		id, _ = a.github(f, code)
	}
	if id == 0 || a.cfg.Admin != 0 && id != a.cfg.Admin {
		a.event("GitHub 登录失败")
		http.Redirect(w, r, "/admin/?failed", 303)
		return
	}
	if f.Setup {
		c, s := a.cfg, a.keys
		c.Admin, c.ClientID, c.Callback, s.ClientSecret = id, f.ClientID, f.Callback, f.Secret
		if a.save(c, s) != nil {
			fail(w, 500, "保存失败，请通过 CLI 重发令牌")
			return
		}
		clear(a.flows)
		clear(a.sessions)
		a.token = ""
		a.event("管理员配置已保存")
	}
	sid := random()
	age := a.cfg.Hours * 3600
	a.sessions[sid] = session{origin, random(), time.Now().Add(time.Duration(age) * time.Second)}
	setCookie(w, origin, "", sid, age)
	http.Redirect(w, r, "/admin/", 303)
}
