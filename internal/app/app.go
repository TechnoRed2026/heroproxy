// Package app connects the user interface to the engine and the platform.
package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"heroproxy/internal/discover"
	"heroproxy/internal/engine"
	"heroproxy/internal/profile"
	"heroproxy/internal/proxy"
	"heroproxy/internal/update"
	"heroproxy/internal/usage"
)

// Version is set at build time.
var Version = "1.0.0"

// Commit is the source revision, set at build time.
var Commit = ""

// Platform is what the operating system provides.
type Platform interface {
	Start() error
	Stop()
	Running() bool
	Autostart() bool
	SetAutostart(bool) error
	FileDialog(save bool, title, filter, name string) (string, error)
	RunningApps() []string
	Open(target string) error
	Window(action string, on bool) // topmost, closeToTray, hide, exit
	Visible() bool
	Keys() profile.Protector
	Icon(path string) (data []byte, mime string)
	Update(sha string, progress func(string)) error
	Restart() error
	Listeners() []discover.Listener // TCP ports other programs listen on
}

// UpdateState is what the interface shows about newer versions.
type UpdateState struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Note      string `json:"note"`
	Available bool   `json:"available"`
	Stage     string `json:"stage"` // progress text while updating
	Error     string `json:"error"`
}

type Settings struct {
	Current     string `json:"current"`
	Theme       string `json:"theme"`
	OnTop       bool   `json:"onTop"`
	CloseToTray bool   `json:"closeToTray"`
	Autostarted bool   `json:"startEngine"`
	Updates     bool   `json:"autoCheck"`
	Verbose     bool   `json:"verbose"`
	LogFile     bool   `json:"logFile"`
	Toolbar     bool   `json:"toolbar"`
	StatusBar   bool   `json:"statusBar"`
	Filters     string `json:"filters"` // the connection list filters, kept by the interface
	Look        string `json:"look"`    // appearance choices, kept by the interface
}

type App struct {
	Eng  *engine.Engine
	Plat Platform

	mu         sync.Mutex
	dir        string
	set        Settings
	master     string
	locked     string // profile waiting for its master password
	rev        int    // bumps when the profile changes
	notice     []string
	auto       bool // cached autostart state
	lastUpdate time.Time
	upd        UpdateState
	updating   bool
	lastCheck  time.Time
	icons      map[string]string // program path to data URL
	history    *usage.Store
}

func New(dir string, p Platform) (*App, error) {
	a := &App{Plat: p, dir: dir, set: Settings{Current: "Default", Theme: "auto", CloseToTray: true, Autostarted: true, Updates: true, Toolbar: true, StatusBar: true}}
	if err := os.MkdirAll(a.profiles(), 0o700); err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		json.Unmarshal(b, &a.set)
	}
	a.icons = map[string]string{}
	a.upd.Current = currentCommit()
	update.Routes = a.routes
	a.Eng = engine.New(profile.New())
	a.Eng.SetVerbose(a.set.Verbose)
	if a.set.LogFile {
		a.Eng.SetLogFile(a.logPath())
	}
	a.Eng.Logf("info", "HeroProxy %s", Version)
	a.openUsage()
	if _, err := os.Stat(a.path(a.set.Current)); errors.Is(err, os.ErrNotExist) {
		if err := a.persist(); err != nil {
			return nil, err
		}
	} else if err := a.load(a.set.Current, ""); err != nil {
		// Leave the file untouched so nothing is overwritten.
		a.locked = a.set.Current
		a.Eng.Logf("error", "Profile %q was not loaded: %v", a.set.Current, err)
	}
	go a.background()
	return a, nil
}

// Settings returns a copy of the interface settings.
func (a *App) Settings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.set
}

// Boot does the slower startup work after the window is up.
func (a *App) Boot() {
	auto := a.Plat.Autostart()
	a.mu.Lock()
	a.auto = auto
	start := a.set.Autostarted && a.locked == ""
	a.mu.Unlock()
	if start {
		if err := a.Plat.Start(); err != nil {
			a.Eng.Logf("error", "Cannot start capture: %v", err)
		}
	}
	if a.Settings().Updates {
		a.check()
	}
}

func (a *App) profiles() string        { return filepath.Join(a.dir, "Profiles") }
func (a *App) path(name string) string { return filepath.Join(a.profiles(), name+".ppx") }
func (a *App) logPath() string         { return filepath.Join(a.dir, "HeroProxy.log") }

func (a *App) keys() profile.Keys { return profile.Keys{User: a.Plat.Keys(), Master: a.master} }

func validName(n string) error {
	if n == "" || len(n) > 100 || strings.ContainsAny(n, `\/:*?"<>|`) || strings.HasPrefix(n, ".") {
		return errors.New("that is not a valid profile name")
	}
	return nil
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (a *App) saveSettings() error {
	b, _ := json.MarshalIndent(a.set, "", "  ")
	return writeFile(filepath.Join(a.dir, "settings.json"), b)
}

// persist writes the active profile; callers hold a.mu (or are in New).
func (a *App) persist() error {
	if a.locked != "" {
		return errors.New("unlock the current profile (or load another) first")
	}
	b, err := profile.Marshal(a.Eng.Profile(), a.keys())
	if err != nil {
		return err
	}
	if err := writeFile(a.path(a.set.Current), b); err != nil {
		return err
	}
	return a.saveSettings()
}

func (a *App) load(name, master string) error {
	if err := validName(name); err != nil {
		return err
	}
	b, err := os.ReadFile(a.path(name))
	if err != nil {
		return err
	}
	if master == "" {
		master = a.master
	}
	p, warn, err := profile.Parse(b, profile.Keys{User: a.Plat.Keys(), Master: master})
	if err != nil {
		return err
	}
	a.master, a.locked, a.set.Current = master, "", name
	a.Eng.SetProfile(p)
	a.rev++
	a.notice = warn
	a.Eng.Logf("info", "Profile %q loaded", name)
	return nil
}

func (a *App) list() []string {
	m, _ := filepath.Glob(filepath.Join(a.profiles(), "*.ppx"))
	out := []string{}
	for _, f := range m {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".ppx"))
	}
	sort.Strings(out)
	return out
}

func (a *App) freeName(base string) string {
	base = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, strings.TrimLeft(base, "."))
	if validName(base) != nil {
		base = "Profile"
	}
	n := base
	for i := 2; ; i++ {
		if _, err := os.Stat(a.path(n)); errors.Is(err, os.ErrNotExist) {
			return n
		}
		n = base + " " + strconv.Itoa(i)
	}
}

type ImportResult struct {
	Name       string   `json:"name,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
	NeedMaster string   `json:"needMaster,omitempty"`
}

// Import copies a Proxifier or HeroProxy profile into the profile folder and
// makes it active.
func (a *App) Import(path, master string) (ImportResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return ImportResult{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil {
		return ImportResult{}, err
	}
	p, warn, err := profile.Parse(b, profile.Keys{User: a.Plat.Keys(), Master: master})
	if errors.Is(err, profile.ErrMaster) {
		return ImportResult{NeedMaster: path}, nil
	}
	if err != nil {
		return ImportResult{}, err
	}
	base := filepath.Base(path)
	name := a.freeName(strings.TrimSuffix(base, filepath.Ext(base)))
	if p.Options.Encryption == profile.EncMaster {
		a.master = master
	}
	a.Eng.SetProfile(p)
	a.set.Current, a.locked = name, ""
	a.rev++
	if err := a.persist(); err != nil {
		return ImportResult{}, err
	}
	a.Eng.Logf("ok", "Imported %q: %d proxies, %d chains, %d rules", name, len(p.Proxies), len(p.Chains), len(p.Rules))
	for _, w := range warn {
		a.Eng.Logf("warn", "%s", w)
	}
	return ImportResult{Name: name, Warnings: warn}, nil
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

func fetch(url string) ([]byte, error) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return nil, errors.New("the address must start with http:// or https://")
	}
	res, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("server answered %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 8<<20))
}

// autoUpdate replaces the rules and servers from the profile's update address,
// keeping the logins stored locally.
func (a *App) autoUpdate() error {
	a.mu.Lock()
	cur, name := a.Eng.Profile(), a.set.Current
	a.lastUpdate = time.Now()
	a.mu.Unlock()
	b, err := fetch(cur.Options.UpdateURL)
	if err != nil {
		return err
	}
	p, _, err := profile.Parse(b, profile.Keys{})
	if err != nil {
		return err
	}
	for _, np := range p.Proxies {
		for _, op := range cur.Proxies {
			if op.Type == np.Type && op.Address == np.Address && op.Port == np.Port && op.Auth {
				np.Auth, np.Username, np.Password = true, op.Username, op.Password
			}
		}
	}
	p.Options.UpdateURL, p.Options.UpdateHours = cur.Options.UpdateURL, cur.Options.UpdateHours
	p.Options.Encryption = cur.Options.Encryption
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.set.Current != name {
		return nil
	}
	a.Eng.SetProfile(p)
	a.rev++
	a.Eng.Logf("ok", "Profile updated from the server")
	return a.persist()
}

func (a *App) background() {
	for range time.Tick(time.Minute) {
		o := a.Eng.Profile().Options
		a.mu.Lock()
		due := o.UpdateURL != "" && o.UpdateHours > 0 && time.Since(a.lastUpdate) >= time.Duration(o.UpdateHours)*time.Hour
		a.mu.Unlock()
		a.mu.Lock()
		look := a.set.Updates && time.Since(a.lastCheck) >= 6*time.Hour
		a.mu.Unlock()
		if look {
			a.check() // failures are silent; the next round tries again
		}
		if due {
			if err := a.autoUpdate(); err != nil {
				a.Eng.Logf("error", "Profile auto update failed: %v", err)
			}
		}
	}
}

// currentCommit falls back to the file the installer writes next to the program.
func currentCommit() string {
	if Commit != "" {
		return Commit
	}
	if exe, err := os.Executable(); err == nil {
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "version.txt")); err == nil {
			if v := strings.TrimSpace(string(b)); update.ValidSHA(v) {
				return v
			}
		}
	}
	return ""
}

func (a *App) check() (string, error) {
	a.mu.Lock()
	a.lastCheck = time.Now()
	a.mu.Unlock()
	sha, note, err := update.Latest()
	if err != nil {
		return "", fmt.Errorf("cannot check for updates: %w", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.upd.Latest, a.upd.Note, a.upd.Error = sha, note, ""
	a.upd.Available = sha != a.upd.Current
	if a.upd.Available {
		return "An update is available.", nil
	}
	return "You have the latest version.", nil
}

// apply downloads, builds and installs the latest version, then restarts.
func (a *App) apply() error {
	a.mu.Lock()
	sha := a.upd.Latest
	if a.updating || !a.upd.Available {
		a.mu.Unlock()
		return nil
	}
	a.updating, a.upd.Error, a.upd.Stage = true, "", "Starting…"
	a.mu.Unlock()
	go func() {
		stage := func(s string) {
			a.mu.Lock()
			a.upd.Stage = s
			a.mu.Unlock()
		}
		err := a.Plat.Update(sha, stage)
		if err == nil {
			stage("Restarting…")
			a.Eng.Logf("ok", "Updated to %.7s, restarting", sha)
			time.Sleep(1500 * time.Millisecond) // let the interface show it
			a.Close()
			err = a.Plat.Restart()
		}
		if err != nil {
			a.Eng.Logf("error", "Update: %v", err)
			a.mu.Lock()
			a.updating, a.upd.Stage, a.upd.Error = false, "", err.Error()
			a.mu.Unlock()
		}
	}()
	return nil
}

// icon returns a program's icon as a data URL, or an empty string.
func (a *App) icon(path string) string {
	a.mu.Lock()
	v, ok := a.icons[path]
	a.mu.Unlock()
	if ok {
		return v
	}
	if b, mime := a.Plat.Icon(path); b != nil {
		v = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
	}
	a.mu.Lock()
	if len(a.icons) > 500 {
		clear(a.icons)
	}
	a.icons[path] = v
	a.mu.Unlock()
	return v
}

type state struct {
	engine.Snapshot
	Running  bool        `json:"running"`
	Current  string      `json:"current"`
	Profiles []string    `json:"profiles"`
	Locked   string      `json:"locked"`
	Rev      int         `json:"rev"`
	Settings Settings    `json:"settings"`
	Auto     bool        `json:"autostart"`
	Notice   []string    `json:"notice"`
	Version  string      `json:"version"`
	Update   UpdateState `json:"update"`
	Hidden   bool        `json:"hidden"`
	OS       string      `json:"os"`
}

type args struct {
	After    int64            `json:"after"`
	Name     string           `json:"name"`
	To       string           `json:"to"`
	Master   string           `json:"master"`
	Path     string           `json:"path"`
	Mode     string           `json:"mode"`
	On       bool             `json:"on"`
	ID       int64            `json:"id"`
	Host     string           `json:"host"`
	Port     int              `json:"port"`
	Proxy    *profile.Proxy   `json:"proxy"`
	Profile  *profile.Profile `json:"profile"`
	Settings *Settings        `json:"settings"`
	Data     string           `json:"data"`
}

const filterPPX = "Proxifier profile (*.ppx)|*.ppx"

// Call handles one request from the interface.
func (a *App) Call(method string, raw []byte) (any, error) {
	var in args
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
	}
	switch method {
	case "state":
		s := state{Snapshot: a.Eng.Snapshot(in.After), Running: a.Plat.Running(), Version: Version, OS: runtime.GOOS, Hidden: !a.Plat.Visible()}
		if s.Hidden {
			s.Conns = []engine.ConnView{}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		s.Update = a.upd
		s.Current, s.Profiles, s.Locked, s.Rev, s.Settings, s.Auto = a.set.Current, a.list(), a.locked, a.rev, a.set, a.auto
		s.Notice, a.notice = a.notice, nil
		return s, nil
	case "getProfile":
		return a.Eng.Profile(), nil
	case "start":
		a.mu.Lock()
		locked := a.locked
		a.mu.Unlock()
		if locked != "" {
			return nil, errors.New("unlock the profile first")
		}
		return nil, a.Plat.Start()
	case "stop":
		a.Plat.Stop()
		return nil, nil
	case "check":
		if in.Proxy == nil {
			return nil, errors.New("no proxy")
		}
		d, info, err := proxy.Check(in.Proxy, in.Host, in.Port)
		if err != nil {
			a.Eng.Logf("error", "Proxy check %s: %v", in.Proxy.Name(), err)
			return nil, err
		}
		msg := fmt.Sprintf("Working: %s in %d ms", info, d.Milliseconds())
		a.Eng.Logf("ok", "Proxy check %s: %s", in.Proxy.Name(), msg)
		return msg, nil
	case "kill":
		a.Eng.Kill(in.ID)
		return nil, nil
	case "clearLog":
		a.Eng.ClearLog()
		return nil, nil
	case "apps":
		return a.Plat.RunningApps(), nil
	case "browseApp":
		p, err := a.Plat.FileDialog(false, "Choose application", "Programs (*.exe)|*.exe", "")
		return filepath.Base(strings.ReplaceAll(p, `\`, "/")), ignoreEmpty(&p, err)
	case "import":
		path := in.Path
		if path == "" {
			var err error
			path, err = a.Plat.FileDialog(false, "Import profile", filterPPX, "")
			if err != nil || path == "" {
				return ImportResult{}, err
			}
		}
		return a.Import(path, in.Master)
	case "export":
		a.mu.Lock()
		name := a.set.Current
		a.mu.Unlock()
		path, err := a.Plat.FileDialog(true, "Export profile", filterPPX, name+".ppx")
		if err != nil || path == "" {
			return "", err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.locked != "" {
			return nil, errors.New("unlock the profile first")
		}
		b, err := profile.Marshal(a.Eng.Profile(), a.keys())
		if err != nil {
			return nil, err
		}
		return path, writeFile(path, b)
	case "importData": // a file chosen in the browser
		tmp, err := os.MkdirTemp("", "heroproxy-import")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		name := filepath.Base(strings.ReplaceAll(in.Name, `\`, "/"))
		if validName(name) != nil {
			name = "Imported.ppx"
		}
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, []byte(in.Data), 0o600); err != nil {
			return nil, err
		}
		r, err := a.Import(path, in.Master)
		if r.NeedMaster != "" {
			r.NeedMaster = in.Name
		}
		return r, err
	case "exportData":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.locked != "" {
			return nil, errors.New("unlock the profile first")
		}
		b, err := profile.Marshal(a.Eng.Profile(), a.keys())
		if err != nil {
			return nil, err
		}
		return map[string]string{"name": a.set.Current + ".ppx", "data": string(b)}, nil
	case "usage":
		return a.usageReport(in.Name), nil
	case "clearUsage":
		a.Eng.DrainUsage()
		return nil, a.history.Clear()
	case "findProxies":
		return a.findProxies(), nil
	case "checkUpdate":
		return a.check()
	case "applyUpdate":
		return nil, a.apply()
	case "icon":
		return a.icon(in.Path), nil
	case "updateProfile":
		return nil, a.autoUpdate()
	case "setAutostart":
		if err := a.Plat.SetAutostart(in.On); err != nil {
			return nil, err
		}
		a.mu.Lock()
		a.auto = in.On
		a.mu.Unlock()
		return nil, nil
	case "openFolder":
		return nil, a.Plat.Open(a.dir)
	case "window":
		a.Plat.Window(in.Mode, in.On)
		return nil, nil
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	switch method {
	case "saveProfile":
		if in.Profile == nil {
			return nil, errors.New("no profile")
		}
		if a.locked != "" {
			return nil, errors.New("unlock the profile first")
		}
		a.Eng.SetProfile(in.Profile)
		a.rev++
		return nil, a.persist()
	case "setEncryption":
		if a.locked != "" {
			return nil, errors.New("unlock the profile first")
		}
		if in.Mode == profile.EncMaster && in.Master == "" {
			return nil, errors.New("type a master password")
		}
		if in.Mode != profile.EncMaster && in.Mode != profile.EncNone && in.Mode != profile.EncUser {
			return nil, errors.New("unknown mode")
		}
		p := *a.Eng.Profile()
		p.Options.Encryption = in.Mode
		a.master = in.Master
		a.Eng.SetProfile(&p)
		a.rev++
		return nil, a.persist()
	case "load":
		if err := a.load(in.Name, in.Master); err != nil {
			return nil, err
		}
		return nil, a.saveSettings()
	case "new":
		if err := validName(in.Name); err != nil {
			return nil, err
		}
		if _, err := os.Stat(a.path(in.Name)); err == nil {
			return nil, errors.New("a profile with that name exists")
		}
		a.Eng.SetProfile(profile.New())
		a.set.Current, a.locked = in.Name, ""
		a.rev++
		return nil, a.persist()
	case "saveAs":
		if err := validName(in.Name); err != nil {
			return nil, err
		}
		if a.locked != "" {
			return nil, errors.New("unlock the profile first")
		}
		a.set.Current = in.Name
		return nil, a.persist()
	case "delete", "rename", "duplicate":
		if err := validName(in.Name); err != nil {
			return nil, err
		}
		if method == "delete" {
			if in.Name == a.set.Current {
				return nil, errors.New("the active profile cannot be deleted")
			}
			return nil, os.Remove(a.path(in.Name))
		}
		if method == "duplicate" {
			b, err := os.ReadFile(a.path(in.Name))
			if err != nil {
				return nil, err
			}
			return nil, writeFile(a.path(a.freeName(in.Name+" copy")), b)
		}
		if err := validName(in.To); err != nil {
			return nil, err
		}
		if _, err := os.Stat(a.path(in.To)); err == nil {
			return nil, errors.New("a profile with that name exists")
		}
		if err := os.Rename(a.path(in.Name), a.path(in.To)); err != nil {
			return nil, err
		}
		if a.set.Current == in.Name {
			a.set.Current = in.To
		}
		return nil, a.saveSettings()
	case "settings":
		if in.Settings == nil {
			return nil, errors.New("no settings")
		}
		s := *in.Settings
		s.Current = a.set.Current
		if s.LogFile != a.set.LogFile {
			path := ""
			if s.LogFile {
				path = a.logPath()
			}
			if err := a.Eng.SetLogFile(path); err != nil {
				return nil, err
			}
		}
		a.set = s
		a.Eng.SetVerbose(s.Verbose)
		a.Plat.Window("topmost", s.OnTop)
		a.Plat.Window("closeToTray", s.CloseToTray)
		return nil, a.saveSettings()
	}
	return nil, errors.New("unknown request " + method)
}

func ignoreEmpty(p *string, err error) error {
	if *p == "" {
		return nil
	}
	return err
}
