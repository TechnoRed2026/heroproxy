# HeroProxy

Per-application proxy manager for Windows 10/11 (64-bit), written in Go. Reads Proxifier `.ppx` profiles.

## Install and update

Run this in PowerShell:

```powershell
irm https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.ps1 | iex
```

The desktop shortcut it creates updates to the latest commit at each launch.

## Manual start

1. Run `setup.cmd` once. It downloads the WinDivert driver from its official GitHub release.
2. Run `HeroProxy.exe` and accept the administrator prompt.
3. **File → Import Profile** and pick your `.ppx`. Proxifier keeps them in `%APPDATA%\Proxifier4\Profiles`
   (you can also use Proxifier's File → Export Profile).
4. Close Proxifier before proxifying. Two redirectors must not run together.

Proxy passwords that Proxifier encrypted cannot be read by another program. Export with password
encryption disabled, or type them again.

## Features

- Proxies: SOCKS4, SOCKS4a, SOCKS5 (with login), HTTPS (CONNECT), HTTP (port 80)
- Chains: simple, redundancy, load balancing
- Rules by application, host (wildcards, ranges, CIDR) and port; Direct / Block / Proxy / Chain
- DNS through proxy (placeholder addresses in 198.18.0.0/15), exclusion list, leak prevention
- UDP bypass, block QUIC, or block all UDP for matched programs
- Connections list, log, traffic graph, statistics, proxy checker
- Profiles (.ppx), auto update, password encryption, autostart, tray

## Limits

- Not yet tested against live traffic on a Windows machine.
- UDP is never sent through a proxy (same as Proxifier for Windows).
- Connections to localhost are never captured.
- With DNS through proxy, UDP and ping to a hostname do not work.
- Browsers using their own encrypted DNS (DoH) bypass the DNS features; turn it off there.
- Hostname rules need HeroProxy to see the DNS lookup (DoH hides it).
- "Try local DNS first" applies to IPv4 lookups.
- x64 only. A Windows service mode is not included.

## Build

`./build.ps1`, or on any OS: `GOOS=windows go build -ldflags "-H windowsgui -s -w" ./cmd/heroproxy`

Interface preview without Windows: `go run ./cmd/heroproxy -demo` then open http://127.0.0.1:8765.

Release checks are off until you build with `-ldflags "-X heroproxy/internal/app.UpdateRepo=owner/repo"`.

WinDivert is © basil00, LGPLv3/GPLv2. Antivirus tools sometimes flag it because it can intercept traffic.

## Update

Download the new zip to Downloads, then run `update.cmd` in your HeroProxy folder.

## Update from source

Needs Git and Go. In the cloned folder, run `update-src.cmd`: it pulls the latest code and rebuilds `HeroProxy.exe`.
Run `setup.cmd` in that folder once so the driver files sit next to the new exe.
