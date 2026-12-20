package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRunMissingConfigExits1(t *testing.T) {
	var outBuf, errBuf bytes.Buffer
	code := runCmd(context.Background(), []string{t.TempDir()}, &outBuf, &errBuf)
	if code != exitError {
		t.Fatalf("run without sheidan.yaml = %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "sheidan.yaml") {
		t.Errorf("stderr = %q, want mention of sheidan.yaml", errBuf.String())
	}
}

func TestRunServesHealthzAndShutsDown(t *testing.T) {
	// Env overrides must not leak into the fixture config.
	for _, key := range []string{"SHEIDAN_MODE", "SHEIDAN_ADDRESS", "SHEIDAN_PORT", "SHEIDAN_NATS_URL", "SHEIDAN_DB", "SHEIDAN_DEBUG"} {
		t.Setenv(key, "")
	}
	gin.SetMode(gin.TestMode)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	dir := t.TempDir()
	yaml := fmt.Sprintf("mode: monolith\naddress: 127.0.0.1\nport: %d\ndb:\n  dsn: file:%s\n", port, filepath.Join(dir, "sheidan.db"))
	if err := os.WriteFile(filepath.Join(dir, "sheidan.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var outBuf, errBuf bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- runCmd(ctx, []string{dir}, &outBuf, &errBuf) }()
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
	client := &http.Client{Timeout: time.Second}
	var resp *http.Response
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		resp, err = client.Get(url)
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || resp == nil {
		cancel()
		<-done
		t.Fatalf("healthz never answered: %v (stdout %q, stderr %q)", err, outBuf.String(), errBuf.String())
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
		t.Fatalf("healthz = %d %s, want 200 ok", resp.StatusCode, body)
	}
	cancel()
	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("runCmd after cancel = %d, want 0 (stderr %q)", code, errBuf.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("runCmd did not shut down after ctx cancel")
	}
}
