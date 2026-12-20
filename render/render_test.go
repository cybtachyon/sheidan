package render_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cybtachyon/sheidan/entity"
	"github.com/cybtachyon/sheidan/internal/build"
	"github.com/cybtachyon/sheidan/render"
	"github.com/gin-gonic/gin"
)

func mustEntity(t *testing.T, s string) entity.EntityID {
	t.Helper()
	id, err := entity.Parse(s)
	if err != nil {
		t.Fatalf("entity.Parse(%q): %v", s, err)
	}
	return id
}

func fixtureDescriptor() *build.Descriptor {
	return &build.Descriptor{
		Version: build.DescriptorVersion,
		Plugin:  "fixture",
		Components: []build.Component{{
			Name:          "FixtureItem",
			SchemaVersion: 1,
			Fields: []build.Field{
				{Name: "title", Type: "string", Visibility: "sync", Persist: true},
				{Name: "body", Type: "string", Visibility: "sync", Persist: true},
				{Name: "secret", Type: "string", Visibility: "server"},
				{Name: "localOnly", Type: "boolean", Visibility: "client"},
			},
		}},
	}
}

type stubEngine struct {
	result *render.Result
	err    error
	last   render.Request
}

func (s *stubEngine) Render(_ context.Context, req render.Request) (*render.Result, error) {
	s.last = req
	return s.result, s.err
}

func TestMarshalPayloadEscapesScriptBreakout(t *testing.T) {
	raw, escaped, err := render.MarshalPayload(map[string]map[string]any{
		"urn:dc:iad1:fixture:item-1": {
			"title": "</script><script>alert(1)</script>",
			"body":  "a & b <tag>",
		},
	})
	if err != nil {
		t.Fatalf("MarshalPayload: %v", err)
	}
	if strings.Contains(escaped, "</script>") || strings.Contains(escaped, "<") || strings.Contains(escaped, ">") || strings.Contains(escaped, "&") {
		t.Fatalf("escaped payload contains raw HTML metacharacters: %s", escaped)
	}
	if !strings.Contains(escaped, `\u003c/script\u003e`) {
		t.Fatalf("escaped payload missing \\u003c escape: %s", escaped)
	}
	var decoded map[string]map[string]any
	if err := json.Unmarshal([]byte(escaped), &decoded); err != nil {
		t.Fatalf("escaped payload is not valid JSON: %v", err)
	}
	if decoded["urn:dc:iad1:fixture:item-1"]["title"] != "</script><script>alert(1)</script>" {
		t.Fatalf("decoded title = %v, want original hostile string", decoded["urn:dc:iad1:fixture:item-1"]["title"])
	}
	// Both forms use HTML-escaping encoding; the JS bundle
	// JSON.parse's the escapes back to the original values.
	if strings.Contains(string(raw), "</script>") {
		t.Fatalf("raw payload contains a literal </script>: %s", raw)
	}
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded["urn:dc:iad1:fixture:item-1"]["title"] != "</script><script>alert(1)</script>" {
		t.Fatalf("raw payload does not round-trip: %s (%v)", raw, err)
	}
	// U+2028 / U+2029 are escaped too.
	_, escaped, err = render.MarshalPayload(map[string]map[string]any{"id": {"title": "a\u2028b\u2029c"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(escaped, "\u2028") || strings.Contains(escaped, "\u2029") {
		t.Fatalf("escaped payload contains raw line separators: %q", escaped)
	}
}

func TestProjectStateStripsServerAndClientFields(t *testing.T) {
	state := render.InitialState{
		mustEntity(t, "urn:dc:iad1:fixture:item-1"): {
			"title":      "Hello",
			"body":       "World",
			"secret":     "do-not-leak",
			"localOnly":  true,
			"undeclared": "drop-me",
		},
	}
	projected, err := render.ProjectState(state, fixtureDescriptor(), "FixtureItem")
	if err != nil {
		t.Fatalf("ProjectState: %v", err)
	}
	got := projected["urn:dc:iad1:fixture:item-1"]
	if len(got) != 2 || got["title"] != "Hello" || got["body"] != "World" {
		t.Fatalf("projected = %#v, want only title and body", got)
	}
	for _, leaked := range []string{"secret", "localOnly", "undeclared"} {
		if _, ok := got[leaked]; ok {
			t.Errorf("projected leaked %q", leaked)
		}
	}
	// The caller's map is untouched.
	if state[mustEntity(t, "urn:dc:iad1:fixture:item-1")]["secret"] != "do-not-leak" {
		t.Fatal("ProjectState mutated the input state")
	}
}

func TestProjectStatePassThroughWithoutDescriptor(t *testing.T) {
	state := render.InitialState{
		mustEntity(t, "urn:dc:iad1:fixture:item-1"): {"title": "Hello", "anything": 1},
	}
	projected, err := render.ProjectState(state, nil, "")
	if err != nil {
		t.Fatalf("ProjectState: %v", err)
	}
	if projected["urn:dc:iad1:fixture:item-1"]["anything"] != float64(1) {
		t.Fatalf("pass-through projected = %#v", projected)
	}
	if _, err := render.ProjectState(state, fixtureDescriptor(), "Missing"); err == nil {
		t.Fatal("ProjectState with unknown component = nil error")
	}
	if _, err := render.ProjectState(render.InitialState{"not-an-entity": {"title": "x"}}, nil, ""); err == nil {
		t.Fatal("ProjectState with invalid EntityID = nil error")
	}
}

func TestResultDocumentEmbedsPayloadAndClientScript(t *testing.T) {
	_, payload, err := render.MarshalPayload(map[string]map[string]any{
		"urn:dc:iad1:fixture:item-1": {"title": "</script>"},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc := (&render.Result{HTML: "<article>Hi</article>", CSS: ".fixture { padding: 1rem; }", Payload: payload}).Document(render.View{
		Name: "fixture", MountSelector: "#app", ClientScript: "/client.js",
	})
	if !strings.Contains(doc, `<div id="app"><article>Hi</article></div>`) {
		t.Errorf("document missing SSR markup in mount element:\n%s", doc)
	}
	if strings.Count(doc, "</script>") != 2 {
		t.Errorf("document has %d closing script tags, want 2 (state + client) — payload breakout?", strings.Count(doc, "</script>"))
	}
	if !strings.Contains(doc, `<script id="__sheidan-state" type="application/json">`) {
		t.Errorf("document missing state script:\n%s", doc)
	}
	if !strings.Contains(doc, `<script type="module" src="/client.js"></script>`) {
		t.Errorf("document missing client script:\n%s", doc)
	}
	if !strings.Contains(doc, ".fixture { padding: 1rem; }") {
		t.Errorf("document missing CSS:\n%s", doc)
	}
}

func TestNewHandlerValidation(t *testing.T) {
	state := func(context.Context) (render.InitialState, error) { return nil, nil }
	if _, err := render.NewHandler(nil, render.HandlerConfig{View: render.View{Name: "fixture"}, State: state}); err == nil {
		t.Fatal("nil engine = nil error")
	}
	if _, err := render.NewHandler(&stubEngine{}, render.HandlerConfig{View: render.View{Name: "fixture"}}); err == nil {
		t.Fatal("nil State = nil error")
	}
	if _, err := render.NewHandler(&stubEngine{}, render.HandlerConfig{State: state}); err == nil {
		t.Fatal("empty View.Name = nil error")
	}
}

func TestHandlerServesDocument(t *testing.T) {
	gin.SetMode(gin.TestMode)
	eng := &stubEngine{result: &render.Result{HTML: "<h2>Hello</h2>", Payload: `{"urn:dc:iad1:fixture:item-1":{}}`}}
	h, err := render.NewHandler(eng, render.HandlerConfig{
		View: render.View{Name: "fixture", Plugin: "fixture", Scope: "main"},
		State: func(context.Context) (render.InitialState, error) {
			return render.InitialState{mustEntity(t, "urn:dc:iad1:fixture:item-1"): {"title": "Hello"}}, nil
		},
		Descriptor: func(context.Context) (*build.Descriptor, error) { return fixtureDescriptor(), nil },
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	r := gin.New()
	r.GET("/fixture", h)
	req := httptest.NewRequest(http.MethodGet, "/fixture", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	if !strings.Contains(rec.Body.String(), "<h2>Hello</h2>") || !strings.Contains(rec.Body.String(), "__sheidan-state") {
		t.Errorf("body missing SSR markup / state payload:\n%s", rec.Body.String())
	}
	if eng.last.View.Name != "fixture" || eng.last.Descriptor == nil {
		t.Errorf("engine received request = %+v", eng.last)
	}
}

func TestHandlerMapsErrorsTo500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stateErr := errors.New("store down")
	h, err := render.NewHandler(&stubEngine{}, render.HandlerConfig{
		View:  render.View{Name: "fixture"},
		State: func(context.Context) (render.InitialState, error) { return nil, stateErr },
	})
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/fixture", h)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/fixture", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "store down") {
		t.Fatalf("state error: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	h2, err := render.NewHandler(&stubEngine{err: errors.New("render blew up")}, render.HandlerConfig{
		View:  render.View{Name: "fixture"},
		State: func(context.Context) (render.InitialState, error) { return render.InitialState{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	r2 := gin.New()
	r2.GET("/fixture", h2)
	rec2 := httptest.NewRecorder()
	r2.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/fixture", nil))
	if rec2.Code != http.StatusInternalServerError || !strings.Contains(rec2.Body.String(), "render blew up") {
		t.Fatalf("engine error: status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
}
