package app

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
	legolog "github.com/go-acme/lego/v4/log"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/providers/http/webroot"
	"github.com/go-acme/lego/v4/registration"
)

func init() { legolog.Logger = log.New(io.Discard, "", 0) }

type account struct {
	Email        string
	Registration *registration.Resource
	key          *ecdsa.PrivateKey
}

func (u account) GetEmail() string                        { return u.Email }
func (u account) GetRegistration() *registration.Resource { return u.Registration }
func (u account) GetPrivateKey() crypto.PrivateKey        { return u.key }

func (a *App) client(c Cert) (*lego.Client, error) {
	ca := "production"
	if c.Staging {
		ca = "staging"
	}
	base := filepath.Join(a.root, "acme", ca)
	u := &account{Email: c.Email}
	b, err := os.ReadFile(base + ".key")
	if errors.Is(err, os.ErrNotExist) {
		u.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		b, err = x509.MarshalECPrivateKey(u.key)
		if err == nil {
			err = atomic(base+".key", b)
		}
	} else if err == nil {
		u.key, err = x509.ParseECPrivateKey(b)
	}
	if err != nil {
		return nil, err
	}
	b, err = os.ReadFile(base + ".json")
	if err == nil {
		if err = json.Unmarshal(b, u); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	cfg := lego.NewConfig(u)
	if c.Staging {
		cfg.CADirURL = lego.LEDirectoryStaging
	}
	cfg.Certificate.KeyType = certcrypto.EC256
	cl, err := lego.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	if u.Registration == nil {
		u.Registration, err = cl.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return nil, err
		}
		if err = saveJSON(base+".json", u); err != nil {
			return nil, err
		}
	}
	return cl, nil
}

func (a *App) obtain(c Cert, token string, old *x509.Certificate) ([]byte, []byte, error) {
	cl, err := a.client(c)
	if err != nil {
		return nil, nil, err
	}
	if c.Method == "dns-01" {
		p, e := cloudflare.NewDNSProviderConfig(&cloudflare.Config{AuthToken: token, ZoneToken: token, TTL: 120, PropagationTimeout: 3 * time.Minute, PollingInterval: 5 * time.Second, HTTPClient: &http.Client{Timeout: 25 * time.Second}})
		if e != nil {
			return nil, nil, e
		}
		err = cl.Challenge.SetDNS01Provider(p)
	} else {
		p, e := webroot.NewHTTPProvider(a.root + "/acme/http")
		if e != nil {
			return nil, nil, e
		}
		err = cl.Challenge.SetHTTP01Provider(p)
	}
	if err != nil {
		return nil, nil, err
	}
	req := certificate.ObtainRequest{Domains: c.Names, Bundle: true}
	if old != nil {
		req.ReplacesCertID, _ = certificate.MakeARICertID(old)
	}
	res, err := cl.Certificate.Obtain(req)
	if err != nil {
		return nil, nil, err
	}
	return res.Certificate, res.PrivateKey, nil
}

func (a *App) leaf(c Cert) *x509.Certificate {
	b, _ := os.ReadFile(a.path(c) + "/cert.pem")
	block, _ := pem.Decode(b)
	if block == nil {
		return nil
	}
	x, _ := x509.ParseCertificate(block.Bytes)
	return x
}

func (a *App) due(c *Cert, now time.Time, next time.Time) time.Time {
	fallback := c.End.Add(-c.End.Sub(c.Start) / 3)
	if now.Before(c.PollAfter) && !c.RenewAt.IsZero() {
		return c.RenewAt
	}
	c.PollAfter = next
	cl, e := a.client(*c)
	if e != nil {
		return fallback
	}
	info, e := cl.Certificate.GetRenewalInfo(certificate.RenewalInfoRequest{Cert: a.leaf(*c)})
	if e != nil || info.SuggestedWindow.Start.After(c.End) {
		return fallback
	}
	if info.RetryAfter > 0 {
		c.PollAfter = now.Add(info.RetryAfter)
	}
	if t := info.ShouldRenewAt(now, c.End.Sub(now)); t != nil {
		return *t
	}
	return fallback
}
