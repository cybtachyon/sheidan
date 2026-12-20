package sheidan

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestIDHeader is the header carrying the per-request identifier.
// An inbound value is propagated unchanged; otherwise one is
// generated and stamped on both the request context and the
// response, so logs, panic records, and clients correlate on the
// same value.
const RequestIDHeader = "X-Request-ID"

// requestIDContextKey is the gin context key RequestID stores the
// identifier under.
const requestIDContextKey = "sheidan.request_id"

// RequestID assigns every request an identifier. It is the
// outermost middleware in the host chain: it runs before recovery
// and logging, so both can attach the identifier to their records.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(RequestIDHeader))
		if id == "" {
			id = newRequestID()
		}
		c.Set(requestIDContextKey, id)
		c.Header(RequestIDHeader, id)
		c.Next()
	}
}

// RequestIDFromContext returns the identifier RequestID stored for
// c, or "" when the middleware did not run.
func RequestIDFromContext(c *gin.Context) string {
	if v, ok := c.Get(requestIDContextKey); ok {
		if id, ok := v.(string); ok {
			return id
		}
	}
	return ""
}

// newRequestID returns 16 random bytes as hex. A crypto/rand failure
// is practically impossible; fall back to a time-derived value so a
// request still gets a unique-ish identifier rather than none.
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return hex.EncodeToString([]byte(time.Now().Format("150405.000000000")))
}

// Recovery recovers from panics in downstream handlers, logs the
// panic exactly once through logger, and answers 500.
//
// Recovery is registered outside the request logger (see New): a
// panic unwinds through the logger's frame, and the logger only
// records after c.Next() returns normally, so the recovered request
// produces one panic record and no ordinary request record. A nil
// logger discards the record but still answers 500.
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("panic recovered",
					"panic", r,
					"stack", string(debug.Stack()),
					"request_id", RequestIDFromContext(c),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
				)
				c.AbortWithStatus(http.StatusInternalServerError)
			}
		}()
		c.Next()
	}
}

// Logger records one structured line per completed request through
// logger. It sits inside Recovery, so a panicking handler unwinds
// past it and produces no request record here — Recovery owns the
// panic record. /healthz and /debug/pprof/* are skipped: they are
// probe and profiler traffic, not application work. A nil logger
// disables logging.
func Logger(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		path := c.Request.URL.Path
		if path == "/healthz" || strings.HasPrefix(path, "/debug/pprof/") || path == "/debug/pprof" {
			return
		}
		status := c.Writer.Status()
		fields := []any{
			"method", c.Request.Method,
			"path", path,
			"status", status,
			"duration", time.Since(start),
			"request_id", RequestIDFromContext(c),
		}
		if status >= http.StatusInternalServerError {
			logger.Error("http request", fields...)
			return
		}
		logger.Info("http request", fields...)
	}
}
