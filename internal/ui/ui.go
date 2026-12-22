// Package ui embeds the interface as a single self-contained page.
package ui

import (
	_ "embed"
	"strings"
)

//go:embed index.html
var index string

//go:embed style.css
var css string

//go:embed app.js
var js string

// Page returns the complete HTML document.
func Page() string {
	return strings.NewReplacer("/*CSS*/", css, "/*JS*/", js).Replace(index)
}
