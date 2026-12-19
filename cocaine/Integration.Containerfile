FROM golang:1.26 AS build
WORKDIR /src/cocaine
COPY cocaine/go.mod cocaine/go.sum ./
COPY gocore/go.mod gocore/go.sum ../gocore/
RUN go mod download
COPY cocaine/ ./
COPY gocore/ ../gocore/
RUN CGO_ENABLED=0 go test -tags integration -c -o /integration ./kafka

FROM gcr.io/distroless/static:nonroot
COPY --from=build /integration /integration
ENTRYPOINT ["/integration", "-test.v", "-test.timeout=4m"]
