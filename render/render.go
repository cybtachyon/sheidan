// Package render is the Vue SSR host surface for Sheidan
// (TASK-010): given a plugin view and initial @sync state keyed
// by EntityID, it produces HTML plus a serialized initial-state
// payload the client Pinia store hydrates from.
//
// Rendering engine decision (made here, TASK-010): the preferred
// engine is real. The server bundle produced by internal/build's
// vue-ssr.mjs embeds Vue, @vue/server-renderer, Pinia and
// @sheidan/core in one IIFE; SobekEngine loads that bundle into
// a fresh sdk.Pool runtime per checkout and calls
// globalThis.__sheidanRender(view, stateJson). This was proven
// against the pinned Sobek version: the IIFE loads without a
// Node runtime, and renderToString's promise settles because
// Sobek drains its promise job queue when the top-level call
// returns. The pre-render / static fallback was therefore not
// needed, and no deviation is recorded. The public API below
// (Engine, Request, Result, Handler) does not mention Sobek or
// the bundle format, so the engine could be replaced without
// changing callers such as the TASK-011 host.
//
// Vue is a render projection only: state is ECS-owned, the
// server projects @sync fields into the payload, and @server
// (and @client, and undeclared) fields never leave the host.
// State embedded in HTML is JSON-escaped so a note title cannot
// break out of the <script> element.
package render

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/cybtachyon/sheidan/entity"
	"github.com/cybtachyon/sheidan/internal/build"
	"github.com/gin-gonic/gin"
)

// View identifies one registered SSR view and where its client
// bundle mounts it.
type View struct {
	// Name is the view name the server bundle registered under
	// globalThis.__sheidanViews.
	Name string
	// Plugin is the plugin id; carried for logging and interest
	// subjects. Not required to render.
	Plugin string
	// Scope is the interest scope the client subscribes to after
	// hydration (pinia.sync.<Plugin>.<Scope>.>).
	Scope string
	// Component is the @Component name whose descriptor controls
	// @sync projection. Empty disables filtering: state is passed
	// through as supplied.
	Component string
	// MountSelector is the DOM selector the client mounts into;
	// empty means "#app".
	MountSelector string
	// ClientScript is the URL of the client.js bundle, emitted
	// as a module script in Document. Empty omits the script.
	ClientScript string
}

// MountSelectorOrDefault returns MountSelector, or "#app".
func (v View) MountSelectorOrDefault() string {
	if strings.TrimSpace(v.MountSelector) != "" {
		return v.MountSelector
	}
	return "#app"
}

// InitialState is the ECS-owned state for one render: @sync field
// values per EntityID. Keys are validated before rendering.
type InitialState map[entity.EntityID]map[string]any

// Request is one SSR render.
type Request struct {
	// View is the view to render.
	View View
	// State is the initial @sync state.
	State InitialState
	// Descriptor, when non-nil, controls projection through
	// View.Component. Nil passes State through unchanged.
	Descriptor *build.Descriptor
}

// Result is one rendered view.
type Result struct {
	// HTML is the server-rendered component markup.
	HTML string
	// CSS is the view's compiled (scoped) stylesheet.
	CSS string
	// Payload is the projected initial state as JSON, escaped
	// for safe embedding inside a <script> element.
	Payload string
	// StateJSON is the projected initial state as raw JSON
	// bytes, as handed to the JS bundle.
	StateJSON []byte
}

// Document renders Result as a complete HTML document: the SSR
// markup in the mount element, the escaped state payload in a
// script the client hydrates from, and (when View.ClientScript
// is set) the client bundle. The mount selector must be an id
// selector ("#app") to be embedded; other selectors are rendered
// verbatim as the element id without the leading '#'.
func (r *Result) Document(view View) string {
	id := strings.TrimPrefix(view.MountSelectorOrDefault(), "#")
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n")
	if strings.TrimSpace(view.Name) != "" {
		fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(view.Name))
	}
	if strings.TrimSpace(r.CSS) != "" {
		b.WriteString("<style>\n")
		b.WriteString(r.CSS)
		if !strings.HasSuffix(r.CSS, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("</style>\n")
	}
	b.WriteString("</head>\n<body>\n")
	fmt.Fprintf(&b, "<div id=\"%s\">%s</div>\n", html.EscapeString(id), r.HTML)
	fmt.Fprintf(&b, "<script id=\"__sheidan-state\" type=\"application/json\">%s</script>\n", r.Payload)
	if strings.TrimSpace(view.ClientScript) != "" {
		fmt.Fprintf(&b, "<script type=\"module\" src=\"%s\"></script>\n", html.EscapeString(view.ClientScript))
	}
	b.WriteString("</body>\n</html>\n")
	return b.String()
}

// Engine renders one Request. Implementations must be safe for
// concurrent use; each call uses its own runtime / worker.
type Engine interface {
	Render(ctx context.Context, req Request) (*Result, error)
}

// ProjectState validates req.State and, when a descriptor and
// component are given, keeps only the component's @sync fields.
// @server and @client fields and fields the descriptor does not
// declare are dropped, so they can never reach the payload or
// the rendered HTML. Values are deep-copied through JSON, which
// also rejects non-JSON-marshalable values before rendering.
func ProjectState(state InitialState, desc *build.Descriptor, component string) (map[string]map[string]any, error) {
	projected := make(map[string]map[string]any, len(state))
	if desc == nil || strings.TrimSpace(component) == "" {
		for id, fields := range state {
			if !id.Valid() {
				return nil, fmt.Errorf("render: invalid EntityID %q", string(id))
			}
			copied, err := deepCopyFields(id, fields)
			if err != nil {
				return nil, err
			}
			projected[string(id)] = copied
		}
		return projected, nil
	}
	comp, ok := desc.Component(component)
	if !ok {
		return nil, fmt.Errorf("render: descriptor has no component %q", component)
	}
	syncFields := make(map[string]struct{}, len(comp.Fields))
	for _, f := range comp.Fields {
		if f.Visibility == "sync" {
			syncFields[f.Name] = struct{}{}
		}
	}
	for id, fields := range state {
		if !id.Valid() {
			return nil, fmt.Errorf("render: invalid EntityID %q", string(id))
		}
		filtered := make(map[string]any, len(syncFields))
		for name, value := range fields {
			if _, keep := syncFields[name]; keep {
				filtered[name] = value
			}
		}
		copied, err := deepCopyFields(id, filtered)
		if err != nil {
			return nil, err
		}
		projected[string(id)] = copied
	}
	return projected, nil
}

func deepCopyFields(id entity.EntityID, fields map[string]any) (map[string]any, error) {
	if fields == nil {
		return map[string]any{}, nil
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("render: state for %s is not JSON-marshalable: %w", id, err)
	}
	var copied map[string]any
	if err := json.Unmarshal(data, &copied); err != nil {
		return nil, fmt.Errorf("render: state for %s: %w", id, err)
	}
	return copied, nil
}

// MarshalPayload encodes projected state as JSON and returns
// the bytes plus a form safe to embed inside a <script>
// element. Both use HTML-escaping JSON encoding, so <, >, and
// & become \uXXXX sequences; the escaped form additionally
// escapes U+2028 and U+2029. A value such as
// "</script><script>alert(1)</script>" therefore cannot
// terminate the element; JSON.parse decodes the escapes back
// to the original values.
func MarshalPayload(state map[string]map[string]any) (raw []byte, escaped string, err error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(state); err != nil {
		return nil, "", fmt.Errorf("render: marshal state payload: %w", err)
	}
	raw = bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	escaped = string(raw)
	// Encoder already escapes <, >, &; these replacements are
	// defense in depth and cover the line separators JSON does
	// not escape in some encoders.
	escaped = strings.ReplaceAll(escaped, "<", `\u003c`)
	escaped = strings.ReplaceAll(escaped, ">", `\u003e`)
	escaped = strings.ReplaceAll(escaped, "&", `\u0026`)
	escaped = strings.ReplaceAll(escaped, "\u2028", `\u2028`)
	escaped = strings.ReplaceAll(escaped, "\u2029", `\u2029`)
	return raw, escaped, nil
}

// HandlerConfig configures Handler for one view.
type HandlerConfig struct {
	// View is the view every request renders.
	View View
	// State supplies the initial state for a request. Required.
	State func(ctx context.Context) (InitialState, error)
	// Descriptor supplies the descriptor used for @sync
	// projection, when filtering is wanted. Optional.
	Descriptor func(ctx context.Context) (*build.Descriptor, error)
}

// NewHandler returns a Gin handler that renders cfg.View through
// engine on each request, writing the document as text/html.
// Engine and State are required; a missing View.Name is an
// error so a misconfigured route fails at wiring time, not per
// request. Render and state errors answer 500 (the host's RPC
// timeout mapping, TASK-011, applies to RPC routes, not SSR).
func NewHandler(engine Engine, cfg HandlerConfig) (gin.HandlerFunc, error) {
	if engine == nil {
		return nil, errors.New("render: NewHandler requires an Engine")
	}
	if cfg.State == nil {
		return nil, errors.New("render: NewHandler requires HandlerConfig.State")
	}
	if strings.TrimSpace(cfg.View.Name) == "" {
		return nil, errors.New("render: NewHandler requires HandlerConfig.View.Name")
	}
	return func(c *gin.Context) {
		state, err := cfg.State(c.Request.Context())
		if err != nil {
			c.Error(err)
			c.String(http.StatusInternalServerError, "render: state: %v\n", err)
			return
		}
		var descriptor *build.Descriptor
		if cfg.Descriptor != nil {
			descriptor, err = cfg.Descriptor(c.Request.Context())
			if err != nil {
				c.Error(err)
				c.String(http.StatusInternalServerError, "render: descriptor: %v\n", err)
				return
			}
		}
		result, err := engine.Render(c.Request.Context(), Request{View: cfg.View, State: state, Descriptor: descriptor})
		if err != nil {
			c.Error(err)
			c.String(http.StatusInternalServerError, "render: %v\n", err)
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(result.Document(cfg.View)))
	}, nil
}

// Handler is NewHandler without validation, for callers that
// have already validated their configuration. It panics on a
// nil engine or nil State, mirroring NewHandler's errors.
func Handler(engine Engine, cfg HandlerConfig) gin.HandlerFunc {
	h, err := NewHandler(engine, cfg)
	if err != nil {
		panic(err)
	}
	return h
}
