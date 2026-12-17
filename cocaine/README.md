# Cocaine

Messaging and service discovery for DMP services. Each package depends only on
the ones above it in this list, and a service imports only what it uses:

| Package | Responsibility | Knows about |
| --- | --- | --- |
| `contracts/proto` | Language-neutral wire schemas (protobuf). Java and other services generate their own bindings from these. | nothing |
| `messaging` | `Event`, `Publisher`, `Subscriber`, `Handler`, plus an in-process `Broker` for tests and single-process use. | nothing |
| `kafka` | `Publisher`/`Subscriber` on Kafka. The only package that imports Kafka. | `messaging` |
| `discovery` | `Registrar` (a service announces itself and its tasks) and `Registry` (a consumer-owned projection of live instances). | `messaging`, contracts |

Cocaine is for service-to-service communication and acts as the plugin seam
for hot loading and unloading services. Portal never connects to it: Portal
gets the available services (with optional UI URLs) from
[ServiceDirectory](../ServiceDirectory/README.md).

The producer only calls `Publish`; each consumer passes its own `Handler` to
`Subscribe`. Discovery has no registration handshake: a service starts
heartbeating and consumers build their own view. `Registrar.SetTasks` changes
the advertised capabilities at runtime.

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
