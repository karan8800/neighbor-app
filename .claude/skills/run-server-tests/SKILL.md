---
name: run-server-tests
description: How to run the NeighborDoor Go test suite on Karan's Windows PC (disposable PostGIS in Docker, race tests in a Linux Go container, known pitfalls). Use whenever server tests must be run.
---

# Running the Go server tests

The integration tests DROP and recreate the `public` schema. **Never point them at production (Neon).**

## 1. Start Docker and a disposable PostGIS

Docker Desktop lives at `%LOCALAPPDATA%\Programs\DockerDesktop\Docker Desktop.exe` (not Program Files) and is
often stopped. Start it, then:

```bash
docker start nd-testdb 2>/dev/null || docker run -d --name nd-testdb -e POSTGRES_PASSWORD=test \
  -e POSTGRES_DB=neighbor_test -p 127.0.0.1:15432:5432 postgis/postgis:16-3.4
docker network create nd-net 2>/dev/null; docker network connect nd-net nd-testdb 2>/dev/null
```

Pitfalls seen before:
- The host port is **15432**. Windows on Karan's PC refuses 55432 ("access permissions": it is inside a
  reserved port range), so do not go back to it.
- Wait for `PostgreSQL init process complete` in `docker logs nd-testdb` on a new container, and do **not** run
  `CREATE EXTENSION postgis` yourself: the image does it, and racing it crashes the init.
- Use `127.0.0.1`, not `localhost` (localhost resolves to IPv6 `::1` and the port is IPv4 only).

## 2. Quick run on Windows (no race detector)

```bash
cd server && TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:15432/neighbor_test?sslmode=disable" \
  go test -mod=readonly -count=1 -run 'TestName' -v ./internal/app/
```

`-race` needs cgo/gcc, which this PC doesn't have.

## 3. Full suite exactly like CI (Go 1.24.7, -race, Linux)

```bash
MSYS_NO_PATHCONV=1 docker run --rm --network nd-net -v "$(pwd -W):/src" -v nd-gomod:/go/pkg/mod -w /src/server \
  -e TEST_DATABASE_URL="postgres://postgres:test@nd-testdb:5432/neighbor_test?sslmode=disable" golang:1.24.7 \
  sh -c 'go vet -mod=readonly ./... && go test -mod=readonly -race -count=1 -timeout 30m -json ./... > /tmp/r.json; echo exit=$?;
         grep "\"Action\":\"fail\"" /tmp/r.json | grep -o "\"Test\":\"[^\"]*\"" | sort -u;
         grep "\"Action\":\"skip\"" /tmp/r.json'
```

Run it from the repo root in the background (about 5 minutes). Package-level "skip" lines for packages without
test files (`cmd/api`, `cmd/loadtest`, `internal/db`) are fine; any **test** skip or fail is not.

Python isn't installed on this PC, so `tools/check_release.py` runs only in GitHub CI.
