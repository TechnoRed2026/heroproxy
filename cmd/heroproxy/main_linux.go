// On Linux HeroProxy runs as a root service with its interface in the browser.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"heroproxy/internal/app"
	"heroproxy/internal/discover"
	"heroproxy/internal/engine"
	"heroproxy/internal/linux"
	"heroproxy/internal/profile"
	"heroproxy/internal/ui"
	"heroproxy/internal/update"
)

const unit = "/etc/systemd/system/heroproxy.service"

type platform struct {
	cap  *linux.Capture
	demo atomic.Bool // pretend to capture, for the -demo preview
	sim  bool
	save func() // writes the usage history
}

func (p *platform) Start() error {
	if p.sim {
		p.demo.Store(true)
		return nil
	}
	return p.cap.Start()
}
func (p *platform) Stop() {
	p.demo.Store(false)
	p.cap.Stop()
}
func (p *platform) Running() bool { return p.demo.Load() || p.cap.Running() }
func (p *platform) Autostart() bool {
	return exec.Command("systemctl", "is-enabled", "--quiet", "heroproxy").Run() == nil
}
func (p *platform) SetAutostart(on bool) error {
	if !on {
		return exec.Command("systemctl", "disable", "heroproxy").Run()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	text := "[Unit]\nDescription=HeroProxy\nAfter=network.target\n\n[Service]\nExecStart=\"" + exe + "\"\nRestart=on-failure\n\n[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile(unit, []byte(text), 0o644); err != nil {
		return err
	}
	if out, err := exec.Command("systemctl", "enable", "heroproxy").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
func (p *platform) RunningApps() []string             { return linux.RunningApps() }
func (p *platform) Listeners() []discover.Listener    { return linux.Listeners() }
func (p *platform) Icon(path string) ([]byte, string) { return linux.Icon(path) }
func (p *platform) Update(sha string, progress func(string)) error {
	if p.sim {
		return errors.New("updating is off in the preview")
	}
	return update.Linux(sha, progress)
}

// Restart replaces this process with the new program. The listener and the
// firewall rules are released first.
func (p *platform) Restart() error {
	exe := "/usr/local/bin/heroproxy"
	if _, err := os.Stat(exe); err != nil {
		return err
	}
	p.Stop()
	args := append([]string{exe}, os.Args[1:len(os.Args)-flag.NArg()]...) // without re-importing
	return syscall.Exec(exe, args, os.Environ())
}
func (p *platform) Open(string) error       { return errors.New("not available in the web interface") }
func (p *platform) Keys() profile.Protector { return nil }
func (p *platform) Visible() bool           { return true }
func (p *platform) FileDialog(bool, string, string, string) (string, error) {
	return "", errors.New("not available in the web interface")
}
func (p *platform) Window(action string, _ bool) {
	if action == "exit" {
		time.AfterFunc(300*time.Millisecond, func() {
			p.Stop()
			p.save()
			os.Exit(0)
		})
	}
}

// demo feeds the real engine and relay with in-memory connections.
func demo(e *engine.Engine) {
	apps := []string{`C:\Program Files\Microsoft VS Code\code.exe`, `C:\Edge\msedgewebview2.exe`, `C:\Chrome\chrome.exe`, `C:\Windows\ImmersiveControlPanel\systemsettings.exe`, `C:\Telegram\Telegram.exe`}
	hosts := []string{"main.vscode-cdn.net", "api.github.com", "www.youtube.com", "update.microsoft.com", "web.telegram.org", "example.org"}
	for i := 0; ; i++ {
		a := mrand.IntN(len(apps))
		ip := netip.AddrFrom4([4]byte{143, 204, byte(mrand.IntN(200)), byte(i%250 + 1)})
		e.Learn(hosts[i%len(hosts)], []netip.Addr{ip})
		v, c := e.Decide(engine.Process{PID: 4000 + a*1337, Path: apps[a]}, ip, 443)
		if v == engine.Relay {
			appSide, relaySide := net.Pipe()
			dial := func(context.Context, string) (net.Conn, error) {
				near, far := net.Pipe()
				go fakeServer(far)
				return near, nil
			}
			go e.Serve(relaySide, c, nil, dial)
			go func() {
				go io.Copy(io.Discard, appSide)
				for range 3 + mrand.IntN(25) {
					appSide.Write(make([]byte, 300+mrand.IntN(3000)))
					time.Sleep(500 * time.Millisecond)
				}
				appSide.Close()
			}()
		}
		time.Sleep(700 * time.Millisecond)
	}
}

// fakeServer plays a SOCKS5 proxy that then streams data back.
func fakeServer(c net.Conn) {
	defer c.Close()
	b := make([]byte, 4096)
	if _, err := c.Read(b); err != nil {
		return
	}
	c.Write([]byte{5, 0})
	if _, err := c.Read(b); err != nil {
		return
	}
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	for {
		if _, err := c.Read(b); err != nil {
			return
		}
		if _, err := c.Write(make([]byte, 1000+mrand.IntN(60000))); err != nil {
			return
		}
	}
}

// token returns the secret that the browser must present. Without it any local
// user or web page could reconfigure a program that runs as root.
func token(dir string) (string, error) {
	path := filepath.Join(dir, "token")
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return string(b), nil
	}
	raw := make([]byte, 24)
	rand.Read(raw)
	t := hex.EncodeToString(raw)
	return t, os.WriteFile(path, []byte(t), 0o600)
}

func main() {
	addr := flag.String("listen", "127.0.0.1:8765", "web interface address (loopback)")
	dir := flag.String("dir", "", "data directory")
	withDemo := flag.Bool("demo", false, "preview with sample traffic, captures nothing")
	cleanup := flag.Bool("cleanup", false, "remove leftover firewall rules and exit")
	showURL := flag.Bool("url", false, "print the address of the running interface and exit")
	flag.Parse()
	if *cleanup {
		if err := linux.Cleanup(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if host, _, err := net.SplitHostPort(*addr); err != nil || (host != "127.0.0.1" && host != "::1" && host != "localhost") {
		log.Fatal("-listen must be a loopback address")
	}
	if *dir == "" {
		switch {
		case *withDemo:
			*dir, _ = os.MkdirTemp("", "heroproxy")
		case os.Geteuid() == 0:
			*dir = "/var/lib/heroproxy"
		default:
			cfg, err := os.UserConfigDir()
			if err != nil {
				log.Fatal(err)
			}
			*dir = filepath.Join(cfg, "heroproxy")
		}
	}
	if *showURL {
		b, err := os.ReadFile(filepath.Join(*dir, "token"))
		if err != nil {
			log.Fatal("cannot read the token (use sudo, and start HeroProxy once first): ", err)
		}
		fmt.Printf("http://%s/#%s\n", *addr, b)
		return
	}
	// Claim the port first, so a second copy never touches the firewall.
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal("is HeroProxy already running? ", err)
	}
	p := &platform{sim: *withDemo}
	a, err := app.New(*dir, p)
	if err != nil {
		log.Fatal(err)
	}
	p.cap = linux.New(a.Eng)
	p.save = a.Close
	secret, err := token(*dir)
	if err != nil {
		log.Fatal(err)
	}
	if fs := flag.Args(); len(fs) > 0 {
		if _, err := a.Import(fs[0], ""); err != nil {
			log.Fatal(err)
		}
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-signals
		p.Stop()
		a.Close()
		os.Exit(0)
	}()
	a.Boot()
	if *withDemo {
		pr := profile.New()
		pr.Proxies = []*profile.Proxy{{ID: 100, Type: "SOCKS5", Address: "127.0.0.1", Port: 10808, Label: "Local Xray"}}
		pr.Rules = append([]*profile.Rule{pr.Rules[0],
			{Enabled: true, Name: "Browsers", Apps: "chrome.exe; msedge*.exe", Action: "Proxy", Ref: 100},
			{Enabled: true, Name: "Dev tools", Apps: "code.exe; git*.exe", Action: "Proxy", Ref: 100},
			{Enabled: true, Name: "Telegram", Apps: "telegram.exe", Action: "Proxy", Ref: 100}}, pr.Rules[1])
		body, _ := json.Marshal(map[string]any{"profile": pr})
		a.Call("saveProfile", body)
		go demo(a.Eng)
	}
	mux := http.NewServeMux()
	local := func(r *http.Request) bool { // blocks DNS rebinding
		return r.Host == *addr || r.Host == strings.Replace(*addr, "127.0.0.1", "localhost", 1)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !local(r) {
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Frame-Options", "DENY")
		io.WriteString(w, ui.Page())
	})
	mux.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
		if !local(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-HeroProxy")), []byte(secret)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		res, err := a.Call(r.URL.Query().Get("m"), body)
		out := map[string]any{"data": res}
		if err != nil {
			out = map[string]any{"error": err.Error()}
		}
		json.NewEncoder(w).Encode(out)
	})
	fmt.Printf("\nHeroProxy is running. Open this address in your browser:\n\n    http://%s/#%s\n\nPress Ctrl+C to stop.\n", *addr, secret)
	log.Fatal(http.Serve(listener, mux))
}
