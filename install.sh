#!/usr/bin/env bash
# HeroProxy installer and updater for Linux. Run it again to update.
#   curl -fsSL https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.sh | sudo bash
set -euo pipefail

main() {
	local repo=https://github.com/TechnoRed2026/heroproxy bin=/usr/local/bin/heroproxy
	[ "$(uname -s)" = Linux ] || { echo "This script is for Linux." >&2; exit 1; }
	[ "$(id -u)" = 0 ] || { echo "Run it as root:  curl ... | sudo bash" >&2; exit 1; }

	if ! command -v nft >/dev/null; then
		echo "Installing nftables..."
		if command -v apt-get >/dev/null; then apt-get update && apt-get install -y nftables
		elif command -v dnf >/dev/null; then dnf install -y nftables
		elif command -v pacman >/dev/null; then pacman -S --noconfirm nftables
		elif command -v zypper >/dev/null; then zypper install -y nftables
		else echo "Install nftables, then run this again." >&2; exit 1; fi
	fi

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT

	local go
	go=$(command -v go || true)
	if [ -z "$go" ] || ! printf '1.24\n%s\n' "$("$go" env GOVERSION | sed 's/^go//')" | sort -V -C; then
		local arch ver file sum
		case "$(uname -m)" in
			x86_64) arch=amd64 ;;
			aarch64) arch=arm64 ;;
			*) echo "Install Go 1.24 or newer, then run this again." >&2; exit 1 ;;
		esac
		ver=$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n1)
		file="$ver.linux-$arch.tar.gz"
		echo "Downloading $ver (used only for this build)..."
		curl -fL --progress-bar -o "$tmp/$file" "https://dl.google.com/go/$file"
		sum=$(curl -fsSL "https://dl.google.com/go/$file.sha256")
		echo "$sum  $tmp/$file" | sha256sum -c --quiet
		tar -xzf "$tmp/$file" -C "$tmp"
		go="$tmp/go/bin/go"
		export GOPATH="$tmp/gopath" GOCACHE="$tmp/gocache" GOFLAGS=-modcacherw
	fi

	echo "Downloading HeroProxy..."
	mkdir "$tmp/src"
	curl -fsSL "$repo/archive/refs/heads/main.tar.gz" | tar -xz -C "$tmp/src" --strip-components=1
	echo "Building..."
	(cd "$tmp/src" && HOME="${HOME:-$tmp}" CGO_ENABLED=0 "$go" build -trimpath -ldflags "-s -w" -o "$tmp/heroproxy" ./cmd/heroproxy)
	install -m 755 "$tmp/heroproxy" "$bin"

	if command -v systemctl >/dev/null && systemctl is-active --quiet heroproxy 2>/dev/null; then
		systemctl restart heroproxy
		echo "Updated and restarted the service. Interface address:  sudo heroproxy -url"
	else
		echo
		echo "Installed. Start it with:          sudo heroproxy"
		echo "Import a Proxifier profile with:   sudo heroproxy /path/to/profile.ppx"
	fi
}

# Everything runs from main so that a cut-off download does nothing.
main "$@"
