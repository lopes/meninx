package web

import "embed"

//go:embed templates/*.html site_templates/*.html static/* static/vendor/mermaid/* static/vendor/katex/* static/vendor/katex/fonts/*
var FS embed.FS
