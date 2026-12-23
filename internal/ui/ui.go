// Package ui embeds the interface as a single self-contained page.
package ui

import (
	_ "embed"
	"encoding/base64"
	"strings"
)

//go:embed logo.png
var logo []byte

//go:embed index.html
var index string

//go:embed style.css
var css string

//go:embed app.js
var js string

// Page returns the complete HTML document.
func Page() string {
	src := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logo)
	return strings.NewReplacer("/*CSS*/", css, "/*JS*/", js, "/*LOGO*/", src).Replace(index)
}
