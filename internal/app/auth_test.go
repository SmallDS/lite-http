package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const local = "http://127.0.0.1:8080"

func fresh(t *testing.T) *App {
	t.Helper()
	a, e := New(t.TempDir(), io.Discard)
	if e != nil {
		t.Fatal(e)
	}
	a.reload = func(string) error { return nil }
	return a
}

func fakeGitHub(t *testing.T, a *App) {
	var codes sync.Map
	h := http.NewServeMux()
	h.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("scope") != "" {
			http.Error(w, "bad request", 400)
			return
		}
		code := random()
		codes.Store(code, q.Get("code_challenge"))
		http.Redirect(w, r, q.Get("redirect_uri")+"?state="+url.QueryEscape(q.Get("state"))+"&code="+code, 302)
	})
	h.HandleFunc("/access_token", func(w http.ResponseWriter, r *http.Request) {
		challenge, ok := codes.LoadAndDelete(r.FormValue("code"))
		hash := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if !ok || challenge != base64.RawURLEncoding.EncodeToString(hash[:]) {
			w.WriteHeader(401)
			return
		}
		respond(w, map[string]string{"access_token": random()})
	})
	h.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(401)
			return
		}
		respond(w, map[string]int{"id": 123456})
	})
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	a.oauthBase = s.URL
	a.userURL = s.URL + "/user"
}

func call(a *App, path string, body any, sid, csrf string) *httptest.ResponseRecorder {
	verb := "GET"
	if body != nil {
		verb = "POST"
	}
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(verb, local+"/admin/"+path, bytes.NewReader(b))
	r.Header.Set("X-Lite-Peer", "127.0.0.1")
	r.Header.Set("X-Lite-Scheme", "http")
	r.Header.Set("Origin", local)
	r.Header.Set("X-Lite-Request", "1")
	r.Header.Set("X-CSRF-Token", csrf)
	if sid != "" {
		r.AddCookie(&http.Cookie{Name: "lite-local", Value: sid})
		r.AddCookie(&http.Cookie{Name: "lite-local-flow", Value: sid})
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}
func setupValues(a *App) map[string]string {
	return map[string]string{"ClientID": "test", "Secret": random(), "Token": a.token, "Callback": local + "/admin/callback"}
}

func TestSetupConcurrent(t *testing.T) {
	a := fresh(t)
	fields := setupValues(a)
	a.expires = time.Now().Add(-time.Minute)
	if call(a, "api/setup", fields, "", "").Code != 403 {
		t.Fatal("expired token")
	}
	a.resetToken()
	fields = setupValues(a)
	results := make(chan int, 8)
	for range 8 {
		go func() { results <- call(a, "api/setup", fields, "", "").Code }()
	}
	count := 0
	for range 8 {
		if <-results == 200 {
			count++
		}
	}
	if count != 1 || a.cfg.Admin != 0 || call(a, "api/setup", fields, "", "").Code == 200 {
		t.Fatal("setup replay")
	}
}

func begin(t *testing.T, a *App) (string, string) {
	path, fields := "api/setup", setupValues(a)
	if a.cfg.Admin != 0 {
		path = "api/login"
		fields = nil
	}
	w := call(a, path, fields, "", "")
	if w.Code != 200 {
		t.Fatal("authorization failed", w.Code)
	}
	var target struct{ URL string }
	json.NewDecoder(w.Body).Decode(&target)
	cl := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := cl.Get(target.URL)
	if e != nil {
		t.Fatal("mock OAuth request failed")
	}
	defer res.Body.Close()
	return strings.TrimPrefix(res.Header.Get("Location"), local+"/admin/"), w.Result().Cookies()[0].Value
}
func TestOAuth(t *testing.T) {
	a := fresh(t)
	fakeGitHub(t, a)
	p, b := begin(t, a)
	if call(a, p, nil, random(), "").Code != 403 || call(a, "callback?state=invalid", nil, b, "").Code != 403 {
		t.Fatal("state")
	}
	for k, f := range a.flows {
		f.Verifier = random()
		a.flows[k] = f
	}
	call(a, p, nil, b, "")
	if a.cfg.Admin != 0 || len(a.sessions) > 0 {
		t.Fatal("invalid PKCE")
	}
	a.resetToken()
	p, b = begin(t, a)
	w := call(a, p, nil, b, "")
	if w.Code != 303 || a.cfg.Admin != 123456 || call(a, p, nil, b, "").Code != 403 || call(a, "setup", nil, "", "").Code != 404 {
		t.Fatal("binding or replay")
	}
	var sid string
	for id := range a.sessions {
		sid = id
	}
	if sid == "" || call(a, "api/status?sid="+sid, nil, "", "").Code != 401 {
		t.Fatal("session fixation")
	}
	sess := a.sessions[sid]
	if call(a, "api/dns", map[string]string{"Token": random()}, sid, "").Code != 403 {
		t.Fatal("csrf")
	}
	if call(a, "api/logout", struct{}{}, sid, sess.CSRF).Code != 200 || call(a, "api/status", nil, sid, "").Code != 401 {
		t.Fatal("logout")
	}
	sess.Until = time.Now().Add(-time.Second)
	a.sessions[sid] = sess
	if call(a, "api/status", nil, sid, "").Code != 401 {
		t.Fatal("expiry")
	}
	restarted, e := New(a.root, io.Discard)
	if e != nil || restarted.cfg.Admin != 123456 || restarted.keys != a.keys || restarted.token != "" {
		t.Fatal("persistence")
	}
	a.cfg.Admin++
	p, b = begin(t, a)
	call(a, p, nil, b, "")
	if len(a.sessions) != 0 {
		t.Fatal("wrong account")
	}
}

func TestGateway(t *testing.T) {
	a := fresh(t)
	r := httptest.NewRequest("GET", local+"/admin/setup", nil)
	r.Header.Set("X-Lite-Scheme", "http")
	r.Header.Set("X-Lite-Peer", "198.51.100.1")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-For", "127.0.0.1")
	if a.origin(r) != "" {
		t.Fatal("forged host")
	}
	for _, s := range []string{"http://example.com/admin/callback", "https://bad;host.org/admin/callback", "http://127.0.0.1:99999/admin/callback", "https://example.com/admin/callback?x"} {
		if callbackOK(s) {
			t.Fatal("unsafe callback")
		}
	}
	a.sessions["s"] = session{local, "c", time.Now().Add(time.Hour)}
	r = httptest.NewRequest("POST", local+"/admin/api/logout", nil)
	for k, v := range map[string]string{"Origin": "https://other.example", "X-Lite-Scheme": "http", "X-Lite-Peer": "127.0.0.1", "X-CSRF-Token": "c", "X-Lite-Request": "1", "Cookie": "lite-local=s"} {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross origin")
	}
}

var browser = flag.Bool("browser", false, "run isolated browser fixture")

func TestBrowser(t *testing.T) {
	if !*browser {
		t.Skip("requires disposable nginx container")
	}
	if err := serve(func(a *App) {
		fakeGitHub(t, a)
		a.issueFunc = localCA(t)
		if err := os.WriteFile("/tmp/browser-token", []byte(a.token), 0600); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
}
