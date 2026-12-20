package sheidan

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/cybtachyon/sheidan/ticks"
	"github.com/gin-gonic/gin"
	nats "github.com/nats-io/nats.go"
)

// DefaultRPCTimeout bounds one HTTP-to-bus request/reply exchange
// when Options.RPCTimeout is unset. It is deliberately not the
// Sobek per-invocation limit (sdk.DefaultTimeout): that limit
// interrupts a JS run inside a responder, while this bounds the
// gateway's wait for any reply at all.
const DefaultRPCTimeout = 5 * time.Second

// RPC route and subject mapping (TASK-011 decision).
//
// HTTP dispatch is bus-level request/reply only: POST /rpc/*subject
// forwards the raw request body as the payload of bus.Request and
// writes the raw reply back. No JSON envelope is added and no
// request/reply API is put on sdk.HostAPI — sdk.MessageHandler has
// no reply field (TASK-004), so responders answer on the bus-level
// reply subject the bus hands them, exactly as bus_test.go's echo
// handler does. A responder that itself runs a Sobek system reports
// its timeout as sdk.ErrTimeout inside its reply handling; the
// gateway maps a dispatch that never returns in time (context
// deadline, sdk.ErrTimeout, nats.ErrTimeout, or no responder) to
// 504, a permission refusal to 403, a closed bus to 503, and any
// other dispatch failure to 502.
//
// Subjects follow the TASK-007 transform: "<plugin>.<Component>.
// <method>" (e.g. "notes.Note.rename"); the two-token form
// "<Component>.<method>" is accepted when no registry gates the
// route. Wildcards are never accepted in a dispatch subject.
//
// Permission gate: when a Registry is supplied, the first subject
// token must name a registered plugin and the plugin's Enforcer
// must allow subscription to the subject
// (Enforcer.CheckSubscribe). An RPC subject is a subject the plugin
// listens on, so subscription interest is the gate; natsPublish
// governs plugin-originated publishes and is not consulted for
// inbound RPC. Unknown plugins and denials answer 403. With no
// registry, dispatch is ungated.
func NewRPCHandler(b bus.Bus, registry *plugin.Registry, timeout time.Duration) gin.HandlerFunc {
	if b == nil {
		panic("sheidan: NewRPCHandler requires a non-nil bus")
	}
	if timeout <= 0 {
		timeout = DefaultRPCTimeout
	}
	return func(c *gin.Context) {
		subject, ok := rpcSubject(c.Param("subject"))
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid RPC subject"})
			return
		}
		if registry != nil {
			if err := rpcGate(registry, subject); err != nil {
				var denied *plugin.DeniedError
				if errors.As(err, &denied) || errors.Is(err, plugin.ErrPermissionDenied) {
					c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
		}
		payload, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "read request body: " + err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()
		reply, err := b.Request(ctx, subject, payload)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				// Client went away; no response is useful.
				c.Abort()
				return
			}
			status, message := rpcErrorStatus(err)
			c.JSON(status, gin.H{"error": message})
			return
		}
		if len(reply) == 0 {
			c.Status(http.StatusNoContent)
			return
		}
		if isJSONReply(reply) {
			c.Data(http.StatusOK, "application/json", reply)
			return
		}
		c.Data(http.StatusOK, "text/plain; charset=utf-8", reply)
	}
}

// rpcGate checks subject against registry's permission enforcer
// for the plugin named by its first token.
func rpcGate(registry *plugin.Registry, subject string) error {
	pluginID := strings.SplitN(subject, ".", 2)[0]
	enforcer, ok := registry.Enforcer(pluginID)
	if !ok {
		return &plugin.DeniedError{Plugin: pluginID, Action: plugin.ActionSubscribe, Subject: subject}
	}
	return enforcer.CheckSubscribe(subject)
}

// rpcSubject validates a Gin *subject capture into a dispatch
// subject: at least two tokens, no wildcards, valid NATS grammar.
func rpcSubject(raw string) (string, bool) {
	subject := strings.TrimPrefix(raw, "/")
	if strings.ContainsAny(subject, "*>") {
		return "", false
	}
	if len(strings.Split(subject, ".")) < 2 {
		return "", false
	}
	if err := ticks.ValidateSubject(subject); err != nil {
		return "", false
	}
	return subject, true
}

// rpcErrorStatus translates a bus.Request failure into an HTTP
// status. Timeouts (including "no responder", which
// RequestWithContext reports instead of waiting out the deadline)
// are 504; a closed bus is 503; anything else is a bad gateway.
func rpcErrorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, sdk.ErrTimeout),
		errors.Is(err, nats.ErrTimeout),
		errors.Is(err, nats.ErrNoResponders):
		return http.StatusGatewayTimeout, "rpc timeout: " + err.Error()
	case errors.Is(err, bus.ErrClosed):
		return http.StatusServiceUnavailable, "rpc bus closed: " + err.Error()
	default:
		return http.StatusBadGateway, "rpc dispatch failed: " + err.Error()
	}
}

// isJSONReply reports whether reply starts like a JSON value.
func isJSONReply(reply []byte) bool {
	trimmed := bytes.TrimSpace(reply)
	if len(trimmed) == 0 {
		return false
	}
	switch trimmed[0] {
	case '{', '[', '"':
		return true
	}
	return false
}
