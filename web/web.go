// Package web holds the UI's templates and static files, embedded into the
// binary so noticeboard stays one file with nothing else to install.
package web

import "embed"

// Templates holds templates/*.html.
//
//go:embed templates/*.html
var Templates embed.FS

// Static holds static/*, served under /static/.
//
//go:embed static/*
var Static embed.FS
