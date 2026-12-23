// HeroProxy is a per-application proxy manager for Windows.
package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"heroproxy/internal/app"
	"heroproxy/internal/discover"
	"heroproxy/internal/profile"
	"heroproxy/internal/ui"
	"heroproxy/internal/update"
	"heroproxy/internal/win"
)

type platform struct {
	cap   *win.Capture
	shell *win.Shell
	w     webview2.WebView
}

func (p *platform) Visible() bool                     { return p.shell.Visible() }
func (p *platform) Start() error                      { return p.cap.Start() }
func (p *platform) Stop()                             { p.cap.Stop() }
func (p *platform) Running() bool                     { return p.cap.Running() }
func (p *platform) Autostart() bool                   { return win.Autostart() }
func (p *platform) SetAutostart(b bool) error         { return win.SetAutostart(b) }
func (p *platform) RunningApps() []string             { return win.RunningApps() }
func (p *platform) Open(t string) error               { return win.OpenURL(t) }
func (p *platform) Keys() profile.Protector           { return win.DPAPI{} }
func (p *platform) Listeners() []discover.Listener    { return win.Listeners() }
func (p *platform) Icon(path string) ([]byte, string) { return win.IconPNG(path), "image/png" }
func (p *platform) Update(sha string, progress func(string)) error {
	return update.Windows(sha, progress, func(c *exec.Cmd) {
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	})
}

// Restart starts the new program, which waits for this one to leave.
func (p *platform) Restart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := exec.Command(exe, "--wait="+itoa(os.Getpid())).Start(); err != nil {
		return err
	}
	p.w.Dispatch(p.shell.Exit)
	return nil
}

// waitFor blocks until the process that is being replaced has ended.
func waitFor(pid int) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	windows.WaitForSingleObject(h, 30000)
	windows.CloseHandle(h)
}

func (p *platform) FileDialog(save bool, title, filter, name string) (string, error) {
	return win.FileDialog(uintptr(p.w.Window()), save, title, filter, name)
}
func (p *platform) Window(action string, on bool) {
	switch action {
	case "topmost":
		p.shell.SetTopmost(on)
	case "closeToTray":
		p.shell.CloseToTray = on
	case "close":
		p.w.Dispatch(func() {
			if p.shell.CloseToTray {
				p.shell.Hide()
			} else {
				p.shell.Exit()
			}
		})
	case "exit":
		p.w.Dispatch(p.shell.Exit)
	}
}

func fatal(msg string) {
	t, _ := windows.UTF16PtrFromString(win.Title)
	m, _ := windows.UTF16PtrFromString(msg)
	windows.MessageBox(0, m, t, windows.MB_ICONERROR)
	os.Exit(1)
}

func main() {
	var file string
	tray := false
	for _, a := range os.Args[1:] {
		switch {
		case strings.HasPrefix(a, "--wait="):
			if pid, err := strconv.Atoi(a[7:]); err == nil {
				waitFor(pid)
			}
		case a == "--tray":
			tray = true
		case strings.EqualFold(filepath.Ext(a), ".ppx"):
			file, _ = filepath.Abs(a)
		}
	}
	if exe, err := os.Executable(); err == nil {
		os.Remove(exe + ".old") // left by the last update
	}
	if win.AlreadyRunning(file) {
		return
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		fatal(err.Error())
	}
	dir := filepath.Join(cfg, "HeroProxy")

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath: filepath.Join(dir, "WebView2"), AutoFocus: true,
		WindowOptions: webview2.WindowOptions{Title: win.Title, Width: 1180, Height: 760, Center: true},
	})
	if w == nil {
		fatal("Microsoft Edge WebView2 Runtime is required.\nInstall it from developer.microsoft.com/microsoft-edge/webview2")
	}
	w.SetSize(820, 560, webview2.HintMin)

	plat := &platform{w: w, shell: win.NewShell(unsafe.Pointer(w.Window()))}
	a, err := app.New(dir, plat)
	if err != nil {
		fatal(err.Error())
	}
	plat.cap = win.NewCapture(a.Eng)
	s := plat.shell
	s.CloseToTray = a.Settings().CloseToTray
	s.Running = plat.cap.Running
	s.OnExit = func() { plat.cap.Stop(); w.Terminate() }
	s.OnToggle = func() {
		m := "start"
		if plat.cap.Running() {
			m = "stop"
		}
		if _, err := a.Call(m, nil); err != nil {
			a.Eng.Logf("error", "%v", err)
		}
	}
	importFile := func(path string) {
		if r, err := a.Import(path, ""); err != nil {
			a.Eng.Logf("error", "Cannot load %s: %v", path, err)
		} else if r.NeedMaster != "" {
			a.Eng.Logf("warn", "%s is protected by a master password; use File → Import Profile", path)
		}
	}
	s.OnFile = importFile
	s.Install()

	w.Bind("hpSend", func(id int, method, body string) {
		go func() {
			res, err := a.Call(method, []byte(body))
			ok := err == nil
			if !ok {
				res = err.Error()
			}
			b, err := json.Marshal(res)
			if err != nil {
				ok, b = false, []byte(`"internal error"`)
			}
			js := "__hpReply(" + itoa(id) + "," + boolText(ok) + "," + string(b) + ")"
			s.Post(func() { w.Eval(js) })
		}()
	})
	// The webview library queues its own acknowledgements with thread messages,
	// which a modal loop can discard; nudge that queue so it cannot pile up.
	go func() {
		for range time.Tick(500 * time.Millisecond) {
			w.Dispatch(func() {})
		}
	}()

	w.SetHtml(ui.Page())
	if a.Settings().OnTop {
		s.SetTopmost(true)
	}
	if tray {
		s.Hide()
	}
	go func() {
		if file != "" {
			importFile(file)
		}
		a.Boot()
	}()
	w.Run()
	plat.cap.Stop()
	a.Close()
	s.Remove()
}
