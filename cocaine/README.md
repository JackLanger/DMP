# Cocaine

Messaging and service discovery for DMP services. Each package depends only on
the ones above it in this list, and a service imports only what it uses:

| Package | Responsibility | Knows about |
| --- | --- | --- |
| `contracts/proto` | Language-neutral wire schemas (protobuf). Java and other services generate their own bindings from these. | nothing |
| `messaging` | `Event`, `Publisher`, `Subscriber`, `Handler`, plus an in-process `Broker` for tests and single-process use. | nothing |
| `kafka` | `Publisher`/`Subscriber` on Kafka. The only package that imports Kafka. | `messaging` |
| `discovery` | `Registrar` pushes service snapshots; `Registry` automatically maintains a catalogue of live instances. | `messaging`, contracts |

Cocaine is for service-to-service communication and acts as the plugin seam
for hot loading and unloading services. Portal never connects to it: Portal
gets the available services (with optional UI URLs) from
[ServiceDirectory](../ServiceDirectory/README.md).

Discovery is push-based: services periodically publish heartbeats without a
registration handshake or capability-specific request. Each heartbeat carries
the instance's **complete** capability descriptor set, not a delta. An empty
set replaces any previous descriptors with none. Cocaine's `Registry.Watch`
subscribes to these events and automatically maintains its catalogue; consumers
query it rather than initiating discovery. `Registrar.SetCapabilities`
replaces the full set and triggers an immediate heartbeat. `SetTasks` changes
the separate legacy task list.

Each running registry is a local, eventually consistent projection, not a
central authoritative server: it starts empty, learns from heartbeats received
after subscription, and can temporarily lag during delivery failures. Missed
heartbeats make an instance unavailable; a later heartbeat restores it, while
unregistration removes it. No external query is needed to refresh the catalogue.

A service is hot-loaded by starting its `Registrar` and unloaded by stopping
it (or by missing heartbeats). Consumers can react through
`discovery.WithOnChange`, which reports `Available`, `Updated`, `Unavailable`
and `Removed` in order, one at a time. `discovery.WithUIURL` advertises a UI;
consumers drop anything that is not an absolute http(s) URL.

`discovery.WithEndpoint` advertises the absolute URL (`scheme://host[:port]`,
no credentials) at which other services call the instance directly.
`Registry.Resolve(task)` returns an available instance offering the task that
has an endpoint, rotating round-robin, or `ErrNoInstance` (retry later;
instances come and go). `Registry.ByTask` returns all candidates, for callers
that pick their own. Endpoints are service-to-service only: ServiceDirectory
does not expose them to Portal.

```go
inst, err := registry.Resolve("text.generate")
// call inst.Endpoint over gRPC/HTTP; on failure, Resolve again
```

## Capability and view contract

The additive `dmp.discovery.v1` heartbeat field `capabilities` contains
descriptors with a stable, namespaced `name` (for example,
`example.greeting`) and a `view`. Names are case-sensitive discovery tags;
they do not describe an invocation protocol. Services own their API,
authorization, request handling and UI. `Registry.Capabilities()` enumerates
the distinct descriptors advertised by available instances without knowing
names in advance. `Registry.Instances()` enumerates known instances and their
complete descriptors, including unavailable instances and instances with no
descriptors. `Registry.ByCapability(name)` is only an optional filter for
available providers, not the discovery mechanism. Consumers choose and call
candidate providers using the capability's own API and the advertised
service-to-service endpoint. Neither Cocaine nor Portal invokes capabilities.
Legacy `available_tasks`, `ui_url`, `ByTask`, and `Resolve` remain independent
and unchanged.

For example, enumerate descriptors without knowing their names:

```go
import (
    "fmt"

    "cocaine/discovery"
)

func printCapabilities(registry *discovery.Registry) {
    for _, capability := range registry.Capabilities() {
        fmt.Printf("%s (%s)\n", capability.Name, capability.View.URL)
    }
}
```

`Capabilities()` deduplicates identical descriptors, retaining different views
for the same name. Results follow instance order and then descriptor order in
each heartbeat. Use `Instances()` and its `Available` field to associate
descriptors with live providers. `Registry.Catalogue()` remains available for
existing callers that need available providers grouped by instance.
Descriptors with an empty name are ignored.

View version 1 has `version: 1`, `kind: "link"` and an absolute HTTP(S) `url`
without embedded credentials. Portal opens this URL in a separate tab; it does
not load scripts into the Portal origin or interpret capability-specific UI.
The service is responsible for authenticating users and protecting its view and
API. Operators must trust advertised destinations and use HTTPS in production.
An unsupported version/kind or invalid URL must not be exposed as a link.
Multiple capabilities may share a view, and instances of one service may
advertise different views. A descriptor without a usable view still identifies
a candidate provider.

The protobuf v1 schema evolves additively: never reuse field numbers or change
their meaning; consumers ignore unknown fields. Unknown view versions and kinds
are retained as metadata but not rendered. Introduce a new view version for
incompatible exposure semantics; existing version 1 meanings never change.
Older consumers ignore `capabilities`, and newer consumers accept heartbeats
without them as an empty descriptor set (legacy tasks are not converted).
Capability API compatibility is owned by the service; use a new
stable capability name for an incompatible API.

Declare descriptors without registering handlers in Cocaine:

```go
discovery.NewRegistrar(pub, "greeting", nil,
    discovery.WithEndpoint("https://greeting.example"),
    discovery.WithCapabilities(discovery.Capability{
        Name: "example.greeting",
        View: discovery.View{Version: 1, Kind: "link", URL: "https://greeting.example/ui"},
    }))
```

See [`examples/greeting`](examples/greeting) for a runnable service with its
own API and UI. Add descriptors and handlers in the service to add capabilities;
no platform change is needed.

Use a distinct Kafka consumer group id per logical consumer so each receives
every event. Kafka offsets are committed only after the handler succeeds.
Handler errors go to the transport's error handler and the same event is
retried every second until it succeeds or the subscription stops. A permanently
failing event blocks the entire subscription, including its other assigned
partitions, and requires operator intervention. Cancelling leaves the event
uncommitted. On restart, `WithStartAtLatest` can skip it if the group has no
committed offset for that partition; the default starts at the earliest
retained offset. A successful handler can also be called again after a commit
failure or rebalance, so handlers should be idempotent. These guarantees apply
only to events that reached Kafka; publishers may be best-effort. The in-process
broker reports handler failures but does not retry.

## Regenerating contracts

`contracts/generate.sh` (needs `protoc` and `protoc-gen-go`).

## Kafka integration test

The full network suite builds the FileServer JAR, then runs Kafka, FileServer
and test clients on an isolated container network (no host ports). It checks
bidirectional routing, consumer fan-out, discovery and both buffered and
resumable FileServer event flows.

```sh
cd FileServer && ./gradlew bootJar && cd ..
export VERSION="$(cat FileServer/VERSION)"
docker compose -f cocaine/compose.integration.yaml up --build --abort-on-container-exit --exit-code-from integration
docker compose -f cocaine/compose.integration.yaml down --remove-orphans
```

The suite uses disposable container storage. It needs Docker Compose and access
to the image registries; build dependencies are downloaded while images build.
For FileServer's best-effort event contract and failure semantics, see
[FileServer setup](../FileServer/README.md#file-events).

To run only the Go Kafka tests against an existing broker:

```sh
cd cocaine
COCAINE_KAFKA_BROKERS=localhost:9092 go test -tags integration ./kafka
# or copy .env.example to .env and run: go test -tags integration ./kafka
```
