//go:build !windows

package main

import (
	"net/http"
	"os"
)

func configureController(_ *http.Transport, controller string) string {
	return controller
}

func validNamedPipeController(string) bool {
	return false
}

func replaceStatusFile(from, to string) error {
	return os.Rename(from, to)
}
