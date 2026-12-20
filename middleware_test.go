package sheidan_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan"
	"github.com/gin-gonic/gin"
)

func bufferLogger(t *testing.T) (*bytes.Buffer, *slog.Logger) {
	t.Helper()
	var buf bytes.Buffer
	return &buf, slog.New(slog.NewTextHandler(&buf, nil))
}

func testEngine(logger *slog.Logger) *gin.Engine {
	engine := gin.New()
	engine.Use(sheidan.RequestID(), sheidan.Recovery(logger), sheidan.Logger(logger))
	return engine
}

func TestRequestIDPropagatesInbound(t *testing.T) {
	_, logger := bufferLogger(t)
	engine := testEngine(logger)
	var seen string
	engine.GET("/who", func(c *gin.Context) {
		seen = sheidan.RequestIDFromContext(c)
		c.String(http.StatusOK, seen)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/who", nil)
	req.Header.Set(sheidan.RequestIDHeader, "req-42")
	engine.ServeHTTP(rec, req)
	if seen != "req-42" {
		t.Fatalf("context request id = %q, want req-42", seen)
	}
	if got := rec.Header().Get(sheidan.RequestIDHeader); got != "req-42" {
		t.Fatalf("response %s = %q, want req-42", sheidan.RequestIDHeader, got)
	}
}

func TestRequestIDGeneratedWhenAbsent(t *testing.T) {
	_, logger := bufferLogger(t)
	engine := testEngine(logger)
	engine.GET("/who", func(c *gin.Context) { c.Status(http.StatusOK) })
	ids := map[string]bool{}
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/who", nil))
		id := rec.Header().Get(sheidan.RequestIDHeader)
		if id == "" {
			t.Fatalf("generated request id is empty")
		}
		if ids[id] {
			t.Fatalf("generated request id %q repeated", id)
		}
		ids[id] = true
	}
}

func TestLoggerRecordsCompletedRequest(t *testing.T) {
	buf, logger := bufferLogger(t)
	engine := testEngine(logger)
	engine.GET("/ok", func(c *gin.Context) { c.String(http.StatusOK, "hi") })
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(buf.String(), `msg="http request"`) || !strings.Contains(buf.String(), `path=/ok`) {
		t.Fatalf("log missing request record:\n%s", buf.String())
	}
}

func TestLoggerSkipsHealthz(t *testing.T) {
	buf, logger := bufferLogger(t)
	engine := testEngine(logger)
	engine.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if strings.Contains(buf.String(), "http request") {
		t.Fatalf("healthz should not be logged:\n%s", buf.String())
	}
}

func TestPanicRecoveryReturns500AndLogsOnce(t *testing.T) {
	buf, logger := bufferLogger(t)
	engine := testEngine(logger)
	engine.GET("/boom", func(c *gin.Context) { panic("kaboom") })
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	logs := buf.String()
	if got := strings.Count(logs, `msg="panic recovered"`); got != 1 {
		t.Fatalf("panic records = %d, want exactly 1:\n%s", got, logs)
	}
	if !strings.Contains(logs, "kaboom") {
		t.Fatalf("panic record does not carry the panic value:\n%s", logs)
	}
	if strings.Contains(logs, `msg="http request"`) {
		t.Fatalf("panicked request must not also produce a request record:\n%s", logs)
	}
	// The engine keeps serving after a panic.
	rec2 := httptest.NewRecorder()
	engine.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if rec2.Code != http.StatusInternalServerError {
		t.Fatalf("second panic status = %d, want 500", rec2.Code)
	}
	if got := strings.Count(buf.String(), `msg="panic recovered"`); got != 2 {
		t.Fatalf("panic records after second request = %d, want 2", got)
	}
}
