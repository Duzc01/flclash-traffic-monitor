package web

import "embed"

// StaticFS embeds all web dashboard and popover frontend assets.
//
//go:embed static/*
var StaticFS embed.FS
