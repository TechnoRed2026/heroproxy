# Rebuild HeroProxy.exe (needs Go 1.24 or newer).
$env:GOOS = 'windows'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '0'
go build -trimpath -ldflags '-H windowsgui -s -w' -o HeroProxy.exe ./cmd/heroproxy
