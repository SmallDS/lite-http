package app

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Site struct {
	Domain, Template, Title, Content, Certificate, Directory string
}
type Secrets struct{ ClientSecret, Cloudflare string }
type Config struct {
	Site                           Site
	Admin                          int64
	ClientID, Callback, SecretFile string
	Hours                          int
	Certs                          map[string]Cert
	Next                           time.Time
	Last                           string
}
type session struct {
	Origin, CSRF string
	Until        time.Time
}
type flow struct {
	ClientID, Secret, Callback, Verifier, Binding string
	Setup                                         bool
	Until                                         time.Time
}
type App struct {
	mu                 sync.Mutex
	root, gateway      string
	cfg                Config
	keys               Secrets
	sessions           map[string]session
	flows              map[string]flow
	token              string
	expires            time.Time
	window             time.Time
	attempts           int
	oauthBase, userURL string
	clientHTTP         *http.Client
	reload             func(string) error
	running            bool
	busy               string
	issueFunc          issuer
}

func random() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func atomic(file string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}
func saveJSON(file string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return atomic(file, b)
}
func readJSON(file string, v any) error {
	b, e := os.ReadFile(file)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func (a *App) save(c Config, s Secrets) error {
	old := a.cfg.SecretFile
	if s != a.keys {
		c.SecretFile = random()
		if err := saveJSON(a.root+"/secrets/"+c.SecretFile, s); err != nil {
			return err
		}
	}
	if err := saveJSON(a.root+"/config/state.json", c); err != nil {
		if c.SecretFile != old {
			os.Remove(a.root + "/secrets/" + c.SecretFile)
		}
		return err
	}
	a.cfg, a.keys = c, s
	if old != "" && old != c.SecretFile {
		os.Remove(a.root + "/secrets/" + old)
	}
	return nil
}

func (a *App) event(msg string) {
	file := a.root + "/logs/events.log"
	if st, e := os.Stat(file); e == nil && st.Size() >= 65536 {
		os.Rename(file, file+".1")
	}
	f, e := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, time.Now().UTC().Format(time.RFC3339), msg)
}
func (a *App) logs() []string {
	b, _ := os.ReadFile(a.root + "/logs/events.log")
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return lines[max(0, len(lines)-100):]
}
func New(root string, out io.Writer) (*App, error) {
	a := &App{root: root, sessions: map[string]session{}, flows: map[string]flow{}, oauthBase: "https://github.com/login/oauth", userURL: "https://api.github.com/user", clientHTTP: &http.Client{Timeout: 15 * time.Second}}
	a.issueFunc = a.obtain
	for _, name := range []string{"config", "secrets", "acme", "acme/http", "certs", "www", "nginx", "logs"} {
		path := root + "/" + name
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() {
			return nil, errors.New("数据目录无效")
		}
		if err = os.Chmod(path, 0700); err != nil {
			return nil, err
		}
	}
	if err := readJSON(root+"/config/state.json", &a.cfg); errors.Is(err, os.ErrNotExist) {
		c := Config{Hours: 12, Certs: map[string]Cert{}, Next: nextCheck(), Site: Site{Title: "你好，世界。", Content: "欢迎来到我的网站。", Template: "day"}}
		if err = a.render(&c.Site, nil); err != nil {
			return nil, err
		}
		if err = a.save(c, Secrets{}); err != nil {
			return nil, err
		}
		fmt.Fprintln(out, "Lite HTTP 初始化令牌（15 分钟有效）", a.resetToken())
	} else if err != nil {
		return nil, err
	}
	if a.cfg.SecretFile != "" {
		if err := readJSON(root+"/secrets/"+a.cfg.SecretFile, &a.keys); err != nil {
			return nil, err
		}
	}
	for _, c := range a.cfg.Certs {
		if err := a.link(c); err != nil {
			return nil, err
		}
	}
	return a, nil
}
func (a *App) resetToken() string {
	a.token = random()
	a.expires = time.Now().Add(15 * time.Minute)
	clear(a.flows)
	return a.token
}
