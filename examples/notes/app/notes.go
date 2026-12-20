package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/cybtachyon/sheidan/db"
	"github.com/cybtachyon/sheidan/ecs"
	"github.com/cybtachyon/sheidan/entity"
	"github.com/cybtachyon/sheidan/examples/notes/plugin/pkg/accel"
	"github.com/cybtachyon/sheidan/render"
	"github.com/gin-gonic/gin"
	"github.com/grafana/sobek"
)

// ginNote is the JSON representation of one note: the EntityID and
// the three @sync fields. The @server storageKey never leaves the
// host.
type ginNote struct {
	ID        entity.EntityID `json:"id"`
	Title     string          `json:"title"`
	Body      string          `json:"body"`
	UpdatedAt string          `json:"updatedAt"`
}

type noteInput struct {
	Title *string `json:"title"`
	Body  *string `json:"body"`
}

// slugPattern is the shape accel.Slug produces: letter/digit runs
// joined by single hyphens, never leading or trailing.
var slugPattern = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$`)

// parseNoteID resolves a :id route parameter to an EntityID. A full
// EntityID is parsed as-is; anything else must be a slug segment and
// is resolved under the notes plugin's local region. Malformed
// parameters are errors (handlers answer 400); a well-formed but
// absent note is a lookup miss (404).
func parseNoteID(raw string) (entity.EntityID, error) {
	if raw == "" {
		return "", errors.New("note id must not be empty")
	}
	if strings.HasPrefix(raw, entity.Prefix) {
		return entity.Parse(raw)
	}
	if !slugPattern.MatchString(raw) {
		return "", fmt.Errorf("malformed note id %q", raw)
	}
	return noteID(raw)
}

// noteID builds the EntityID for a note slug under the plugin's
// region — the same derivation the server bundle performs via
// makeEntityIdForPlugin, so handlers can predict it.
func noteID(slug string) (entity.EntityID, error) {
	return entity.NewForPlugin(PluginID, noteRegion, slug)
}

// wantsHTML reports whether the request's Accept header names
// text/html, following the draft's content-negotiation rule.
func wantsHTML(c *gin.Context) bool {
	for _, part := range strings.Split(c.GetHeader("Accept"), ",") {
		if strings.TrimSpace(strings.SplitN(part, ";", 2)[0]) == "text/html" {
			return true
		}
	}
	return false
}

func writeError(c *gin.Context, status int, err error) {
	c.JSON(status, gin.H{"error": err.Error()})
}

func (a *App) listNotes(c *gin.Context) {
	instances := a.store.ListByType(ComponentNote)
	if wantsHTML(c) {
		if err := a.renderView(c, viewNoteList, a.stateFor(instances)); err != nil {
			writeError(c, http.StatusInternalServerError, err)
			return
		}
		return
	}
	notes := make([]ginNote, 0, len(instances))
	for _, inst := range instances {
		notes = append(notes, noteJSONFromInstance(inst))
	}
	c.JSON(http.StatusOK, notes)
}

func (a *App) createNote(c *gin.Context) {
	var input struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		writeError(c, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(input.Title) == "" {
		writeError(c, http.StatusBadRequest, errors.New("title must not be empty"))
		return
	}
	// Duplicate detection lives here, not in noteHost.persist: the
	// bridge is an upsert shared by create and update, so it cannot
	// tell a re-create from an edit. The slug is derived with the
	// same accel.Slug the server bundle uses, so this pre-check
	// predicts the EntityID the bundle will derive.
	id, err := noteID(accel.Slug(input.Title))
	if err != nil {
		writeError(c, http.StatusInternalServerError, err)
		return
	}
	if _, err := a.store.Get(id, ComponentNote); err == nil {
		writeError(c, http.StatusConflict, fmt.Errorf("a note with title %q already exists", input.Title))
		return
	}
	if _, err := a.callSystem(c.Request.Context(), systemCreate, createScript(input.Title, input.Body)); err != nil {
		writeError(c, http.StatusInternalServerError, err)
		return
	}
	inst, err := a.store.Get(id, ComponentNote)
	if err != nil {
		writeError(c, http.StatusInternalServerError, fmt.Errorf("created note not in store: %w", err))
		return
	}
	c.JSON(http.StatusCreated, noteJSONFromInstance(inst))
}

func (a *App) showNote(c *gin.Context) {
	id, err := parseNoteID(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, err)
		return
	}
	inst, err := a.store.Get(id, ComponentNote)
	if err != nil {
		a.writeStoreError(c, err)
		return
	}
	if wantsHTML(c) {
		if err := a.renderView(c, viewNoteDetail, a.stateFor([]ecs.Instance{inst})); err != nil {
			writeError(c, http.StatusInternalServerError, err)
			return
		}
		return
	}
	c.JSON(http.StatusOK, noteJSONFromInstance(inst))
}

func (a *App) updateNote(c *gin.Context) {
	id, err := parseNoteID(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, err)
		return
	}
	inst, err := a.store.Get(id, ComponentNote)
	if err != nil {
		a.writeStoreError(c, err)
		return
	}
	var input noteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		writeError(c, http.StatusBadRequest, err)
		return
	}
	// Absent fields keep their stored values (draft behaviour);
	// the system then re-persists the merged note.
	title, body := stringField(inst.Payload, fieldTitle), stringField(inst.Payload, fieldBody)
	if input.Title != nil {
		title = *input.Title
	}
	if input.Body != nil {
		body = *input.Body
	}
	if _, err := a.callSystem(c.Request.Context(), systemUpdate, updateScript(inst, title, body)); err != nil {
		writeError(c, http.StatusInternalServerError, err)
		return
	}
	inst, err = a.store.Get(id, ComponentNote)
	if err != nil {
		writeError(c, http.StatusInternalServerError, fmt.Errorf("updated note not in store: %w", err))
		return
	}
	c.JSON(http.StatusOK, noteJSONFromInstance(inst))
}

func (a *App) deleteNote(c *gin.Context) {
	id, err := parseNoteID(c.Param("id"))
	if err != nil {
		writeError(c, http.StatusBadRequest, err)
		return
	}
	inst, err := a.store.Get(id, ComponentNote)
	if err != nil {
		a.writeStoreError(c, err)
		return
	}
	if _, err := a.callSystem(c.Request.Context(), systemDelete, deleteScript(inst)); err != nil {
		writeError(c, http.StatusInternalServerError, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// writeStoreError maps ECS store misses to 404 and everything else
// to 500, matching the draft's handler status mapping.
func (a *App) writeStoreError(c *gin.Context, err error) {
	if errors.Is(err, ecs.ErrNotFound) {
		writeError(c, http.StatusNotFound, err)
		return
	}
	writeError(c, http.StatusInternalServerError, err)
}

// serveAsset serves one built client bundle from memory, keyed by
// its /dist/notes/... URL. The map lookup is the traversal guard:
// anything not built is a 404.
func (a *App) serveAsset(c *gin.Context) {
	body, ok := a.assets[distURL(strings.TrimPrefix(c.Param("path"), "/"))]
	if !ok {
		writeError(c, http.StatusNotFound, fmt.Errorf("no bundle at %s", c.Request.URL.Path))
		return
	}
	ct := "application/octet-stream"
	switch {
	case strings.HasSuffix(c.Param("path"), ".js"):
		ct = "text/javascript; charset=utf-8"
	case strings.HasSuffix(c.Param("path"), ".json"):
		ct = "application/json; charset=utf-8"
	}
	c.Data(http.StatusOK, ct, body)
}

// stateFor converts stored instances to SSR initial state. Server
// fields ride along; render.ProjectState drops them when the
// descriptor is supplied.
func (a *App) stateFor(instances []ecs.Instance) render.InitialState {
	state := make(render.InitialState, len(instances))
	for _, inst := range instances {
		state[inst.Entity] = inst.Payload
	}
	return state
}

// renderView renders one Vue view through its Sobek engine and
// writes the complete HTML document.
func (a *App) renderView(c *gin.Context, name string, state render.InitialState) error {
	engine, ok := a.engines[name]
	if !ok {
		return fmt.Errorf("notes: no SSR engine for view %q", name)
	}
	view := render.View{
		Name:          name,
		Plugin:        PluginID,
		Scope:         "main",
		Component:     ComponentNote,
		MountSelector: "#app",
		ClientScript:  clientScriptURL(name),
	}
	result, err := engine.Render(c.Request.Context(), render.Request{
		View:       view,
		State:      state,
		Descriptor: a.desc,
	})
	if err != nil {
		return err
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(result.Document(view)))
	return nil
}

// notePersist is the noteHost.persist bridge bound into system
// runtimes. It writes the ECS store (create when new, update when
// the EntityID already exists) and flushes the resulting dirty
// records toward the database.
func (a *App) notePersist(entityID, storageKey string, fields map[string]any) error {
	id, err := entity.Parse(entityID)
	if err != nil {
		return fmt.Errorf("notes: noteHost.persist: %w", err)
	}
	payload := map[string]any{fieldStorageKey: storageKey}
	for _, name := range []string{fieldTitle, fieldBody, fieldUpdatedAt} {
		value, ok := fields[name].(string)
		if !ok {
			return fmt.Errorf("notes: noteHost.persist: field %q is not a string", name)
		}
		payload[name] = value
	}
	if _, err := a.store.Get(id, ComponentNote); err == nil {
		if err := a.store.Update(id, ComponentNote, payload); err != nil {
			return fmt.Errorf("notes: noteHost.persist update: %w", err)
		}
	} else if errors.Is(err, ecs.ErrNotFound) {
		if err := a.store.Create(id, ComponentNote, payload); err != nil {
			return fmt.Errorf("notes: noteHost.persist create: %w", err)
		}
	} else {
		return fmt.Errorf("notes: noteHost.persist lookup: %w", err)
	}
	return a.flushDirty()
}

// noteRemove is the noteHost.remove bridge: it deletes the ECS
// instance (which records a tombstone dirty record) and flushes.
func (a *App) noteRemove(entityID, storageKey string) error {
	id, err := entity.Parse(entityID)
	if err != nil {
		return fmt.Errorf("notes: noteHost.remove: %w", err)
	}
	if err := a.store.Delete(id, ComponentNote); err != nil {
		return fmt.Errorf("notes: noteHost.remove: %w", err)
	}
	return a.flushDirty()
}

// flushDirty drains the ECS store's dirty records and publishes
// them on the DirtyStream. Records published before bind (stream
// still nil) stay buffered and are retried by the next flush; a
// publish failure keeps the records buffered instead of dropping
// them, so the next successful flush replays them idempotently.
func (a *App) flushDirty() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending = append(a.pending, a.store.DrainDirty()...)
	if a.stream == nil || len(a.pending) == 0 {
		return nil
	}
	if err := db.PublishDirtyRecords(a.stream, a.pending); err != nil {
		return fmt.Errorf("notes: publish dirty records: %w", err)
	}
	a.pending = nil
	return nil
}

// systemResult is the JSON the system scripts report back through
// globalThis.__sheidanResult.
type systemResult struct {
	EntityID   string `json:"entityId"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	UpdatedAt  string `json:"updatedAt"`
	StorageKey string `json:"storageKey"`
}

func jsString(v string) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// resultScript wraps a system call so its promise settlement is
// captured synchronously by callSystem: success runs onSuccess
// (which writes globalThis.__sheidanResult), rejection records the
// error on globalThis.__sheidanError. Sobek drains the promise job
// queue when RunString returns, so the globals are settled by the
// time callSystem reads them.
func resultScript(call, onSuccess string) string {
	return fmt.Sprintf(`
		globalThis.__sheidanResult = undefined;
		globalThis.__sheidanError = undefined;
		%s.then(
			%s,
			(e) => { globalThis.__sheidanError = String((e && e.stack) || e); }
		);
	`, call, onSuccess)
}

// noteResultHandler serializes a resolved Note into __sheidanResult.
const noteResultHandler = `(r) => { globalThis.__sheidanResult = JSON.stringify({entityId: r.entityId, title: r.title, body: r.body, updatedAt: r.updatedAt, storageKey: r.storageKey}); }`

func createScript(title, body string) string {
	return resultScript(fmt.Sprintf("CreateNote(new Note(), %s, %s)", jsString(title), jsString(body)), noteResultHandler)
}

// hydrateScript builds a Note instance from a stored instance, with
// its @server storageKey and EntityID, so update/remove run against
// the same server-side state creation derived.
func hydrateScript(inst ecs.Instance) string {
	return fmt.Sprintf(`
		const __note = new Note();
		__note.title = %s;
		__note.body = %s;
		__note.updatedAt = %s;
		__note.storageKey = %s;
		__note.setEntityId(%s);
	`, jsString(stringField(inst.Payload, fieldTitle)), jsString(stringField(inst.Payload, fieldBody)),
		jsString(stringField(inst.Payload, fieldUpdatedAt)), jsString(stringField(inst.Payload, fieldStorageKey)),
		jsString(string(inst.Entity)))
}

func updateScript(inst ecs.Instance, title, body string) string {
	return hydrateScript(inst) + resultScript(fmt.Sprintf("UpdateNote(__note, %s, %s)", jsString(title), jsString(body)), noteResultHandler)
}

func deleteScript(inst ecs.Instance) string {
	return hydrateScript(inst) + resultScript("DeleteNote(__note)", `() => { globalThis.__sheidanResult = "{}"; }`)
}

// callSystem runs one system bundle's exported function on a fresh
// Sobek runtime from the system's pool and returns the reported
// result. Sobek drains the promise job queue when RunString returns,
// so the .then handlers have settled by the time the globals are
// read.
func (a *App) callSystem(ctx context.Context, name, script string) (*systemResult, error) {
	pool, ok := a.pools[name]
	if !ok {
		return nil, fmt.Errorf("notes: no pool for system %q", name)
	}
	vm := pool.Acquire()
	defer func() { _ = pool.Release(vm) }()
	if err := runWithInterrupt(ctx, vm, script, poolTimeout); err != nil {
		return nil, fmt.Errorf("notes: %s: %w", name, err)
	}
	if v := vm.Get("__sheidanError"); v != nil && !sobek.IsUndefined(v) && !sobek.IsNull(v) {
		return nil, fmt.Errorf("notes: %s: %s", name, v.String())
	}
	resultValue := vm.Get("__sheidanResult")
	if resultValue == nil || sobek.IsUndefined(resultValue) || sobek.IsNull(resultValue) {
		return nil, fmt.Errorf("notes: %s did not settle", name)
	}
	var out systemResult
	if err := json.Unmarshal([]byte(resultValue.String()), &out); err != nil {
		return nil, fmt.Errorf("notes: %s: decode result: %w", name, err)
	}
	return &out, nil
}

type systemInterrupt struct{}

// runWithInterrupt runs script on vm, interrupting after timeout or
// when ctx is done. The interrupt marker distinguishes a timeout
// from a context cancellation.
func runWithInterrupt(ctx context.Context, vm *sobek.Runtime, script string, timeout time.Duration) error {
	timer := time.AfterFunc(timeout, func() { vm.Interrupt(&systemInterrupt{}) })
	done := make(chan struct{})
	var watchDone chan struct{}
	if ctx != nil {
		watchDone = make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-ctx.Done():
				vm.Interrupt(ctx.Err())
			case <-done:
			}
		}()
	}
	_, err := vm.RunString(script)
	close(done)
	if watchDone != nil {
		<-watchDone
	}
	timer.Stop()
	if err != nil {
		var interrupted *sobek.InterruptedError
		if errors.As(err, &interrupted) {
			if _, ok := interrupted.Value().(*systemInterrupt); ok {
				return fmt.Errorf("notes: system execution timed out after %s", timeout)
			}
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	return err
}
