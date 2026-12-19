#!/usr/bin/env bash
# Regenerates Go bindings. Requires protoc and protoc-gen-go on PATH.
set -euo pipefail
cd "$(dirname "$0")/.."
protoc -I contracts/proto --go_out=. --go_opt=module=cocaine \
  contracts/proto/dmp/discovery/v1/discovery.proto
