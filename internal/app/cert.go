package app

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"

	"maps"
	"math/rand/v2"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"
	"time"
)

type Cert struct {
	ID, Version, Method, Email, CN, Issuer, Algorithm, Serial, Result string
	Names                                                             []string
	Start, End, Retry, PollAfter, RenewAt                             time.Time
	Staging, Trusted                                                  bool
	Failures                                                          int
}
type Order struct {
	Names                         []string
	Email, Method, Fullchain, Key string
	Staging, Agree                bool
}
type issuer func(Cert, string, *x509.Certificate) ([]byte, []byte, error)

var pemFiles = []string{"cert.pem", "fullchain.pem", "chain.pem", "privkey.pem"}
var invalidCert = errors.New("证书链、有效期、域名或私钥校验失败")

func (c Cert) validFor(domain string) bool {
	leaf := x509.Certificate{DNSNames: c.Names}
	return domain != "" && leaf.VerifyHostname(domain) == nil && time.Now().Before(c.End) && time.Now().After(c.Start)
}
func (a *App) path(c Cert) string { return a.root + "/certs/" + c.ID + "/" + c.Version }
func (a *App) link(c Cert) error {
	dir := a.root + "/certs/" + c.ID
	temp := dir + "/." + random()
	if err := os.Symlink(c.Version, temp); err != nil {
		return err
	}
	defer os.Remove(temp)
	return os.Rename(temp, dir+"/current")
}
func check(cert *Cert, b, key []byte) (map[string][]byte, error) {
	pair, e := tls.X509KeyPair(b, key)
	if e != nil || len(pair.Certificate) < 2 {
		return nil, invalidCert
	}
	leaf := pair.Leaf
	if leaf == nil {
		leaf, e = x509.ParseCertificate(pair.Certificate[0])
		if e != nil {
			return nil, invalidCert
		}
	}
	for _, name := range leaf.DNSNames {
		if !domain(strings.TrimPrefix(strings.ToLower(name), "*.")) {
			return nil, invalidCert
		}
	}
	if leaf.IsCA || len(leaf.DNSNames) == 0 {
		return nil, invalidCert
	}
	for _, name := range cert.Names {
		if !slices.Contains(leaf.DNSNames, name) && leaf.VerifyHostname(name) != nil {
			return nil, invalidCert
		}
	}
	inter := x509.NewCertPool()
	last := leaf
	var full, chain bytes.Buffer
	for i, der := range pair.Certificate {
		block := &pem.Block{Type: "CERTIFICATE", Bytes: der}
		pem.Encode(&full, block)
		if i == 0 {
			continue
		}
		parent, err := x509.ParseCertificate(der)
		if err != nil || last.CheckSignatureFrom(parent) != nil || !bytes.Equal(last.RawIssuer, parent.RawSubject) || time.Now().Before(parent.NotBefore) || time.Now().After(parent.NotAfter) {
			return nil, invalidCert
		}
		inter.AddCert(parent)
		pem.Encode(&chain, block)
		last = parent
	}
	opts := x509.VerifyOptions{Intermediates: inter}
	_, e = leaf.Verify(opts)
	cert.Trusted = e == nil && !cert.Staging
	if e != nil {
		if !cert.Staging && last.CheckSignatureFrom(last) != nil {
			return nil, invalidCert
		}
		opts.Roots = x509.NewCertPool()
		opts.Roots.AddCert(last)
		if _, err := leaf.Verify(opts); err != nil {
			return nil, invalidCert
		}
	}
	k, rest := pem.Decode(key)
	if k == nil || len(bytes.TrimSpace(rest)) != 0 || !strings.HasSuffix(k.Type, "PRIVATE KEY") {
		return nil, invalidCert
	}
	cert.CN, cert.Names, cert.Issuer = leaf.Subject.CommonName, leaf.DNSNames, leaf.Issuer.String()
	cert.Start, cert.End = leaf.NotBefore, leaf.NotAfter
	cert.Serial, cert.Algorithm = leaf.SerialNumber.Text(16), leaf.PublicKeyAlgorithm.String()+" / "+leaf.SignatureAlgorithm.String()
	return map[string][]byte{"cert.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}), "chain.pem": chain.Bytes(), "fullchain.pem": full.Bytes(), "privkey.pem": pem.EncodeToMemory(k)}, nil
}

func (a *App) install(c Cert, b, key []byte) error {
	files, err := check(&c, b, key)
	if err != nil {
		return err
	}
	prev, renew := a.cfg.Certs[c.ID]
	if renew && a.cfg.Site.Certificate == c.ID && !c.validFor(a.cfg.Site.Domain) {
		return invalidCert
	}
	c.Version = random()
	c.Failures, c.Retry, c.RenewAt, c.PollAfter = 0, time.Time{}, time.Time{}, time.Time{}
	c.Result = "签发成功"
	if c.Method == "import" {
		c.Result = "已导入"
	} else if renew {
		c.Result = "续期成功"
	}
	dir := a.path(c)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for name, data := range files {
		if err = atomic(dir+"/"+name, data); err != nil {
			os.RemoveAll(dir)
			return err
		}
	}
	cfg := a.cfg
	cfg.Certs = maps.Clone(cfg.Certs)
	cfg.Certs[c.ID] = c
	if renew {
		cfg.Last = c.Result + " · " + c.Names[0]
	}
	if err = a.link(c); err != nil {
		return err
	}
	if err = a.deploy(cfg); err != nil {
		if renew {
			if a.link(prev) != nil {
				a.event("证书路径回滚失败")
			}
		} else {
			os.Remove(a.root + "/certs/" + c.ID + "/current")
		}
		return err
	}
	a.event(c.Result)
	return nil
}
func validate(o Order) error {
	if len(o.Names) < 1 || len(o.Names) > 100 {
		return errors.New("请填写 1 至 100 个域名")
	}
	seen := map[string]bool{}
	for _, n := range o.Names {
		if !domain(strings.TrimPrefix(n, "*.")) || seen[n] {
			return errors.New("域名无效或重复")
		}
		if strings.HasPrefix(n, "*.") && o.Method == "http-01" {
			return errors.New("泛域名必须使用 DNS-01")
		}
		seen[n] = true
	}
	if o.Method == "import" {
		return nil
	}
	email, e := mail.ParseAddress(o.Email)
	if e != nil || email.Address != o.Email || !o.Agree || o.Method != "http-01" && o.Method != "dns-01" {
		return errors.New("请检查邮箱、验证方式及服务协议")
	}
	return nil
}
func (a *App) order(o Order) error {
	if e := validate(o); e != nil {
		return e
	}
	c := Cert{ID: random(), Names: o.Names, Method: o.Method, Email: o.Email, Staging: o.Staging}
	if o.Method == "import" {
		c.Staging = false
		return a.install(c, []byte(o.Fullchain), []byte(o.Key))
	}
	for _, v := range a.cfg.Certs {
		if v.Method != "import" && v.Staging == c.Staging && sameNames(v.Names, c.Names) {
			return errors.New("证书已存在，请使用续期")
		}
	}
	return a.issue(c, false)
}
func sameNames(a, b []string) bool {
	return len(a) == len(b) && slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}
func (a *App) issue(c Cert, renew bool) error {
	if a.busy != "" {
		return errors.New("已有任务进行中")
	}
	if c.Method == "import" || time.Now().Before(c.Retry) {
		return errors.New("导入证书不可续期，或尚在重试冷却期")
	}
	missingDNS := c.Method == "dns-01" && a.keys.Cloudflare == ""
	if missingDNS && !renew {
		return errors.New("请先保存 Cloudflare 凭据")
	}
	var old *x509.Certificate
	if renew {
		old = a.leaf(c)
	}
	var b, key []byte
	var e error
	if missingDNS {
		e = errors.New("缺少 DNS 凭据")
	} else {
		a.busy = c.ID
		token := a.keys.Cloudflare
		func() {
			a.mu.Unlock()
			defer a.mu.Lock()
			b, key, e = a.issueFunc(c, token, old)
		}()
		a.busy = ""
	}
	if e == nil {
		e = a.install(c, b, key)
	} else if !missingDNS {
		e = errors.New("ACME 请求失败，请检查网络、验证条件和 CA 限额")
	}
	if e != nil {
		if renew {
			c.Failures++
			c.Retry = time.Now().Add(time.Hour << min(c.Failures-1, 6))
			c.Result = "续期失败"
			cfg := a.cfg
			cfg.Last = c.Result + " · " + c.Names[0]
			if c.Retry.Before(cfg.Next) {
				cfg.Next = c.Retry
			}
			cfg.Certs = maps.Clone(cfg.Certs)
			cfg.Certs[c.ID] = c
			if a.save(cfg, a.keys) != nil {
				a.event("保存重试状态失败")
			}
			a.event(c.Result)
		} else {
			a.event("申请失败")
		}
	}
	return e
}
func (a *App) remove(c Cert) error {
	if a.cfg.Site.Certificate == c.ID || a.busy == c.ID {
		return errors.New("请先解绑或等待任务结束")
	}
	cfg := a.cfg
	cfg.Certs = maps.Clone(cfg.Certs)
	delete(cfg.Certs, c.ID)
	if e := a.save(cfg, a.keys); e != nil {
		return e
	}
	a.event("证书已删除")
	return os.RemoveAll(a.root + "/certs/" + c.ID)
}

func (a *App) download(w http.ResponseWriter, c Cert, file string) {
	if file != "bundle.zip" && !slices.Contains(pemFiles, file) {
		fail(w, 404, "文件不存在")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	if file == "bundle.zip" {
		w.Header().Set("Content-Type", "application/zip")
		z := zip.NewWriter(w)
		defer z.Close()
		for _, name := range pemFiles {
			b, e := os.ReadFile(a.path(c) + "/" + name)
			if e != nil {
				return
			}
			f, e := z.Create(name)
			if e != nil {
				return
			}
			if _, e = f.Write(b); e != nil {
				return
			}
		}
		return
	}
	b, e := os.ReadFile(a.path(c) + "/" + file)
	if e != nil {
		fail(w, 404, "文件不存在")
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Write(b)
}

func nextCheck() time.Time { return time.Now().Add(8*time.Hour + rand.N(3*time.Hour)) }
func (a *App) tick() {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.busy != "" || now.Before(a.cfg.Next) {
		return
	}
	next := nextCheck()
	for id := range a.cfg.Certs {
		c, exists := a.cfg.Certs[id]
		if !exists || c.Method == "import" {
			continue
		}
		if now.Before(c.Retry) {
			if c.Retry.Before(next) {
				next = c.Retry
			}
			continue
		}
		a.busy = id
		a.mu.Unlock()
		due := a.due(&c, now, next)
		a.mu.Lock()
		a.busy = ""
		if !due.After(now) {
			if err := a.issue(c, true); err != nil {
				if retry := a.cfg.Certs[id].Retry; retry.After(now) && retry.Before(next) {
					next = retry
				}
			}
		} else {
			if due.Before(next) {
				next = due
			}
			c.RenewAt = due
			if c.PollAfter.After(now) && c.PollAfter.Before(next) {
				next = c.PollAfter
			}
			a.cfg.Certs[id] = c
		}
	}
	cfg := a.cfg
	cfg.Next = next
	if e := a.save(cfg, a.keys); e != nil {
		a.event("保存检查时间失败")
	}
}
func (a *App) schedule() {
	for {
		a.tick()
		time.Sleep(time.Minute)
	}
}

func (a *App) certError(e error) string {
	if _, ok := e.(*os.PathError); ok {
		return "文件写入失败"
	}
	return e.Error()
}
