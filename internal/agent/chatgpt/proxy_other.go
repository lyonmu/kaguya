//go:build !darwin || !cgo

package chatgpt

import "net/http"

// Keep the default transport's environment proxy on other platforms.
func configureProxy(*http.Transport) {}
