//go:build !desktop

package main

// desktopBuild is false for console builds (`go run`, `go build`), which keep
// stderr logging and never pop up dialogs.
const desktopBuild = false
