//go:build !windows

package main

import "os/exec"

func hideConsole(*exec.Cmd) {}

func platformBrowsers() []string { return nil }

func openDefault(url string) error { return exec.Command("xdg-open", url).Run() }
