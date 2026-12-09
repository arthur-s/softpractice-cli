//go:build windows

package main

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

func isInteractiveTerminal(input io.Reader) bool {
	file, ok := input.(*os.File)
	if !ok {
		return false
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(file.Fd()), &mode) == nil
}
