//go:build !darwin || !cgo

package power

import "go.uber.org/zap"

// 其他平台当前没有原生桌面宿主。
func Start(_ *zap.Logger, _ string, _ bool) {}
