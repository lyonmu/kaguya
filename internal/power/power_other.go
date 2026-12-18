//go:build !darwin || !cgo

package power

import "go.uber.org/zap"

const Supported = false

func Start(_ *zap.Logger, _ string, _ bool) {}
