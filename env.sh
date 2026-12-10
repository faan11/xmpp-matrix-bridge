# Source this file to keep Go caches inside the project: . ./env.sh
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
export GOPATH="$ROOT/.go"
export GOMODCACHE="$ROOT/.go/pkg/mod"
export GOCACHE="$ROOT/.go/cache"
export GOTOOLCHAIN=local
# mautrix-go uses encoding/json/v2.
export GOEXPERIMENT=jsonv2
# Without a C compiler, tests still run with cgo off (the full binary needs it).
command -v "${CC:-gcc}" >/dev/null 2>&1 || export CGO_ENABLED=0
