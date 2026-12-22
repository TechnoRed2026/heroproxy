//go:build !windows

// On other systems only an interface preview is available (no capture).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	"heroproxy/internal/app"
	"heroproxy/internal/engine"
	"heroproxy/internal/profile"
	"heroproxy/internal/ui"
)

type preview struct{ on atomic.Bool }

func (p *preview) Start() error            { p.on.Store(true); return nil }
func (p *preview) Stop()                   { p.on.Store(false) }
func (p *preview) Running() bool           { return p.on.Load() }
func (p *preview) Autostart() bool         { return false }
func (p *preview) SetAutostart(bool) error { return nil }
func (p *preview) RunningApps() []string   { return []string{"chrome.exe", "code.exe", "msedge.exe"} }
func (p *preview) Open(string) error       { return nil }
func (p *preview) Window(string, bool)     {}
func (p *preview) Keys() profile.Protector { return nil }
func (p *preview) FileDialog(bool, string, string, string) (string, error) {
	return "", nil
}

// demo feeds the real engine and relay with in-memory connections.
func demo(e *engine.Engine) {
	apps := []string{`C:\Program Files\Microsoft VS Code\code.exe`, `C:\Edge\msedgewebview2.exe`, `C:\Chrome\chrome.exe`, `C:\Windows\ImmersiveControlPanel\systemsettings.exe`, `C:\Telegram\Telegram.exe`}
	hosts := []string{"main.vscode-cdn.net", "api.github.com", "www.youtube.com", "update.microsoft.com", "web.telegram.org", "example.org"}
	for i := 0; ; i++ {
		a := rand.IntN(len(apps))
		ip := netip.AddrFrom4([4]byte{143, 204, byte(rand.IntN(200)), byte(i%250 + 1)})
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
				for range 3 + rand.IntN(25) {
					appSide.Write(make([]byte, 300+rand.IntN(3000)))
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
		if _, err := c.Write(make([]byte, 1000+rand.IntN(60000))); err != nil {
			return
		}
	}
}

func main() {
	addr := flag.String("listen", "127.0.0.1:8765", "preview address")
	dir := flag.String("dir", "", "data directory")
	withDemo := flag.Bool("demo", false, "generate sample traffic")
	flag.Parse()
	if *dir == "" {
		*dir, _ = os.MkdirTemp("", "heroproxy")
	}
	p := &preview{}
	a, err := app.New(*dir, p)
	if err != nil {
		log.Fatal(err)
	}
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
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != *addr {
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		io.WriteString(w, ui.Page())
	})
	http.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != *addr || r.Header.Get("X-HeroProxy") == "" {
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
	log.Println("preview on http://" + *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

func (p *preview) Visible() bool { return true }
