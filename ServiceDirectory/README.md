# ServiceDirectory

Serves Portal the list of services that are currently available, built from
Cocaine heartbeats. Portal never talks to Cocaine; this service is the only
bridge, and it only consumes.

`GET /v1/services` returns one entry per logical service with at least one
available instance:

```json
[{"serviceId": "llm", "tasks": ["text.generate"], "uiUrl": "https://llm.example/ui", "instances": 2}]
```

New services can also advertise `capabilities`, for example:

```json
[{"serviceId":"greeting","tasks":[],"instances":1,"capabilities":[{"name":"example.greeting","view":{"version":1,"kind":"link","url":"https://greeting.example/ui"}}]}]
```

The directory enumerates Cocaine's heartbeat-maintained instance projection
without looking up names. Each heartbeat replaces the complete descriptor set
for its instance; the directory does not initiate capability discovery. It
unions descriptors from available instances, removing duplicates but retaining
distinct views for the same name. It does not expose instance endpoints or
interpret capability semantics. Cocaine consumers can enumerate distinct
descriptors with `Registry.Capabilities()` or inspect providers with
`Registry.Instances()`. See the
[capability contract](../cocaine/README.md#capability-and-view-contract).
`uiUrl` is omitted when no available instance advertises a valid http(s) UI URL.
Services appear and disappear as they start, stop or miss heartbeats; no
configuration change is needed.

## Running

```sh
cp .env.example .env   # once; then edit
go run ./cmd/servicedirectory
```

Settings are read from `.env` in the working directory; variables already set
in the environment take precedence.

| Variable | Default | Meaning |
| --- | --- | --- |
| `DIRECTORY_KAFKA_BROKERS` | required | Comma-separated Kafka brokers |
| `DIRECTORY_LISTEN_ADDRESS` | `127.0.0.1:8090` | HTTP listen address |

The API does no authentication. Expose it only through the ingress or gateway
that authenticates Portal users, and keep the listener off public interfaces.
