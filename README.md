<p align="center"><img src="assets/logo.png" width="140" alt="HeroProxy"></p>

# HeroProxy

[English](README.md) · [فارسی](README.fa.md) · [中文](README.zh.md) · [Русский](README.ru.md)

Per-application proxy manager for **Windows 10/11 (64-bit)** and **Linux**, written in Go. Reads Proxifier `.ppx` profiles.

## Install and update

When a newer version exists, HeroProxy shows an **Update now** button in the sidebar. You can also update with the commands below.

Ready-made downloads for every version are on the [Releases](https://github.com/TechnoRed2026/heroproxy/releases/latest) page. The installers and the updater use them, and build from source only while a new one is still being published. On Windows, unzip `HeroProxy-windows-x64.zip`, run `get-windivert.ps1` once, then `HeroProxy.exe`.

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.ps1 | iex
```

The desktop shortcut it creates updates to the latest commit at each launch.

**Linux** (needs nftables; the script installs it if missing):

```bash
curl -fsSL https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.sh | sudo bash
```

Run the same command again to update.

## Use on Windows

Start HeroProxy, accept the administrator prompt, then **File → Import Profile**.
Proxifier keeps profiles in `%APPDATA%\Proxifier4\Profiles`. Close Proxifier first.

## Use on Linux

```bash
sudo heroproxy
```

Open the address it prints in your browser. It contains a secret token, so do not share it. To import a profile from the terminal:

```bash
sudo heroproxy /path/to/profile.ppx
```

To run at boot, turn on the autostart option in the interface, press Ctrl+C, then:

```bash
sudo systemctl start heroproxy
sudo heroproxy -url
```

Rules match the program's file name, so use `firefox` or `telegram-desktop`, not `firefox.exe`.

Passwords that Proxifier encrypted cannot be read. Export with encryption disabled, or type them again.

## Features

- Proxies: SOCKS4, SOCKS4a, SOCKS5 (with login), HTTPS (CONNECT), HTTP (port 80)
- Chains: simple, redundancy, load balancing
- Rules by application, host (wildcards, ranges, CIDR) and port; Direct / Block / Proxy / Chain
- DNS through proxy, exclusion list
- Connections list, log, traffic graph, statistics, proxy checker

## Leak protection (Profile → Advanced)

| Option | What it does |
| --- | --- |
| WebRTC Leak Protection (on by default) | Drops STUN, which WebRTC uses to find your real address |
| DNS and IP Leak Prevention Mode | Resolves names through the proxy with no local fallback, and blocks UDP to the internet |

**Without leak prevention mode, ordinary UDP (including QUIC) goes out directly with your real address**, unless you choose one of the UDP block options.

On Windows the UDP blocks apply to programs that are not set to Direct. **On Linux they apply to the whole system**, and only while a proxy rule is enabled.

Turn off "secure DNS" (DoH) in your browser, or it bypasses the DNS protection. Video and voice calls may stop working with these protections on.

## Limits

- The Windows version has not yet been tested against live traffic on a Windows machine.
- The Linux version was tested in isolated network namespaces over IPv4. IPv6 is untested.
- Linux does not capture traffic forwarded for containers or virtual machines.
- UDP is never sent through a proxy. Ping (ICMP) is not proxied and uses your real address.
- Connections to localhost are never captured.

## Linux: if the network stays broken

HeroProxy removes its firewall rules when it stops. If they are ever left behind:

```bash
sudo heroproxy -cleanup
```

Uninstall:

```bash
sudo systemctl disable --now heroproxy
sudo rm -f /usr/local/bin/heroproxy /etc/systemd/system/heroproxy.service
sudo rm -rf /var/lib/heroproxy
```

## Build

```bash
./build.ps1                        # Windows
CGO_ENABLED=0 go build ./cmd/heroproxy   # Linux
go run ./cmd/heroproxy -demo       # preview on Linux, captures nothing
```

WinDivert is © basil00, LGPLv3/GPLv2. Antivirus tools sometimes flag it because it can intercept traffic.
