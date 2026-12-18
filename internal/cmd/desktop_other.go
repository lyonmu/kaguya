//go:build !darwin && (!linux || android || !cgo)

package cmd

import "fmt"

// runDesktop 在未构建原生宿主的平台上明确报错。
func runDesktop() error {
	return fmt.Errorf("Kaguya Desktop is unavailable on this platform or build")
}
