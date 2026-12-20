package sheidan

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/cybtachyon/sheidan/sdk"
	"github.com/gin-gonic/gin"
	"net/http/pprof"
)

// healthHandler answers GET /healthz: 200 with no dependency
// checks, so a load balancer can distinguish "process up" from
// downstream readiness, which is not probed here.
func healthHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// debugSobekHandler serves the sdk.Profiler snapshot as JSON for
// /debug/sobek. It is only registered when debug is enabled.
func debugSobekHandler(profiler *sdk.Profiler) gin.HandlerFunc {
	return func(c *gin.Context) {
		var snapshot []sdk.Stats
		if profiler != nil {
			snapshot = profiler.Snapshot()
		}
		if snapshot == nil {
			snapshot = []sdk.Stats{}
		}
		c.JSON(http.StatusOK, snapshot)
	}
}

// knownPprofProfile reports whether name is one of the profiles
// net/http/pprof serves.
func knownPprofProfile(name string) bool {
	switch name {
	case "allocs", "block", "cmdline", "goroutine", "heap", "mutex",
		"profile", "threadcreate", "trace", "symbol":
		return true
	}
	return false
}

// debugTokenGate requires "Authorization: Bearer <token>" when
// token is non-empty; an empty token disables the gate. Comparison
// is constant-time.
func debugTokenGate(token string) gin.HandlerFunc {
	if token == "" {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		got := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	}
}

// registerDebugRoutes mounts /debug/pprof/* and /debug/sobek only
// when enabled. When disabled the routes are never registered, so
// they answer Gin's default 404 — matching the draft convention.
func registerDebugRoutes(engine *gin.Engine, enabled bool, token string, profiler *sdk.Profiler) {
	if !enabled {
		return
	}
	guard := debugTokenGate(token)
	// One wildcard route serves the index and every profile; a
	// bare "/debug/pprof" is redirected by Gin to "/debug/pprof/".
	engine.GET("/debug/pprof/*path", guard, func(c *gin.Context) {
		name := strings.TrimPrefix(c.Param("path"), "/")
		if name == "" {
			pprof.Index(c.Writer, c.Request)
			return
		}
		// Handler returns a non-nil HandlerFunc even for unknown
		// names (it answers 404 itself); distinguish a real
		// profile by checking the name against the known set.
		if !knownPprofProfile(name) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		pprof.Handler(name).ServeHTTP(c.Writer, c.Request)
	})
	engine.GET("/debug/sobek", guard, debugSobekHandler(profiler))
}
