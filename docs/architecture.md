## Architecture

Sheidan is a full-stack Entity-Component-System (ECS) web framework for
data-intensive infrastructure applications. It pairs a pure-Go host (Gin, Sobek,
NATS, GORM/Turso) with Vue 3 and Pinia for SSR and reactive state
synchronization, enabling engineers to prototype domain logic in TypeScript and
promote hot paths to compile-time Go modules.

### Execution & Rendering Pipeline

 - Unified JS Runtime (Sobek): Vue 3 SSR (@vue/server-renderer) and backend ECS systems run in-process inside pooled sobek.Runtime instances (sync.Pool per request/worker goroutine), eliminating V8 sidecar IPC overhead and enabling zero-copy Go FFI (vm.Set()).
 - Build-Time AST Splitting (esbuild): Compiles .ts and .vue sources into separate Client and Server bundles:
	 - Properties: @sync (SSR-hydrated + delta-synced via Pinia), @server (stripped from client bundle), @client (stubbed during SSR, initialized on mount).
	 - Methods: Labeled blocks (synced:, server:, client:) split unified methods. synced: runs optimistically on the client (with Pinia mutation-ID rollback) and authoritatively on the server; server: compiles to a client-side NATS-backed RPC stub; client: is stripped from the server bundle.
 - Vue as Render Projection: Vue components do not hold authoritative ECS data; they project @sync properties from Pinia stores keyed by canonical EntityID (e.g., urn:dc:iad1:rack-04:srv-12).

### Reactive Scheduling & NATS Nervous System

 - Deployment Topology: Configured via sheidan.yaml (mode: monolith boots an in-process nats-server with DontListen: true; mode: distributed connects to an external Kubernetes NATS/JetStream cluster and toggles gateway, ecs_worker, and persister roles).
 - Stream-Driven Ticks: Replaces global game loops with per-system scheduling:
	 - onDemand: Executes only on RPC/view hydration.
	 - onStream: Triggered by NATS subjects (e.g., telemetry.smartctl.>).
	 - throttled: Conflates high-frequency streams via NATS KV / ring buffers capped at maxHz.
 - Interest-Based Sync: Pinia dynamically subscribes/unsubscribes to wildcard NATS subjects (pinia.sync.<plugin>.<scope>.>) based on active UI viewports.

### Persistence & Profiling

 - Hybrid GORM/Turso Schema: Relational metadata uses standard GORM models. ECS state uses (entity_id, component_type) composite keys with JSONB payloads and schema_version columns.
 - Batched Dirty Flushing: Property setters mark @sync(persist: true) and @server components dirty in Sobek, emitting a DirtyPayload to a durable JetStream stream. A pull consumer executes single-transaction clause.OnConflict upserts (CreateInBatches) and ACKs on commit. Ephemeral telemetry (persist: false) stays in NATS KV/memory.
 - Surgical Go Optimization: System profiler wraps sobek.Callable invocations. Hot TS systems are rewritten as Go functions, compiled into the host binary, and bound to Sobek without altering Vue or Pinia consumers.

### Plugin Specification

Plugins are distributed as standard npm packages (TS/Vue) optionally paired with a Go module registered at build time via `sheidan build` (which generates `internal/plugins/registry_gen.go`).

#### Directory Layout

```text
@org/sheidan-plugin-<name>/
├── sheidan.plugin.yaml      # Manifest, NATS subscriptions, tick policies, capabilities
├── go.mod                   # Optional Go module for native FFI accelerators
├── pkg/accel/               # Go functions exported to Sobek runtime
├── src/
│   ├── components/          # ECS components (@sync, @server, @client)
│   ├── systems/             # TS systems (delegating to Go accelerators if registered)
│   └── ui/                  # Vue 3 components bound to ECS entities
└── migrations/              # Optional SQLite/Turso JSONB expression indexes
```

#### Manifest

`sheidan.plugin.yaml`
```yaml
id: string                   # Unique namespace prefix (e.g., "smartctl")
version: semver
goModule: string             # Optional Go import path (e.g., "https://github.com")
permissions:
  natsPublish: string[]      # Allowed outbound subject patterns
  natsSubscribe: string[]    # Allowed inbound subject patterns
  execTimeoutMs: int         # Sobek interrupt threshold per system invocation (default: 50)
systems:
  - name: string
    entry: string            # TS export path
    goAccel: string          # Optional Go symbol name bound via vm.Set()
    mode: onDemand | onStream | throttled
    subject: string          # Required for onStream / throttled
    maxHz: int               # Required for throttled
```

### Example Plugins

#### Example A: Datacenter Drive Health Monitor (smartctl)

Ingests asynchronous smartctl NDJSON reports across clusters, persists degraded drive states to Turso, and streams alerts to active rack views.

`sheidan.plugin.yaml`
```yaml
id: smartctl
version: 1.2.0
goModule: https://github.com
permissions:
  natsSubscribe: ["telemetry.smartctl.>"]
  natsPublish: ["events.hardware.degraded"]
  execTimeoutMs: 25
systems:
  - name: IngestSmartReport
    entry: ./src/systems/ingest.ts
    goAccel: ParseAndScoreSmartJSON
    mode: onStream
    subject: "telemetry.smartctl.*.*" # <host>.<device>
Use code with caution.
src/components/DriveHealth.ts
typescript
import { Component, sync, server, client } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class DriveHealth {
  @sync({ persist: true }) serial: string = '';
  @sync({ persist: true }) wearLevelPct: number = 0;
  @sync({ persist: true }) status: 'OK' | 'WARN' | 'FAIL' = 'OK';
  @server rawSmartBlob: string = '';
  @client showRawModal: boolean = false;

  acknowledgeAlert(operatorId: string) {
    synced: {
      this.status = 'OK'; // Optimistic UI update
    }
    server: {
      // AST-compiled to NATS RPC; marks component dirty for GORM batch flush
      auditLog.record(this.entityId, operatorId, 'SMART_ACK');
    }
  }
}
```

`pkg/accel/smart.go`
```go
package accel

import (
	"github.com/grafana/sobek"
	"https://github.com"
)

func Register(vm *sobek.Runtime, host sdk.HostAPI) {
	vm.Set("ParseAndScoreSmartJSON", func(raw []byte) map[string]any {
		// Fast zero-reflection JSON parsing & wear threshold scoring in Go
		serial, wear, status := scoreDrivePayload(raw)
		return map[string]any{"serial": serial, "wearLevelPct": wear, "status": status}
	})
}
```

#### Example B: Kubernetes GitOps Repo Onboarding (gitops-onboard)

Provides an on-demand workflow to submit a new service repository, autodiscover cluster/namespace dependencies via Kubernetes APIs, and commit manifests to a GitOps control repo.

`sheidan.plugin.yaml`
```yaml
id: gitops-onboard
version: 0.4.0
goModule: https://github.com
permissions:
  natsPublish: ["gitops.operator.reconcile"]
  execTimeoutMs: 2000
systems:
  - name: DiscoverAndSubmitRepo
    entry: ./src/systems/onboard.ts
    goAccel: AutodiscoverClusterReqs
    mode: onDemand
```

`src/components/RepoOnboarding.ts`
```typescript
import { Component, sync, server, client } from '@sheidan/core';

@Component({ schemaVersion: 1 })
export class RepoOnboarding {
  @sync({ persist: true }) repoUrl: string = '';
  @sync({ persist: true }) targetClusters: string[] = [];
  @sync({ persist: true }) detectedChartDeps: string[] = [];
  @sync({ persist: true }) prUrl: string = '';
  @server gitTokenSecretRef: string = '';
  @client isScanning: boolean = false;

  submitRepository(repoUrl: string, clusters: string[]) {
    client: {
      this.isScanning = true;
    }
    synced: {
      this.repoUrl = repoUrl;
      this.targetClusters = clusters;
    }
    server: {
      // Calls registered Go accelerator to clone/inspect repo & query K8s CRDs
      const discovery = AutodiscoverClusterReqs(repoUrl, clusters, this.gitTokenSecretRef);
      this.detectedChartDeps = discovery.deps;
      this.prUrl = discovery.pullRequestUrl;
      nats.publish('gitops.operator.reconcile', { repoUrl, clusters });
    }
    client: {
      this.isScanning = false;
    }
  }
}
Use code with caution.
pkg/accel/discover.go
go
package accel

import (
	"github.com/grafana/sobek"
	"https://github.com"
)

func Register(vm *sobek.Runtime, host sdk.HostAPI) {
	vm.Set("AutodiscoverClusterReqs", func(repo string, clusters []string, secretRef string) map[string]any {
		// Uses client-go & go-git natively to inspect Helm/Kustomize charts and open GitOps PR
		deps, prURL := inspectAndCreatePR(host.Context(), repo, clusters, secretRef)
		return map[string]any{"deps": deps, "pullRequestUrl": prURL}
	})
}
```
