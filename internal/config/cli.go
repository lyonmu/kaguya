package config

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

type Cli struct {
	Version      bool           `name:"version" short:"v" long:"version" help:"Print version information and exit" default:"false"`
	Debug        bool           `name:"debug" short:"d" long:"debug" help:"Enable debug mode" default:"false"`
	MachineID    int            `name:"machine-id" short:"m" long:"machine-id" help:"Machine ID for the application" default:"1"`
	SecretKey    string         `name:"secret-key" long:"secret-key" env:"KAGUYA_SECRET_KEY" help:"Key material for encrypting stored provider API keys: 32 bytes as hex or base64; defaults to a key derived from the SQLCipher database key"`
	RouterPrefix string         `name:"router-prefix" short:"r" long:"router-prefix" help:"Router prefix for the application" default:"/kaguya/api"`
	DB           DatabaseConfig `embed:"" prefix:"db." mapstructure:"db" json:"db" yaml:"db"`
	LogInfo      LogConfig      `embed:"" prefix:"log." mapstructure:"log" json:"log" yaml:"log"`
}

func (c *Cli) Validate() error {
	return ValidateDesktopRouterPrefix(c.RouterPrefix)
}

// desktopReservedPaths 是原生通道与静态资源占用的顶层路径。
var desktopReservedPaths = []string{"/wails", "/__desktop", "/assets", "/kaguya-favicon.webp"}

var desktopPrefixPattern = regexp.MustCompile(`^/[A-Za-z0-9._~/-]+$`)

// ValidateDesktopRouterPrefix 在解析参数和创建窗口时统一检查原生路由前缀。
func ValidateDesktopRouterPrefix(prefix string) error {
	if !desktopPrefixPattern.MatchString(prefix) || strings.Contains(prefix, "..") {
		return fmt.Errorf("--router-prefix requires an absolute ASCII path with only letters, digits, ._~- and no consecutive dots")
	}
	if prefix == "/" || path.Clean(prefix) != prefix {
		return fmt.Errorf("--router-prefix must be a clean path below the root in desktop mode")
	}
	for _, reserved := range desktopReservedPaths {
		if prefix == reserved || strings.HasPrefix(prefix, reserved+"/") || strings.HasPrefix(reserved, prefix+"/") {
			return fmt.Errorf("--router-prefix conflicts with the reserved desktop path %s", reserved)
		}
	}
	return nil
}
