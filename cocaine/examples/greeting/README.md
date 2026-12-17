# Greeting reference service

With Kafka and ServiceDirectory running, start this example from `cocaine`:

```sh
COCAINE_KAFKA_BROKERS=localhost:9092 \
GREETING_PUBLIC_URL=http://localhost:8091 \
go run ./examples/greeting
```

`GREETING_PUBLIC_URL` must be reachable by Portal users and consumers; it may
include a reverse-proxy path prefix. `GREETING_LISTEN_ADDRESS` defaults to
`127.0.0.1:8091`. The service advertises `example.greeting`, serves its UI at
`/ui` and its own API at `/api/greeting`. Open the view through Portal after
configuring its directory route, or visit the UI directly. The example is
unauthenticated and is intended for local demonstration, not production.
