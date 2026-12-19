# Portal & Service Ecosystem --- Architecture and Development Path

**Status:** Initial architecture draft\
**Date:** 2026-11-04

## 1. Architectural goal

Build a decentralized, event-driven service ecosystem in which
independently deployable services expose capabilities and communicate
without routing all traffic through `Portal.Server`.

`Portal.Server` is the user-facing application layer. It provides a
unified interface to the available services, but it is not the central
message dispatcher and is not a prerequisite for service-to-service
communication.

The architectural principle is:

> Services announce what they can do. Kafka distributes events.
> Interested services independently react. Portal never talks to Cocaine:
> it learns which services are available, and their UI URLs, from the
> ServiceDirectory API.

## 2. Architectural boundaries

  -----------------------------------------------------------------------
  Component                           Responsibility
  ----------------------------------- -----------------------------------
  **Portal.Server**                   User-facing API,
                                      authentication/authorization, UI
                                      integration, capability
                                      presentation and user-level
                                      workflows

  **Kafka**                           Decentralized asynchronous event
                                      and command distribution

  **Service Registry / local          Current view of service instances,
  projections**                       availability and capabilities

  **Individual services**             Own their business logic, data and
                                      lifecycle; independently produce
                                      and consume Kafka messages

  **gRPC**                            Direct synchronous
                                      service-to-service requests where
                                      an immediate response is required

  **Storage infrastructure**          Persistent files, indexes, vector
                                      data and service-owned state
  -----------------------------------------------------------------------

### Portal.Server

Portal is responsible for presenting the service ecosystem to clients.

It should: - Expose a unified client-facing API. - Discover available
services, their tasks and UI URLs from the ServiceDirectory API
(`GET /v1/services`). - Dynamically expose available tasks and service
UIs. - Coordinate user-facing workflows where coordination is genuinely
needed. - Obtain processing state from the services themselves through
their APIs.

It should not: - Connect to Kafka or Cocaine. - Dispatch every
service-to-service message. - Be required for services to communicate. -
Own the business logic of individual services. - Be the authoritative
owner of every service's availability.

Portal is one participant in the ecosystem, not its central transport
layer.

### Kafka

Kafka is the shared asynchronous communication backbone.

It should: - Distribute events to all interested consumer groups. -
Allow services to publish and consume independently. - Support
asynchronous commands where appropriate. - Decouple producers from
consumers. - Allow new consumers to react to existing event streams
without changing producers.

Kafka is not a general-purpose synchronous RPC mechanism. Use direct
service APIs when a caller needs an immediate result.

### Individual services

Each service: - Owns its implementation and business responsibilities. -
Publishes events when relevant state changes occur. - Consumes events
relevant to its responsibilities. - Can communicate with other services
through direct APIs when appropriate. - Does not need to know that
Portal exists.

## 3. Service discovery through heartbeat events

Discovery is push-based. Nobody periodically calls every service to ask
whether it is alive or requests individual capabilities to discover them.
Cocaine carries discovery between services only; Portal gets the result
through ServiceDirectory (see below).

Each service periodically publishes a `ServiceHeartbeat` event
to Kafka. Every heartbeat contains the service identity and the complete
capability descriptor set currently offered by that instance, not a delta.

### Heartbeat contract

Illustrative heartbeat payload in protobuf JSON (the transport topic identifies
the event type):

``` json
{
  "serviceId": "llm-service",
  "instanceId": "instance-7f31",
  "timestamp": "2026-11-04T19:00:00Z",
  "availableTasks": [
    "text.generate",
    "text.summarize",
    "embeddings.generate"
  ],
  "intervalSeconds": 5,
  "capabilities": [
    {
      "name": "example.text",
      "view": {
        "version": 1,
        "kind": "link",
        "url": "https://llm.example/ui"
      }
    }
  ],
  "uiUrl": "https://llm.example/ui",
  "endpoint": "grpc://llm-7f31.internal:9090"
}
```

`uiUrl` is optional: an absolute http(s) URL of the service's UI, if it
exposes one. `endpoint` is optional: the absolute URL
(`scheme://host[:port]`, no credentials) where other services call this
instance directly. The authoritative schema is the
[protobuf contract](../cocaine/contracts/proto/dmp/discovery/v1/discovery.proto).

### Identity

Keep logical service identity separate from process/instance identity:

-   `serviceId`: identifies the logical service, for example
    `llm-service`.
-   `instanceId`: identifies one running instance of that service.

This supports multiple instances of the same service and lets consumers
track them independently.

### Capability catalogue

`capabilities` contains service-owned descriptors identified by stable,
namespaced names. Each heartbeat replaces the instance's previous descriptor
set; an empty or absent set clears it. `availableTasks` is a separate legacy
list and is not converted into descriptors.

Cocaine's `Registry.Watch` automatically maintains a local catalogue from
heartbeats and lifecycle events. Consumers enumerate distinct descriptors
advertised by available instances with `Registry.Capabilities()` without
knowing names in advance, and inspect providers with `Registry.Instances()`.
The latter also includes instances with no descriptors and unavailable
instances. `Registry.ByCapability(name)` is an optional provider filter, not a
discovery request. ServiceDirectory enumerates the instance projection and
exposes aggregated descriptors to Portal, without exposing endpoints.
See the [capability and view contract](../cocaine/README.md#capability-and-view-contract)
for descriptor and compatibility details.

Each registry is an eventually consistent local projection: it starts empty
and can lag or miss events. No consumer query triggers a refresh.

### Discovery lifecycle

1.  A service starts.
2.  It publishes a `ServiceHeartbeat`.
3.  Cocaine registries used by interested services and ServiceDirectory
    consume the event and add or update the instance in their local projections.
4.  The service periodically publishes another heartbeat.
5.  Registries refresh the instance's last-seen time and replace its
    capability snapshot.
6.  If heartbeats stop, each registry marks the instance unavailable after
    three advertised heartbeat intervals.
7.  On graceful shutdown, the service may publish an explicit
    `ServiceUnregistered` event to accelerate removal.

The heartbeat is the normal discovery and liveness mechanism. A separate
registration handshake is not required: starting to heartbeat is how a
service is hot-loaded, and stopping (or `ServiceUnregistered`) is how it
is unloaded. Consumers can react to these transitions through Cocaine's
registry callbacks.

### Initial timing assumptions

These are starting values to validate under real deployment conditions:

  Setting                                 Initial value
  --------------------- -------------------------------
  Heartbeat interval                          5 seconds
  Unavailable timeout                        15 seconds
  Graceful shutdown       Publish `ServiceUnregistered`

Do not treat a missed heartbeat as proof that a service has permanently
disappeared. Mark it unavailable and allow a later heartbeat to restore
availability.

### Who consumes heartbeats?

Any service or infrastructure component may independently maintain a
projection. Portal is not one of them:

-   ServiceDirectory: serves the available-services list, including UI
    URLs, to Portal over HTTP. It only consumes; it dispatches nothing.
-   Monitoring: service health and availability.
-   Scheduler: service selection or workload placement.
-   Registry component: an optional shared authoritative view, if one
    becomes necessary.

Do not introduce a central registry service merely to forward heartbeat
messages. Start with independent consumers and add a shared registry
only if a concrete requirement justifies it.

## 4. Kafka consumer-group semantics

Multiple independent services must be able to react to the same event.

For example, `DocumentUploaded` may be consumed by: -
`data-processing-service` - `index-service` - `service-directory` -
`monitoring`

Each logical consumer uses its own Kafka consumer group. Each group
receives the event independently.

Within one consumer group, Kafka distributes partitions among instances
of that group. This is useful for scaling multiple instances of the same
service.

Do not put unrelated services in the same consumer group if each service
must receive every event.

## 5. Example: document upload and processing

Assume the ecosystem contains:

-   File Service
-   Data Processing Service
-   Index Service
-   Two LLM Services
-   Print Service
-   Portal.Server

### Upload flow

1.  A client requests an upload through Portal.
2.  Portal calls the File Service through its synchronous API (via the
    authenticating gateway).
3.  File Service persists the document.
4.  File Service publishes `DocumentUploaded`.
5.  Data Processing Service consumes `DocumentUploaded`.
6.  Data Processing Service retrieves the document from File Service
    through its API.
7.  It extracts and transforms the content.
8.  It generates or requests embeddings and writes the resulting data to
    vector storage.
9.  It publishes `DocumentContentProcessed` when processing completes.
10. Index Service independently consumes `DocumentUploaded` and updates
    its document index.
11. Index Service may also consume `DocumentContentProcessed` if it
    needs the transformed content.
12. Portal reads processing state from the services' APIs; it does not
    consume events.

File Service does not need to know about Data Processing Service or
Index Service. The consumers do not need to know about each other.

### Read flow

If Index Service needs a document's contents immediately, it calls File
Service directly through gRPC (or another synchronous service API). It
does not need to publish a Kafka event and wait for a response.

### LLM flow

LLM services can publish generated-data events independently. Other
interested services consume those events. Portal does not need to relay
them.

## 6. Events, commands and queries

Keep message intent explicit.

  -----------------------------------------------------------------------
  Message type            Meaning                 Typical transport
  ----------------------- ----------------------- -----------------------
  **Event**               Something has happened  Kafka

  **Command**             Someone requests that   Kafka for asynchronous
                          work be performed       work; gRPC for
                                                  synchronous work

  **Query**               Someone requests        gRPC or another
                          existing information    synchronous API
  -----------------------------------------------------------------------

Examples:

  Message                      Type
  ---------------------------- ---------
  `DocumentUploaded`           Event
  `DocumentContentProcessed`   Event
  `DocumentIndexed`            Event
  `GenerateEmbeddings`         Command
  `RebuildIndex`               Command
  `GetDocumentContent`         Query
  `GetDocumentMetadata`        Query

An event describes a fact that has already happened. A command expresses
an intention and should have a clearly defined responsible consumer.

Avoid using Kafka as generic request/response RPC. For asynchronous
commands, publish completion or failure events and correlate them with
the originating request.

## 7. Reliability and contract considerations

These concerns should be addressed before the system is considered
production-ready:

-   **Duplicate delivery:** Design consumers to be idempotent. Typical
    Kafka processing is at-least-once, so duplicate handling is
    required.
-   **Correlation IDs:** Carry a correlation ID across events and
    commands belonging to the same workflow.
-   **Event IDs:** Give each event a stable unique identifier for
    deduplication and tracing.
-   **Schema evolution:** Version and evolve event contracts compatibly.
    Avoid coupling every service to a shared implementation library;
    share schemas/contracts instead.
-   **Partitioning:** Choose keys that preserve ordering where needed,
    such as a document ID for document lifecycle events.
-   **Retries and dead-letter handling:** Define retry policies and a
    dead-letter strategy for poison messages.
-   **Observability:** Include structured logs, trace/correlation
    context, consumer lag and processing-failure metrics.
-   **Availability semantics:** Distinguish process liveness from task
    availability. A service can be alive while a particular capability
    is unavailable.
-   **Endpoint information:** If Portal must invoke a discovered
    capability, the service announcement or a separate service
    description must eventually provide a resolvable endpoint or routing
    mechanism. Do not assume `serviceId` alone is sufficient to make a
    direct connection. Heartbeats carry an optional service-to-service
    `endpoint` (never exposed to Portal) next to the optional `uiUrl`.

## 8. Development path

Implement the architecture incrementally. Avoid building a
general-purpose platform before validating the basic communication
model.

### Phase 1 --- Define contracts and boundaries

-   [ ] Define service identity: `serviceId` and `instanceId`.
-   [ ] Define the initial `ServiceHeartbeat` schema.
-   [ ] Define capability naming conventions.
-   [ ] Define event envelope fields: event ID, event type, timestamp,
    correlation ID and schema version.
-   [ ] Define initial Kafka topic and consumer-group conventions.
-   [x] Decide how service endpoints are advertised and resolved for
    direct calls (heartbeat `endpoint`, `Registry.Resolve`).
-   [ ] Document which interactions use Kafka and which use gRPC.

**Deliverable:** A small, versioned set of messaging contracts and
architecture decisions.

### Phase 2 --- Prove decentralized messaging

-   [ ] Start Kafka locally.
-   [ ] Implement two independent test services.
-   [ ] Publish one test event from the first service.
-   [ ] Consume it independently from both services.
-   [ ] Verify that separate consumer groups each receive the event.
-   [ ] Verify that multiple instances in one group share partition
    work.
-   [ ] Test consumer restart and event replay behavior.

**Deliverable:** A working demonstration that Kafka distributes events
without Portal mediation.

### Phase 3 --- Implement service heartbeat discovery

-   [ ] Implement periodic heartbeat publication in a service.
-   [ ] Include service ID, instance ID, timestamp, available tasks and the
    complete capability descriptor set in every heartbeat.
-   [ ] Implement graceful `ServiceUnregistered` publication.
-   [ ] Implement the ServiceDirectory consumer and its
    `GET /v1/services` API for Portal.
-   [ ] Maintain a local service-instance projection and enumerate its
    capability catalogue without requiring capability names.
-   [ ] Implement heartbeat expiration and recovery after a service
    returns.
-   [ ] Test multiple instances of one logical service.
-   [ ] Test capability changes while a service is running.

**Deliverable:** Portal can dynamically discover available services,
capabilities and UI URLs through ServiceDirectory without polling them
and without connecting to Cocaine.

### Phase 4 --- Establish service communication

-   [ ] Define service API contracts for synchronous operations.
-   [ ] Implement direct gRPC communication where an immediate result is
    required.
-   [ ] Keep Kafka consumers and producers inside service integration
    boundaries.
-   [ ] Verify that services continue to communicate when Portal is
    stopped.
-   [ ] Verify that a new consumer can be added without changing
    existing producers.

**Deliverable:** Independent services using Kafka and direct APIs
without Portal as an intermediary.

### Phase 5 --- Implement the document workflow

-   [ ] Implement document upload in File Service.
-   [ ] Publish `DocumentUploaded` after successful persistence.
-   [ ] Implement Data Processing Service consumption.
-   [ ] Retrieve document contents through File Service API.
-   [ ] Extract and transform content.
-   [ ] Store embeddings in vector storage.
-   [ ] Publish processing completion/failure events.
-   [ ] Implement Index Service consumption and index updates.
-   [ ] Add correlation IDs and idempotent processing.
-   [ ] Expose processing state through service APIs that Portal reads.

**Deliverable:** An end-to-end asynchronous document-processing
workflow.

### Phase 6 --- Dynamic Portal integration

-   [ ] Consume the ServiceDirectory API.
-   [ ] Expose currently available capabilities through the Portal API.
-   [ ] Present supported capability views as links to service-owned UIs.
-   [ ] Handle unavailable services and capabilities.
-   [ ] Support multiple instances of a capability.
-   [ ] Keep service-specific business logic outside Portal.

**Deliverable:** Portal dynamically presents links to service-owned capability
views. Services handle their own capability invocation.

### Phase 7 --- Production hardening

-   [ ] Define retry and dead-letter policies.
-   [ ] Validate schema compatibility.
-   [ ] Add metrics for consumer lag, processing duration and failures.
-   [ ] Add distributed tracing and correlation propagation.
-   [ ] Test broker outages and service restarts.
-   [ ] Test duplicate and out-of-order event handling.
-   [ ] Define authentication and authorization for Kafka and service
    APIs.
-   [ ] Validate partition counts, replication and retention policies.
-   [ ] Document deployment, configuration and operational procedures.

**Deliverable:** A resilient, observable and deployable service
ecosystem.

## 9. Decisions intentionally left open

These should be decided when implementation requirements become
concrete:

1.  ~~Whether discovery is a Portal-local projection or a dedicated
    component~~ Decided: Portal never talks to Cocaine; ServiceDirectory
    is the single bridge.
2.  ~~Whether service endpoints are included in heartbeats or resolved
    through a separate service description~~ Decided: heartbeats carry an
    optional `endpoint`; `Registry.Resolve(task)` returns it.
3.  How service-to-service consumers select among capability providers.
4.  Whether asynchronous commands use dedicated command topics or a
    shared topic with explicit routing metadata.
5.  Which event schema format and compatibility policy to adopt.
6.  Whether workflow orchestration is implemented in Portal for
    user-facing workflows or in dedicated workflow-owning services for
    longer-running domain processes.

## 10. Core architectural principles

1.  Portal is the user-facing interface, not the central dispatcher.
2.  Kafka is a decentralized event backbone shared by all services.
3.  Every service can independently publish and consume events.
4.  One event can be consumed by multiple independent consumer groups.
5.  Services own their capabilities, business logic and data.
6.  Capability discovery is driven by pushed heartbeats, not polling or
    per-capability requests. Portal receives the result from ServiceDirectory,
    never from Cocaine.
7.  Every heartbeat advertises the instance's complete capability descriptor
    set. Cocaine maintains the catalogue automatically; consumers enumerate it
    without names and may optionally filter by name.
8.  Use direct APIs for synchronous queries and operations requiring
    immediate responses.
9.  Do not introduce central components without a concrete
    responsibility that requires them.

Cocaine is the plugin seam: services are hot-loaded and unloaded by
starting and stopping their heartbeats. The target is a service
ecosystem in which Portal can disappear temporarily without stopping communication and processing between
independent services.
