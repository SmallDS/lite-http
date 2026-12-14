package app

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"
)

func localCA(t *testing.T) issuer {
	t.Helper()
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Lite HTTP Test CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, root, root, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	return func(c Cert, _ string, _ *x509.Certificate) ([]byte, []byte, error) {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return nil, nil, e
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: c.Names[0]}, DNSNames: c.Names, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 2, 0), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		b, e := x509.CreateCertificate(rand.Reader, leaf, root, &key.PublicKey, rootKey)
		if e != nil {
			return nil, nil, e
		}
		pk, e := x509.MarshalECPrivateKey(key)
		return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: pk}), e
	}
}

func TestLifecycle(t *testing.T) {
	a := fresh(t)
	a.issueFunc = localCA(t)
	sid, csrf := random(), random()
	a.sessions[sid] = session{local, csrf, time.Now().Add(time.Hour)}
	order := Order{Names: []string{"*.example.org"}, Method: "http-01", Email: "user@example.org", Agree: true, Staging: true}
	if validate(order) == nil {
		t.Fatal("wildcard over HTTP")
	}
	order.Names = []string{"example.org", "www.example.org"}
	if w := call(a, "api/order", order, sid, csrf); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var c Cert
	for _, c = range a.cfg.Certs {
	}
	if c.Trusted || !c.Staging || !c.validFor("www.example.org") {
		t.Fatal("certificate metadata")
	}
	if call(a, "api/order", order, sid, csrf).Code == 200 {
		t.Fatal("duplicate order")
	}
	for _, name := range append(pemFiles, "bundle.zip") {
		route := "api/download?id=" + c.ID + "&file=" + name
		if call(a, route, nil, "", "").Code != 401 {
			t.Fatal("anonymous download")
		}
		w := call(a, route, nil, sid, "")
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("download failed")
		}
		if name == "bundle.zip" {
			z, e := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
			if e != nil || len(z.File) != 4 {
				t.Fatal("bad bundle")
			}
			for _, n := range pemFiles {
				if _, e = z.Open(n); e != nil {
					t.Fatal(e)
				}
			}
		} else {
			block, _ := pem.Decode(w.Body.Bytes())
			if block == nil {
				t.Fatal("invalid PEM")
			}
			st, e := os.Stat(a.path(c) + "/" + name)
			if e != nil || st.Mode().Perm() != 0600 {
				t.Fatal("unsafe permissions")
			}
		}
	}
	site := a.cfg.Site
	site.Domain, site.Certificate = "example.org", c.ID
	if e := a.site(site, nil, 12); e != nil {
		t.Fatal(e)
	}
	if a.remove(c) == nil {
		t.Fatal("deleted active certificate")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.issue(c, true); e != nil {
		t.Fatal(e)
	}
	next := a.cfg.Certs[c.ID]
	if next.Version == c.Version || next.Serial == c.Serial {
		t.Fatal("renewal did not change key pair")
	}
	a.reload = func(config string) error {
		if !strings.Contains(config, next.Version) {
			return errors.New("reject new config")
		}
		return nil
	}
	if a.issue(next, true) == nil {
		t.Fatal("expected failure")
	}
	target, _ := os.Readlink(a.root + "/certs/" + c.ID + "/current")
	if target != next.Version || a.cfg.Certs[c.ID].Version != target || a.cfg.Certs[c.ID].Failures != 1 {
		t.Fatal("rollback failed")
	}
	if a.issue(a.cfg.Certs[c.ID], true) == nil {
		t.Fatal("no backoff")
	}
	logs := strings.Join(a.logs(), "")
	for _, s := range []string{sid, csrf, "PRIVATE KEY"} {
		if strings.Contains(logs, s) {
			t.Fatal("sensitive log")
		}
	}
}
func TestImports(t *testing.T) {
	a := fresh(t)
	ca := localCA(t)
	c := Cert{Names: []string{"example.org"}}
	b, k, _ := ca(c, "", nil)
	_, other, _ := ca(c, "", nil)
	if _, e := check(&c, b, other); e == nil {
		t.Fatal("wrong key")
	}
	if _, e := check(&Cert{Names: []string{"example.net"}}, b, k); e == nil {
		t.Fatal("wrong SAN")
	}
	leaf, _ := pem.Decode(b)
	if _, e := check(&c, pem.EncodeToMemory(leaf), k); e == nil {
		t.Fatal("missing chain")
	}
	if err := a.order(Order{Names: c.Names, Method: "import", Fullchain: string(b), Key: string(k)}); err != nil {
		t.Fatal(err)
	}
	for _, v := range a.cfg.Certs {
		if v.Trusted || a.issue(v, true) == nil {
			t.Fatal("import misclassified")
		}
	}
}

func TestStatic(t *testing.T) {
	a := fresh(t)
	for _, name := range []string{"../index.html", "/index.html", "index.js", "admin/index.html", "foo/../bar.css", "link.html", "good.css"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		z.Create("index.html")
		f := &zip.FileHeader{Name: name}
		if name == "link.html" {
			f.SetMode(os.ModeSymlink | 0777)
		}
		z.CreateHeader(f)
		z.Close()
		if (extract(t.TempDir(), b.Bytes()) == nil) != (name == "good.css") {
			t.Fatal(name)
		}
	}
	s := a.cfg.Site
	s.Domain = "bad.org;include evil"
	if a.site(s, nil, 12) == nil {
		t.Fatal("nginx injection")
	}
	s.Domain = "example.org"
	s.Title = "<script>alert(1)</script>"
	if err := a.site(s, nil, 12); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(a.root + "/www/" + a.cfg.Site.Directory + "/index.html")
	if bytes.Contains(b, []byte("<script>")) {
		t.Fatal("unescaped template")
	}
}
