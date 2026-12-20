// Package app assembles the notes example host: it builds the
// notes plugin's TS systems and Vue views at startup, executes the
// system server bundles in Sobek pools bound with the plugin's Go
// accelerator and a host persistence bridge, and serves content-
// negotiated SSR/JSON routes through the sheidan host.
//
// Write path: an HTTP handler runs a system bundle (CreateNote,
// UpdateNote, or DeleteNote). The bundle's server: block calls
// noteHost.persist / noteHost.remove, which write the ECS store and
// drain its dirty records onto the JetStream DirtyStream. The host's
// flush consumer (started by Host.Start) applies those records to
// the GORM repository, so the ECS store and the database stay in
// agreement without the handlers touching the DB directly. Reads
// (JSON and SSR) project from the ECS store; on boot the store is
// rehydrated from the repository, which is what makes notes survive
// a restart.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/cybtachyon/sheidan"
	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/config"
	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/examples/notes/plugin/pkg/accel"
	"github.com/cybtachyon/sheidan/internal/build"
	"github.com/cybtachyon/sheidan/plugin"
	"github.com/cybtachyon/sheidan/render"
	"github.com/cybtachyon/sheidan/sdk"
	"github.com/grafana/sobek"
)

// ComponentNote is the ECS component type the notes plugin uses.
const ComponentNote = "Note"

// PluginID is the notes plugin's manifest id.
const PluginID = "notes"

// Options configures New.
type Options struct {
	// PluginDir is the plugin directory containing
	// sheidan.plugin.yaml. Required.
	PluginDir string
	// DistDir receives the built client/server bundles and
	// descriptor.json files. Unset means <PluginDir>/../dist.
	DistDir string
	// Node is the Node executable for the build step; empty means
	// "node" on PATH.
	Node string
}

// App is a built notes host: plugin bundles, Sobek pools, and the
// ECS store, ready to serve through sheidan.New. Build one with New,
// then call Serve once.
type App struct {
	cfg      *config.Config
	registry *plugin.Registry
	store    *ecs.Store
	desc     *build.Descriptor
	engines  map[string]*render.SobekEngine // view name -> SSR engine
	pools    map[string]*sdk.Pool           // system name -> execution pool
	assets   map[string][]byte              // served URL path -> bundle bytes

	mu      sync.Mutex
	stream  bus.DirtyStream // publish side, bound in Serve
	pending []ecs.DirtyRecord
	host    *sheidan.Host
}

// New builds the notes app for cfg: it scans the plugin, bundles
// every system and both Vue views, registers the Note ECS
// descriptor, and creates the execution pools. It does not open the
// bus or database; Serve does that through sheidan.New. Building
// requires Node and the internal/build dependencies (run
// `pnpm install --dir internal/build` first).
func New(cfg *config.Config, opts Options) (*App, error) {
	if cfg == nil {
		return nil, errors.New("notes: nil config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.PluginDir) == "" {
		return nil, errors.New("notes: Options.PluginDir is required")
	}
	distDir := opts.DistDir
	if strings.TrimSpace(distDir) == "" {
		distDir = filepath.Join(opts.PluginDir, "..", "dist")
	}
	ctx := context.Background()

	loaded, err := plugin.Scan(opts.PluginDir)
	if err != nil {
		return nil, fmt.Errorf("notes: scan plugin: %w", err)
	}
	if len(loaded) != 1 || loaded[0].Manifest.ID != PluginID {
		return nil, fmt.Errorf("notes: scan %s found %d plugins, want exactly the %q plugin", opts.PluginDir, len(loaded), PluginID)
	}
	manifest := loaded[0].Manifest
	manifests := make([]plugin.Manifest, 0, len(loaded))
	for _, l := range loaded {
		manifests = append(manifests, l.Manifest)
	}
	registry, err := plugin.NewRegistry(manifests...)
	if err != nil {
		return nil, fmt.Errorf("notes: registry: %w", err)
	}

	a := &App{
		cfg:      cfg,
		registry: registry,
		store:    ecs.NewStore(),
		engines:  make(map[string]*render.SobekEngine),
		pools:    make(map[string]*sdk.Pool),
		assets:   make(map[string][]byte),
	}

	// Bundle every declared system. Each build also yields the
	// descriptor the ECS store and SSR projection are driven by;
	// all systems describe the same Note component.
	for _, system := range manifest.Systems {
		out := filepath.Join(distDir, PluginID, system.Name)
		d, err := build.Build(ctx, build.Options{
			Entry:  filepath.Join(opts.PluginDir, filepath.FromSlash(system.Entry)),
			Plugin: PluginID,
			Out:    out,
			Node:   opts.Node,
		})
		if err != nil {
			return nil, fmt.Errorf("notes: build system %s: %w", system.Name, err)
		}
		if a.desc == nil {
			a.desc = d
		}
		server, err := os.ReadFile(filepath.Join(out, "server.js"))
		if err != nil {
			return nil, fmt.Errorf("notes: read system %s server bundle: %w", system.Name, err)
		}
		script, err := adaptServerBundle(server)
		if err != nil {
			return nil, fmt.Errorf("notes: adapt system %s server bundle: %w", system.Name, err)
		}
		client, err := os.ReadFile(filepath.Join(out, "client.js"))
		if err != nil {
			return nil, fmt.Errorf("notes: read system %s client bundle: %w", system.Name, err)
		}
		a.assets["/dist/"+PluginID+"/"+system.Name+"/client.js"] = client
		pool, err := a.newSystemPool(system.Name, script)
		if err != nil {
			return nil, fmt.Errorf("notes: system %s pool: %w", system.Name, err)
		}
		a.pools[system.Name] = pool
	}
	for _, name := range []string{"CreateNote", "UpdateNote", "DeleteNote"} {
		if _, ok := a.pools[name]; !ok {
			return nil, fmt.Errorf("notes: plugin declares no %s system", name)
		}
	}

	if a.desc == nil {
		return nil, errors.New("notes: plugin declares no systems")
	}
	noteDesc, err := ecsDescriptorFromBuild(a.desc, ComponentNote)
	if err != nil {
		return nil, err
	}
	if err := a.store.Register(noteDesc); err != nil {
		return nil, fmt.Errorf("notes: register %s descriptor: %w", ComponentNote, err)
	}

	// Build both Vue views and one SSR engine per view. A single
	// SobekEngine loads one bundle, so the dispatch in renderView
	// picks the engine by view name.
	for _, view := range []struct{ file, name string }{
		{"NoteList.vue", "NoteList"},
		{"NoteDetail.vue", "NoteDetail"},
	} {
		out := filepath.Join(distDir, PluginID, view.name)
		if _, err := build.BuildVueSSR(ctx, build.VueSSROptions{
			Entry:  filepath.Join(opts.PluginDir, "src", "ui", view.file),
			Plugin: PluginID,
			View:   view.name,
			Out:    out,
			Node:   opts.Node,
		}); err != nil {
			return nil, fmt.Errorf("notes: build view %s: %w", view.name, err)
		}
		server, err := os.ReadFile(filepath.Join(out, "server.js"))
		if err != nil {
			return nil, fmt.Errorf("notes: read view %s server bundle: %w", view.name, err)
		}
		engine, err := render.NewSobekEngine(render.SobekOptions{
			Bundle:   server,
			PoolSize: 2,
		})
		if err != nil {
			return nil, fmt.Errorf("notes: view %s engine: %w", view.name, err)
		}
		a.engines[view.name] = engine
		client, err := os.ReadFile(filepath.Join(out, "client.js"))
		if err != nil {
			return nil, fmt.Errorf("notes: read view %s client bundle: %w", view.name, err)
		}
		a.assets["/dist/"+PluginID+"/"+view.name+"/client.js"] = client
	}
	return a, nil
}

// Serve builds the sheidan host around the app, rehydrates the ECS
// store from the database, binds the dirty-stream publish side, and
// serves until ctx is done. It returns nil on clean shutdown via ctx
// cancellation.
func (a *App) Serve(ctx context.Context) error {
	host, err := sheidan.New(a.cfg, sheidan.Options{
		Registry: a.registry,
		Routes:   a.routes(),
	})
	if err != nil {
		return fmt.Errorf("notes: build host: %w", err)
	}
	if err := a.bind(host); err != nil {
		_ = host.Stop(context.Background())
		return err
	}
	return host.Run(ctx)
}

// Host returns the sheidan host Serve built, or nil before Serve.
func (a *App) Host() *sheidan.Host {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.host
}

// bind rehydrates the ECS store from the repository and creates the
// DirtyStream the noteHost bridge publishes dirty records to. The
// host's own flusher (started by Host.Run via Start) consumes the
// stream; this side only publishes.
func (a *App) bind(host *sheidan.Host) error {
	a.mu.Lock()
	a.host = host
	a.mu.Unlock()

	instances, err := host.Repository().ListByType(ComponentNote)
	if err != nil {
		return fmt.Errorf("notes: rehydrate %s from db: %w", ComponentNote, err)
	}
	for _, inst := range instances {
		if _, err := a.store.Get(inst.Entity, ComponentNote); err == nil {
			continue
		}
		if err := a.store.Create(inst.Entity, ComponentNote, inst.Payload); err != nil {
			return fmt.Errorf("notes: rehydrate %s %s: %w", ComponentNote, inst.Entity, err)
		}
	}
	stream, err := bus.NewDirtyStream(host.Bus(), bus.DirtyStreamConfig{})
	if err != nil {
		return fmt.Errorf("notes: open dirty stream: %w", err)
	}
	a.mu.Lock()
	a.stream = stream
	a.mu.Unlock()
	// Flush anything buffered before the stream existed.
	return a.flushDirty()
}

// routes mounts the notes HTTP surface on the host. Content
// negotiation (draft pattern) is handled per handler because the
// host's SSR Views always answer HTML, while API clients want JSON.
func (a *App) routes() []sheidan.Route {
	return []sheidan.Route{
		{Method: http.MethodGet, Path: "/", Handler: a.listNotes},
		{Method: http.MethodGet, Path: "/notes", Handler: a.listNotes},
		{Method: http.MethodPost, Path: "/notes", Handler: a.createNote},
		{Method: http.MethodGet, Path: "/note/:id", Handler: a.showNote},
		{Method: http.MethodPatch, Path: "/note/:id", Handler: a.updateNote},
		{Method: http.MethodDelete, Path: "/note/:id", Handler: a.deleteNote},
		{Method: http.MethodGet, Path: "/dist/notes/*path", Handler: a.serveAsset},
	}
}

// newSystemPool creates the Sobek pool for one system bundle. Every
// fresh runtime binds the notes accelerator (accel.Register, which
// sets NoteSlug), the noteHost bridge, and the adapted server
// bundle, so a checkout never sees another invocation's state.
func (a *App) newSystemPool(name, script string) (*sdk.Pool, error) {
	return sdk.NewPool(sdk.Options{
		Size:    2,
		Timeout: 2 * time.Second,
		Setup: func(vm *sobek.Runtime, host sdk.HostAPI) error {
			if _, err := vm.RunString(`globalThis.console = { log(){}, warn(){}, error(){}, info(){}, debug(){} };`); err != nil {
				return fmt.Errorf("notes: install console stub: %w", err)
			}
			accel.Register(vm, host)
			if err := vm.Set("noteHost", map[string]any{
				"persist": a.notePersist,
				"remove":  a.noteRemove,
			}); err != nil {
				return fmt.Errorf("notes: bind noteHost: %w", err)
			}
			if _, err := vm.RunString(script); err != nil {
				return fmt.Errorf("notes: load %s server bundle: %w", name, err)
			}
			return nil
		},
	})
}

// ecsDescriptorFromBuild converts the build descriptor's component
// into the Go ECS descriptor the store validates payloads against.
func ecsDescriptorFromBuild(d *build.Descriptor, name string) (ecs.Descriptor, error) {
	comp, ok := d.Component(name)
	if !ok {
		return ecs.Descriptor{}, fmt.Errorf("notes: descriptor has no component %q", name)
	}
	out := ecs.Descriptor{Type: comp.Name, SchemaVersion: comp.SchemaVersion}
	for _, f := range comp.Fields {
		out.Fields = append(out.Fields, ecs.Field{
			Name:       f.Name,
			Type:       f.Type,
			Visibility: ecs.Visibility(f.Visibility),
			Persist:    f.Persist,
		})
	}
	return out, nil
}

var (
	// coreImportPattern matches the single @sheidan/core import the
	// server bundles emit. The host binds those two symbols itself
	// (see serverPrelude) because Sobek has no module loader.
	coreImportPattern = regexp.MustCompile(`(?s)import\s*\{[^}]*\}\s*from\s*["']@sheidan/core["'];?`)
	// exportPattern matches the export list at the end of a server
	// bundle. Exports become globals so pool scripts can call the
	// system function directly.
	exportPattern = regexp.MustCompile(`(?s)export\s*\{([^}]*)\};?`)
)

// serverPrelude defines the @sheidan/core symbols a server bundle
// imports: SheidanComponent and makeEntityIdForPlugin, mirroring
// packages/core/src/decorators.ts and entity.ts. It runs before the
// adapted bundle on every fresh runtime.
const serverPrelude = `
function __sheidanValidateSegment(segment) {
  if (segment === '') throw new Error('empty segment');
  if (segment === '.' || segment === '..') throw new Error('segment "' + segment + '" is not allowed');
  if (/[\s\u0000-\u001f\u007f-\u009f]/.test(segment)) throw new Error('segment "' + segment + '" contains whitespace or control characters');
  if (/[/ ?#\\%]/.test(segment)) throw new Error('segment "' + segment + '" contains a reserved character');
}
class SheidanComponent {
  setEntityId(id) {
    if (typeof id !== 'string' || !id.startsWith('urn:dc:')) throw new Error('entity: ' + JSON.stringify(id) + ' does not start with "urn:dc:"');
    const segments = id.slice('urn:dc:'.length).split(':');
    if (segments.length < 2) throw new Error('entity: ' + JSON.stringify(id) + ' needs a region and at least one more segment');
    for (const segment of segments) __sheidanValidateSegment(segment);
    this.entityId = id;
  }
}
function makeEntityIdForPlugin(plugin, region, ...parts) {
  if (parts.length === 0) throw new Error('entity: makeEntityIdForPlugin needs at least one segment after the plugin');
  const segments = [region, plugin, ...parts];
  for (const segment of segments) __sheidanValidateSegment(segment);
  return 'urn:dc:' + segments.join(':');
}
`

// adaptServerBundle rewrites one ESM system server.js into a classic
// script Sobek can run: the @sheidan/core import is dropped (its
// symbols come from serverPrelude) and the export list becomes
// globalThis assignments. Any other import or export is an error,
// so a bundle shape change fails at startup instead of per request.
func adaptServerBundle(src []byte) (string, error) {
	text := string(src)
	text = coreImportPattern.ReplaceAllString(text, "")
	matched := false
	text = exportPattern.ReplaceAllStringFunc(text, func(m string) string {
		matched = true
		inner := exportPattern.FindStringSubmatch(m)[1]
		var b strings.Builder
		for _, item := range strings.Split(inner, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			name, alias := item, item
			if parts := strings.Split(item, " as "); len(parts) == 2 {
				name, alias = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			}
			fmt.Fprintf(&b, "globalThis.%s = %s;\n", alias, name)
		}
		return b.String()
	})
	if !matched {
		return "", errors.New("notes: server bundle has no export list")
	}
	if strings.Contains(text, "import ") || strings.Contains(text, "export ") {
		return "", errors.New("notes: server bundle still has ESM import/export after adaptation")
	}
	return serverPrelude + "\n" + text, nil
}

// noteJSONFromInstance builds a JSON-ready note view from one stored
// instance. Only @sync fields leave the host.
func noteJSONFromInstance(inst ecs.Instance) ginNote {
	return ginNote{
		ID:        inst.Entity,
		Title:     stringField(inst.Payload, "title"),
		Body:      stringField(inst.Payload, "body"),
		UpdatedAt: stringField(inst.Payload, "updatedAt"),
	}
}

func stringField(payload map[string]any, name string) string {
	if v, ok := payload[name].(string); ok {
		return v
	}
	return ""
}
