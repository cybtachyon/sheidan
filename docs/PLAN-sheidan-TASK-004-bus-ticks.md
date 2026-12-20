# TASK-004 — Bus and tick scheduling (embedded monolith NATS, interest sync)

**Dependencies:** TASK-001, TASK-003. **Phase:** 2 — Runtime and sync.

## Objective

Implement the NATS nervous system: an embedded `nats-server`
(`DontListen: true`) in `monolith` mode, an external connection in
`distributed` mode, per-system tick policies, and interest-based
subscriptions.

## Scope

- `Bus` interface used by every later task (publish, subscribe with
  wildcard patterns, request/reply for RPC, close). The embedded
  monolith implementation must start/stop cleanly in tests; the
  distributed implementation connects to `config.NATSURL`.
- JetStream: attempt a real JetStream stream for durable dirty payloads
  in monolith mode (file store under the app data dir). If embedded
  JetStream proves impractical in this environment, fall back to a
  durable in-process queue behind the same `DirtyStream` interface and
  record the deviation in the task report and in TASK-016 docs. Do not
  silently pretend an in-memory queue is JetStream.
- Tick scheduler: `onDemand` (run only on RPC/view hydration),
  `onStream` (triggered by a subject), `throttled` (conflate bursts via
  a ring buffer capped at `maxHz`). Validation: `onStream`/`throttled`
  require a subject; `throttled` requires `maxHz > 0`.
- Interest sync: subscription helper for `pinia.sync.<plugin>.<scope>.>`
  subjects; a view subscribing registers interest, unsubscribing removes
  it, and publishers only fan out to active interests. Client-side
  helper generation belongs to TASK-008; this task owns the server side
  and the subject scheme.

## Definition of Done

- `go build ./...`, `go vet ./...`, `go test ./...` pass.
- Tests cover: embedded bus pub/sub round-trip, tick validation,
  throttled conflation (burst collapses to at most `maxHz` executions
  per second window), interest subscribe/unsubscribe fan-out.

## Verification

Run build/vet/test as above. State explicitly whether JetStream is real
or the documented fallback was used.
