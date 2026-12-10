//go:build desktop

package main

// desktopBuild marks the windowless (GUI subsystem) build produced with
// `-tags desktop -ldflags "-H windowsgui"`. It opens the browser and shows
// native error dialogs instead of console output.
const desktopBuild = true
