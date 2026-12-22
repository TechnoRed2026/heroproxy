package linux

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func dataDirs() []string {
	dirs := []string{"/usr/share", "/usr/local/share", "/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop"}
	// The service runs as root, so look at what desktop users installed too.
	homes, _ := filepath.Glob("/home/*")
	for _, h := range append(homes, "/root") {
		dirs = append(dirs, h+"/.local/share", h+"/.local/share/flatpak/exports/share")
	}
	if v := os.Getenv("XDG_DATA_DIRS"); v != "" {
		dirs = append(dirs, filepath.SplitList(v)...)
	}
	return dirs
}

var icons struct {
	sync.Mutex
	at     time.Time
	byName map[string]string // program name to the Icon= value
}

// desktopIndex maps program names to icons using the installed desktop entries.
func desktopIndex() map[string]string {
	out := map[string]string{}
	weak := map[string]string{}
	for _, dir := range dataDirs() {
		files, _ := filepath.Glob(dir + "/applications/*.desktop")
		for _, f := range files {
			fh, err := os.Open(f)
			if err != nil {
				continue
			}
			var icon, exec, class string
			main := false
			for s := bufio.NewScanner(fh); s.Scan(); {
				line := s.Text()
				if strings.HasPrefix(line, "[") {
					main = line == "[Desktop Entry]"
					continue
				}
				k, v, _ := strings.Cut(line, "=")
				switch {
				case !main:
				case k == "Icon":
					icon = v
				case k == "Exec":
					exec = v
				case k == "StartupWMClass":
					class = v
				}
			}
			fh.Close()
			if icon == "" {
				continue
			}
			words := strings.Fields(exec)
			for len(words) > 0 && (filepath.Base(words[0]) == "env" || strings.Contains(words[0], "=")) {
				words = words[1:]
			}
			if len(words) > 0 {
				n := strings.ToLower(filepath.Base(strings.Trim(words[0], `"`)))
				if _, ok := out[n]; !ok {
					out[n] = icon
				}
			}
			id := strings.ToLower(strings.TrimSuffix(filepath.Base(f), ".desktop"))
			weak[id] = icon
			weak[id[strings.LastIndexByte(id, '.')+1:]] = icon
			if class != "" {
				weak[strings.ToLower(class)] = icon
			}
		}
	}
	for n, i := range weak {
		if _, ok := out[n]; !ok {
			out[n] = i
		}
	}
	return out
}

func iconFile(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	for _, size := range []string{"48x48", "64x64", "scalable", "96x96", "128x128", "256x256", "32x32"} {
		for _, dir := range dataDirs() {
			for _, ext := range []string{".png", ".svg"} {
				p := dir + "/icons/hicolor/" + size + "/apps/" + name + ext
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	for _, p := range []string{"/usr/share/pixmaps/" + name + ".png", "/usr/share/pixmaps/" + name + ".svg", "/usr/share/pixmaps/" + name} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Icon returns the image and its MIME type for a program, or nil.
func Icon(path string) ([]byte, string) {
	icons.Lock()
	if icons.byName == nil || time.Since(icons.at) > 5*time.Minute {
		icons.byName, icons.at = desktopIndex(), time.Now()
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(path, `\`, "/")))
	name := icons.byName[base]
	if name == "" {
		// firefox-esr, chromium-browser, python3.12 and the like
		short, _, _ := strings.Cut(base, "-")
		name = icons.byName[strings.TrimSuffix(short, "-bin")]
	}
	icons.Unlock()
	if name == "" {
		name = base
	}
	file := iconFile(name)
	mime := map[string]string{".png": "image/png", ".svg": "image/svg+xml"}[strings.ToLower(filepath.Ext(file))]
	if mime == "" {
		return nil, ""
	}
	if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() || st.Size() > 512<<10 {
		return nil, ""
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, ""
	}
	return b, mime
}
