package pkg

import (
	"net/http"

	"github.com/gin-gonic/gin"
	dtocode "github.com/lyonmu/kaguya/internal/dto/code"
)

const maxRequestBytes int64 = 1024 * 1024

// LimitDesktopBody 在原生通道和 Gin 使用相同的限制。只豁免精确的全局指令路径更新。
func LimitDesktopBody(w http.ResponseWriter, r *http.Request, apiPrefix string) bool {
	if r.Method == http.MethodPut && r.URL.Path == apiPrefix+"/v1/system/info/agents-paths" {
		return true
	}
	if r.ContentLength > maxRequestBytes {
		dtocode.WriteHTTP(w, http.StatusRequestEntityTooLarge, dtocode.RequestTooLarge)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	return true
}

func desktopRequestSecurity(apiPrefix string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		if !LimitDesktopBody(c.Writer, c.Request, apiPrefix) {
			c.Abort()
			return
		}
		c.Next()
	}
}
