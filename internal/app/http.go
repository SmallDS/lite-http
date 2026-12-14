package app

import (
	"encoding/json"
	"errors"
	"io"
	"litehttp/web"
	"net/http"
	"strings"
	"time"
)

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	respond(w, map[string]string{"Error": msg})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(w, 400, "请求格式无效")
		return false
	}
	return true
}

type Backup struct {
	Site  Site
	Hours int
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	a.mu.Lock()
	defer a.mu.Unlock()
	origin := a.origin(r)
	if origin == "" {
		fail(w, 403, "请通过本地 SSH 隧道或有效 HTTPS 访问")
		return
	}
	p := r.URL.Path
	initialized := a.cfg.Admin != 0
	setup := !initialized || a.token != "" && time.Now().Before(a.expires)
	if r.Method == "GET" {
		switch p {
		case "/admin/setup":
			if !setup {
				http.NotFound(w, r)
				return
			}
		case "/admin/":
			if !initialized {
				http.Redirect(w, r, "/admin/setup"+queryFailure(r), 303)
				return
			}
		case "/admin/callback":
			a.callback(w, r, origin)
			return
		}
		file := map[string]string{"/admin/setup": "index.html", "/admin/": "index.html", "/admin/style.css": "style.css", "/admin/app.js": "app.js"}[p]
		if file != "" {
			b, e := web.Files.ReadFile("admin/" + file)
			if e != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", map[string]string{"index.html": "text/html; charset=utf-8", "app.js": "text/javascript; charset=utf-8", "style.css": "text/css; charset=utf-8"}[file])
			w.Write(b)
			return
		}
	} else if r.Method != "POST" {
		fail(w, 405, "不支持的操作")
		return
	}
	if !strings.HasPrefix(p, "/admin/api/") {
		http.NotFound(w, r)
		return
	}
	api := strings.TrimPrefix(p, "/admin/api/")
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
		fail(w, 403, "请从当前站点访问")
		return
	}
	if from := r.Header.Get("Origin"); from != "" && from != origin {
		fail(w, 403, "请求来源无效")
		return
	}
	post := r.Method == "POST"
	if post {
		if r.Header.Get("Origin") != origin || r.Header.Get("X-Lite-Request") != "1" {
			fail(w, 403, "请求来源无效")
			return
		}
		if api == "setup" || api == "login" {
			if api == "setup" && !setup {
				http.NotFound(w, r)
				return
			}
			a.start(w, r, origin, api == "setup")
			return
		}
	}
	sid := cookie(r, origin, "")
	sess, ok := a.sessions[sid]
	if !ok || sess.Origin != origin || time.Now().After(sess.Until) {
		delete(a.sessions, sid)
		fail(w, 401, "请登录")
		return
	}
	if post && r.Header.Get("X-CSRF-Token") != sess.CSRF {
		fail(w, 403, "请刷新页面后重试")
		return
	}
	q := r.URL.Query()
	cert, exists := a.cfg.Certs[q.Get("id")]
	if !post {
		switch api {
		case "status":
			cfg := a.cfg
			cfg.SecretFile = ""
			respond(w, map[string]any{"Config": cfg, "CSRF": sess.CSRF, "DNS": a.keys.Cloudflare != "", "Running": a.running, "Busy": a.busy != "", "Logs": a.logs(), "Version": "0.1.0", "Until": sess.Until})
		case "backup":
			w.Header().Set("Content-Disposition", "attachment; filename=lite-http.json")
			respond(w, Backup{a.cfg.Site, a.cfg.Hours})
		case "download":
			if !exists {
				fail(w, 404, "证书不存在")
				return
			}
			a.download(w, cert, q.Get("file"))
		default:
			http.NotFound(w, r)
		}
		return
	}
	var err error
	switch api {
	case "logout":
		delete(a.sessions, sid)
		setCookie(w, origin, "", "", -1)
	case "settings":
		var v struct {
			ClientID, Callback, Secret string
			Hours                      int
		}
		if !decode(w, r, &v) {
			return
		}
		if !callbackOK(v.Callback) || v.ClientID == "" || v.Hours < 1 || v.Hours > 168 {
			fail(w, 400, "回调地址、Client ID 或时长无效")
			return
		}
		cfg, keys := a.cfg, a.keys
		cfg.ClientID, cfg.Callback, cfg.Hours = v.ClientID, v.Callback, v.Hours
		if v.Secret != "" {
			keys.ClientSecret = v.Secret
		}
		err = a.save(cfg, keys)
		if err == nil {
			clear(a.flows)
			a.event("登录配置已更新")
		}
	case "dns":
		var v struct{ Token string }
		if !decode(w, r, &v) {
			return
		}
		s := a.keys
		s.Cloudflare = strings.TrimSpace(v.Token)
		err = a.save(a.cfg, s)
		if err == nil {
			a.event("DNS 配置已更新")
		}
	case "site", "restore":
		v := Backup{Hours: a.cfg.Hours}
		if api == "site" {
			if !decode(w, r, &v.Site) {
				return
			}
		} else if !decode(w, r, &v) {
			return
		}
		err = a.site(v.Site, nil, v.Hours)
	case "upload":
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 10<<20))
		if e != nil || len(data) == 0 {
			err = unsafeArchive
		} else {
			err = a.site(a.cfg.Site, data, a.cfg.Hours)
		}
	case "order":
		var v Order
		if !decode(w, r, &v) {
			return
		}
		err = a.order(v)
	case "renew", "delete":
		if !exists {
			fail(w, 404, "证书不存在")
			return
		}
		if api == "delete" {
			err = a.remove(cert)
		} else {
			err = a.issue(cert, true)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if errors.Is(err, invalidCert) || api == "order" {
			a.event("证书操作失败")
		}
		fail(w, 400, a.certError(err))
		return
	}
	respond(w, struct{}{})
}
func queryFailure(r *http.Request) string {
	if r.URL.Query().Has("failed") {
		return "?failed"
	}
	return ""
}
