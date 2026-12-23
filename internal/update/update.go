// Package update checks GitHub for newer code and rebuilds the program from it.
package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Repo is where updates come from.
var Repo = "TechnoRed2026/heroproxy"

// Dialer opens a connection to "host:port".
type Dialer func(ctx context.Context, network, address string) (net.Conn, error)

// Routes lists the ways to reach GitHub, best first. The app sets it so that
// updates can go through the configured proxy.
var Routes = func() []Dialer { return []Dialer{(&net.Dialer{}).DialContext} }

// get tries each route until one delivers the whole answer.
func get(url string, limit int64, timeout time.Duration) ([]byte, error) {
	err := errors.New("no route to GitHub")
	for _, dial := range Routes() {
		t := &http.Transport{DialContext: dial, TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true, ForceAttemptHTTP2: true}
		var b []byte
		if b, err = fetch(&http.Client{Transport: t, Timeout: timeout}, url, limit); err == nil {
			return b, nil
		}
	}
	// Last resort: the proxy named in the environment, if any.
	if req, e := http.NewRequest("GET", url, nil); e == nil {
		if env, e := http.ProxyFromEnvironment(req); e == nil && env != nil {
			return fetch(&http.Client{Timeout: timeout}, url, limit)
		}
	}
	return nil, err
}

func fetch(client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HeroProxy")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, limit))
}

// Latest returns the newest commit and the first line of its message.
func Latest() (sha, note string, err error) {
	b, err := get("https://api.github.com/repos/"+Repo+"/commits/main", 4<<20, 15*time.Second)
	if err != nil {
		return "", "", err
	}
	var r struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(b, &r); err != nil || !ValidSHA(r.SHA) {
		return "", "", errors.New("unexpected answer from GitHub")
	}
	note, _, _ = strings.Cut(r.Commit.Message, "\n")
	return r.SHA, note, nil
}

// ValidSHA reports whether s is a full commit hash.
func ValidSHA(s string) bool {
	return len(s) == 40 && strings.Trim(s, "0123456789abcdef") == ""
}

// unpack extracts a GitHub source archive, dropping its top-level folder.
func unpack(data []byte, dir string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		_, name, ok := strings.Cut(f.Name, "/")
		if !ok || name == "" || f.FileInfo().IsDir() {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(path.Clean(name))) {
			return errors.New("unsafe path in the archive")
		}
		out := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(r, 32<<20))
		r.Close()
		if err != nil {
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func findGo() (string, error) {
	if p, err := exec.LookPath("go"); err == nil {
		return p, nil
	}
	for _, p := range []string{filepath.Join(os.Getenv("ProgramFiles"), "Go", "bin", "go.exe"), "/usr/local/go/bin/go"} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("Go was not found; run the install command from the README once")
}

// Fetches a release file; tests replace it.
var download = func(url string) ([]byte, error) { return get(url, 128<<20, 5*time.Minute) }

// release returns a file that was built for commit sha, checked against the
// release's list of hashes. It fails while the build is not published yet.
func release(sha, name string) ([]byte, error) {
	base := "https://github.com/" + Repo + "/releases/download/build-" + sha + "/"
	sums, err := download(base + "SHA256SUMS")
	if err != nil {
		return nil, err
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = f[0]
		}
	}
	if want == "" {
		return nil, errors.New("the release has no " + name)
	}
	data, err := download(base + name)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != want {
		return nil, errors.New(name + " does not match its hash")
	}
	return data, nil
}

// build compiles commit sha on this computer and returns where its source and
// the program are.
func build(sha, work string, progress func(string), prepare func(*exec.Cmd)) (src, built string, err error) {
	gobin, err := findGo()
	if err != nil {
		return "", "", err
	}
	progress("Downloading…")
	data, err := get("https://github.com/"+Repo+"/archive/"+sha+".zip", 64<<20, 3*time.Minute)
	if err != nil {
		return "", "", err
	}
	src = filepath.Join(work, "src")
	if err := unpack(data, src); err != nil {
		return "", "", err
	}

	progress("Building… this can take a minute")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	built = filepath.Join(work, "HeroProxy.exe")
	cmd := exec.CommandContext(ctx, gobin, "build", "-trimpath", "-ldflags", "-H windowsgui -s -w -X heroproxy/internal/app.Commit="+sha, "-o", built, "./cmd/heroproxy")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if prepare != nil {
		prepare(cmd)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("the build failed: %s", tail(string(out)))
	}
	return src, built, nil
}

// Windows gets commit sha, ready-made when it has been published and built here
// otherwise, and puts it in place of the running program. The old program is
// only touched once the new one is complete.
func Windows(sha string, progress func(string), prepare func(*exec.Cmd)) error {
	if !ValidSHA(sha) {
		return errors.New("bad version")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "heroproxy-update")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	progress("Downloading…")
	var src, built string
	if data, err := release(sha, "HeroProxy-windows-x64.zip"); err == nil && runtime.GOARCH == "amd64" {
		src = filepath.Join(work, "release")
		if err := unpack(data, src); err != nil {
			return err
		}
		built = filepath.Join(src, "HeroProxy.exe")
	} else if src, built, err = build(sha, work, progress, prepare); err != nil {
		return err
	}

	progress("Installing…")
	if err := swap(built, exe); err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	for _, name := range []string{"install.ps1", "get-windivert.ps1", "README.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(src, name)); err == nil {
			os.WriteFile(filepath.Join(dir, name), b, 0o644)
		}
	}
	// Tells install.ps1 that this commit is already built.
	os.WriteFile(filepath.Join(dir, "version.txt"), []byte(sha+"\r\n"), 0o644)
	return nil
}

// swap replaces a running program: it can be renamed but not overwritten.
func swap(built, exe string) error {
	b, err := os.ReadFile(built)
	if err != nil {
		return err
	}
	next, old := exe+".new", exe+".old"
	if err := os.WriteFile(next, b, 0o755); err != nil {
		return err
	}
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		os.Remove(next)
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	return nil
}

// Linux runs the installer of commit sha, which downloads the program or builds
// it.
func Linux(sha string, progress func(string)) error {
	if !ValidSHA(sha) {
		return errors.New("bad version")
	}
	progress("Downloading…")
	script, err := get("https://raw.githubusercontent.com/"+Repo+"/"+sha+"/install.sh", 1<<20, time.Minute)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	progress("Installing…")
	cmd := exec.CommandContext(ctx, "bash")
	cmd.Stdin = bytes.NewReader(script)
	cmd.Env = append(os.Environ(), "HEROPROXY_REF="+sha, "HEROPROXY_FROM_APP=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("the update failed: %s", tail(string(out)))
	}
	return nil
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 400 {
		s = "…" + s[len(s)-400:]
	}
	return s
}
