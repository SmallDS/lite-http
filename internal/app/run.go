package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const control = "/tmp/lite-control.sock"

func Recover() error {
	c, e := net.DialTimeout("unix", control, time.Second)
	if e != nil {
		return e
	}
	defer c.Close()
	_, e = io.Copy(os.Stdout, c)
	return e
}
func (a *App) recovery(l net.Listener) {
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		a.mu.Lock()
		t := a.resetToken()
		a.mu.Unlock()
		fmt.Fprintln(c, t)
		c.Close()
	}
}

func gateway() string {
	b, _ := os.ReadFile("/proc/net/route")
	for _, row := range strings.Split(string(b), "\n") {
		f := strings.Fields(row)
		if len(f) > 2 && f[1] == "00000000" {
			v, e := strconv.ParseUint(f[2], 16, 32)
			if e == nil {
				return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)).String()
			}
		}
	}
	return ""
}
func listen(path string) (net.Listener, error) {
	os.Remove(path)
	return net.Listen("unix", path)
}
func (a *App) prepare(config string) (string, error) {
	id := random()
	file := a.root + "/nginx/nginx.conf"
	if e := atomic(file, []byte(strings.Replace(config, "GENERATION", id, 1))); e != nil {
		return "", e
	}
	return id, exec.Command("nginx", "-t", "-c", file).Run()
}
func probe(id string) error {
	t := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("unix", "/tmp/lite-probe.sock")
	}, DisableKeepAlives: true}
	c := http.Client{Transport: t, Timeout: 250 * time.Millisecond}
	for i := 0; i < 60; i++ {
		res, e := c.Get("http://local/")
		if e == nil {
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(b) == id {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("Nginx 未就绪")
}
func Run() error { return serve(nil) }

func serve(initTest func(*App)) error {
	syscall.Umask(0077)
	if os.Getuid() == 0 {
		if err := os.MkdirAll("/data", 0700); err != nil {
			return err
		}
		if err := os.Chown("/data", 101, 101); err != nil {
			return err
		}
		if err := syscall.Setgroups([]int{}); err != nil {
			return err
		}
		if err := syscall.Setgid(101); err != nil {
			return err
		}
		if err := syscall.Setuid(101); err != nil {
			return err
		}
	}
	a, e := New("/data", os.Stdout)
	if e != nil {
		return e
	}
	a.gateway = gateway()
	if initTest != nil {
		initTest(a)
	}
	l, e := listen("/tmp/lite-app.sock")
	if e != nil {
		return e
	}
	defer l.Close()
	ctl, e := listen(control)
	if e != nil {
		return e
	}
	defer ctl.Close()
	id, e := a.prepare(a.nginx(a.cfg))
	if e != nil {
		return e
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	cmd := exec.Command("nginx", "-c", a.root+"/nginx/nginx.conf", "-g", "daemon off;")
	if e = cmd.Start(); e != nil {
		return e
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	if e = probe(id); e != nil {
		cmd.Process.Kill()
		<-ended
		return e
	}
	a.running = true
	a.reload = func(config string) error {
		id, e := a.prepare(config)
		if e != nil {
			return e
		}
		if e = cmd.Process.Signal(syscall.SIGHUP); e != nil {
			return e
		}
		return probe(id)
	}
	a.event("Nginx 已启动")
	srv := http.Server{Handler: a, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 45 * time.Second, IdleTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(l) }()
	go a.recovery(ctl)
	go a.schedule()
	select {
	case <-signals:
	case <-ended:
		return errors.New("Nginx 意外退出")
	case e = <-stopped:
	}
	cmd.Process.Signal(syscall.SIGQUIT)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	select {
	case <-ended:
	case <-ctx.Done():
		cmd.Process.Kill()
		<-ended
	}
	return e
}
