package app

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"litehttp/web"
	"os"
	"path"
	"regexp"
	"strings"
)

var label = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func domain(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	for _, v := range strings.Split(s, ".") {
		if !label.MatchString(v) {
			return false
		}
	}
	return strings.ContainsAny(s[strings.LastIndexByte(s, '.')+1:], "abcdefghijklmnopqrstuvwxyz")
}

var static = template.Must(template.ParseFS(web.Files, "templates/index.html"))
var unsafeArchive = errors.New("ZIP 需包含根目录 index.html，仅允许静态文件，解压后不超过 32 MiB")

func extract(dir string, data []byte) error {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > 512 {
		return unsafeArchive
	}
	budget := int64(32 << 20)
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || name == "." || name == ".." || path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(strings.ToLower(name)+"/", "admin/") || strings.HasPrefix(name, ".well-known/") {
			return unsafeArchive
		}
		if f.FileInfo().IsDir() {
			continue
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".html", ".htm", ".css", ".jpg", ".jpeg", ".png", ".webp", ".avif", ".gif", ".ico", ".txt", ".woff", ".woff2":
		default:
			return unsafeArchive
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(budget) {
			return unsafeArchive
		}
		reader, err := f.Open()
		if err != nil {
			return unsafeArchive
		}
		b, err := io.ReadAll(io.LimitReader(reader, budget+1))
		reader.Close()
		budget -= int64(len(b))
		if err != nil || budget < 0 {
			return unsafeArchive
		}
		target := dir + "/" + name
		if os.MkdirAll(path.Dir(target), 0700) != nil || atomic(target, b) != nil {
			return unsafeArchive
		}
	}
	if st, e := os.Stat(dir + "/index.html"); e != nil || !st.Mode().IsRegular() {
		return unsafeArchive
	}
	return nil
}
func (a *App) render(s *Site, archive []byte) error {
	if s.Template == "upload" && archive == nil {
		if a.cfg.Site.Template != "upload" {
			return unsafeArchive
		}
		s.Directory = a.cfg.Site.Directory
		return nil
	}
	dir, err := os.MkdirTemp(a.root+"/www", "site-")
	if err != nil {
		return err
	}
	s.Directory = path.Base(dir)
	if archive != nil {
		s.Template = "upload"
		err = extract(dir, archive)
	} else {
		var b bytes.Buffer
		if err = static.Execute(&b, s); err == nil {
			err = atomic(dir+"/index.html", b.Bytes())
		}
	}
	if err != nil {
		os.RemoveAll(dir)
	}
	return err
}
func (a *App) site(s Site, b []byte, hours int) error {
	if s.Domain != "" && !domain(s.Domain) || hours < 1 || hours > 168 || len(s.Content) > 50000 || len(s.Title) > 200 || s.Template != "day" && s.Template != "night" && s.Template != "upload" {
		return errors.New("域名、模板、内容或会话时长无效")
	}
	if s.Certificate != "" {
		c, ok := a.cfg.Certs[s.Certificate]
		if !ok || !c.validFor(s.Domain) {
			return errors.New("请选择覆盖当前域名的有效证书")
		}
	}
	old := a.cfg.Site.Directory
	if e := a.render(&s, b); e != nil {
		return e
	}
	cfg := a.cfg
	cfg.Site, cfg.Hours = s, hours
	if err := a.deploy(cfg); err != nil {
		if old != s.Directory {
			os.RemoveAll(a.root + "/www/" + s.Directory)
		}
		return err
	}
	a.event("网站配置已更新")
	return nil
}

func (a *App) deploy(c Config) error {
	if err := a.reload(a.nginx(c)); err != nil {
		a.event("Nginx 重载失败")
	} else if err = a.save(c, a.keys); err == nil {
		a.event("Nginx 重载成功")
		return nil
	}
	if err := a.reload(a.nginx(a.cfg)); err != nil {
		a.event("Nginx 回滚失败，请检查磁盘和配置")
		return errors.New("回滚失败，请检查容器")
	}
	a.event("已恢复上个配置")
	return errors.New("部署失败，已恢复上个配置")
}

func (a *App) nginx(c Config) string {
	s := c.Site
	tls, redirect := "", ""
	if cert, ok := c.Certs[s.Certificate]; ok {
		tls = fmt.Sprintf("listen 443 ssl; ssl_certificate %s/fullchain.pem; ssl_certificate_key %s/privkey.pem;", a.path(cert), a.path(cert))
		redirect = "if ($scheme = http) { return 308 https://" + s.Domain + "$request_uri; }"
	}
	return fmt.Sprintf(`pid /tmp/lite-nginx.pid;
worker_processes 1;
worker_shutdown_timeout 10s;
error_log /dev/null crit;
events {worker_connections 1024;}
http {
 include /etc/nginx/mime.types;
 default_type application/octet-stream;
 access_log off;
 server_tokens off;
 client_body_temp_path /tmp/lite-body;
 proxy_temp_path /tmp/lite-proxy;
 fastcgi_temp_path /tmp/lite-fastcgi;
 uwsgi_temp_path /tmp/lite-uwsgi;
 scgi_temp_path /tmp/lite-scgi;
 client_max_body_size 12m;
 absolute_redirect off;
 server {
  listen unix:/tmp/lite-probe.sock;
  return 200 "GENERATION";
 }
 server {
  listen 80;
  %s
  root %s/www/%s;
  disable_symlinks on;
  location = /admin { return 308 /admin/; }
  location ^~ /admin/ {
   proxy_set_header Host $http_host;
   proxy_set_header X-Lite-Peer $remote_addr;
   proxy_set_header X-Lite-Scheme $scheme;
   proxy_read_timeout 600s;
   proxy_request_buffering off;
   proxy_buffering off;
   proxy_pass http://unix:/tmp/lite-app.sock:;
  }
  location ^~ /.well-known/acme-challenge/ {
   root %s/acme/http;
   default_type text/plain;
   try_files $uri =404;
  }
  location / {
   %s
   add_header Content-Security-Policy "sandbox; default-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'" always;
   add_header X-Content-Type-Options nosniff always;
   try_files $uri $uri/ =404;
  }
 }
}
`, tls, a.root, s.Directory, a.root, redirect)
}
