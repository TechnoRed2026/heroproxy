package linux

import (
	"os"
	"testing"
)

func TestIcon(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(dir+"/applications", 0o755)
	os.MkdirAll(dir+"/icons/hicolor/48x48/apps", 0o755)
	os.WriteFile(dir+"/applications/org.example.Demo.desktop", []byte("[Desktop Entry]\nExec=env A=1 /usr/bin/demo-app %U\nIcon=hp-demo\n"), 0o644)
	os.WriteFile(dir+"/icons/hicolor/48x48/apps/hp-demo.png", []byte("png"), 0o644)
	t.Setenv("XDG_DATA_DIRS", dir)
	for _, p := range []string{"/usr/bin/demo-app", "/opt/x/Demo"} {
		if b, mime := Icon(p); string(b) != "png" || mime != "image/png" {
			t.Errorf("Icon(%q) = %q %q", p, b, mime)
		}
	}
	if b, _ := Icon("/usr/bin/no-such-program-here"); b != nil {
		t.Error("found an icon for an unknown program")
	}
}
