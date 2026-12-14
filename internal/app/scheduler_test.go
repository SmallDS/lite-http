package app

import (
	"crypto/x509"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestScheduler(t *testing.T) {
	a := fresh(t)
	ca := localCA(t)
	c := Cert{ID: random(), Names: []string{"example.org"}, Method: "http-01", Staging: true}
	chain, key, e := ca(c, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = a.install(c, chain, key); e != nil {
		t.Fatal(e)
	}
	c = a.cfg.Certs[c.ID]
	markDue := func(c Cert) {
		c.PollAfter = time.Now().Add(time.Hour)
		c.RenewAt = time.Now().Add(-time.Minute)
		a.cfg.Certs[c.ID] = c
		a.cfg.Next = c.RenewAt
	}
	markDue(c)
	calls := 0
	a.issueFunc = func(c Cert, token string, old *x509.Certificate) ([]byte, []byte, error) {
		calls++
		if old == nil {
			t.Fatal("missing previous certificate")
		}
		a.mu.Lock()
		duplicate := a.issue(c, true)
		a.mu.Unlock()
		if duplicate == nil {
			t.Fatal("duplicate active order")
		}
		return ca(c, token, old)
	}
	a.tick()
	a.tick()
	updated := a.cfg.Certs[c.ID]
	if calls != 1 || updated.Version == c.Version {
		t.Fatal("automatic renewal")
	}
	markDue(updated)
	a.issueFunc = func(Cert, string, *x509.Certificate) ([]byte, []byte, error) {
		return nil, nil, errors.New("secret provider response")
	}
	a.tick()
	failed := a.cfg.Certs[c.ID]
	if failed.Version != updated.Version || failed.Failures != 1 || time.Until(failed.Retry) < 59*time.Minute || a.cfg.Next.After(failed.Retry) {
		t.Fatal("retry or rollback")
	}
	if strings.Contains(strings.Join(a.logs(), ""), "secret provider response") {
		t.Fatal("raw provider error")
	}
}

func TestSettingsAndBackup(t *testing.T) {
	a := fresh(t)
	sid, csrf := random(), random()
	a.sessions[sid] = session{local, csrf, time.Now().Add(time.Hour)}
	dns := random()
	if call(a, "api/dns", map[string]string{"Token": dns}, sid, csrf).Code != 200 {
		t.Fatal("save DNS")
	}
	secret := random()
	if call(a, "api/settings", map[string]any{"ClientID": "test", "Secret": secret, "Callback": local + "/admin/callback", "Hours": 24}, sid, csrf).Code != 200 {
		t.Fatal("save settings")
	}
	st, e := os.Stat(a.root + "/secrets/" + a.cfg.SecretFile)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("secret permissions")
	}
	for _, path := range []string{"api/backup", "api/status"} {
		w := call(a, path, nil, sid, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), dns) {
			t.Fatal("secret in response")
		}
	}
	backup := Backup{Site: a.cfg.Site, Hours: 16}
	backup.Site.Title = "restored"
	if call(a, "api/restore", backup, sid, csrf).Code != 200 || a.cfg.Site.Title != "restored" || a.keys.Cloudflare != dns || a.cfg.Hours != 16 {
		t.Fatal("restore")
	}
	for range 900 {
		a.event(strings.Repeat("x", 80))
	}
	if _, e := os.Stat(a.root + "/logs/events.log.1"); e != nil || len(a.logs()) != 100 {
		t.Fatal("rotation")
	}
}
