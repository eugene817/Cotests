# MR 2 backend release rehearsal

Backend B5–B8 covers source collection, account/session lifecycle, private/public
questions, archives, quotas and audit. Browser completion remains tracked in
[FRONTEND_TODO.md](FRONTEND_TODO.md); this is not a declaration of browser MVP readiness.
HTTP contracts are in [HTTP_API.md](HTTP_API.md).

## Runtime and configuration

Build with **Go 1.26.10 or newer**, as pinned by `go.mod`. CI reads this version.
This raises the previous 1.25.7 minimum to include current standard-library fixes.
SQLite remains pure Go/CGO-free; PostgreSQL 17 is the rehearsed optional engine.

Existing DATA_DIR, DATABASE_URL, ARTIFACT_DIR, LISTEN_ADDR, PUBLIC_URL and cookie
configuration remain supported. New positive-integer deployment limits:

| Setting | Default | Meaning |
| --- | --- | --- |
| MAX_SOURCE_BYTES | 1048576 | Exact source byte bound, maximum 10485760 |
| MAX_OWNER_BYTES | 268435456 | One owner's committed artifact metadata, all content/source types |
| MAX_SUBMISSIONS | 10000 | One user's lifetime saved-submission count |

MAX_STORAGE_BYTES remains the global physical artifact limit (default 1 GiB).
Account quota overrides are nullable: null uses the deployment default, zero
blocks new usage. Lowering quotas never removes retained data. The DB write-lock
row serializes admission and sensitive account mutations across both engines.
Continue to run one web process per private artifact directory; PostgreSQL is not
a promise of shared-filesystem multi-instance operation.

Migration 8 adds account/archive columns and submissions, recovery tokens,
questions/replies, audit and the write-lock row. Applied steps 1–7 are unchanged.
Keep backup copies before upgrading. Own sources remain readable after membership
loss; organizers require current authority. Referenced history is protected from
destructive cascades. Archive instead of deleting referenced content.

## Operator recovery and data verification

```bash
./cotests admin recover --email user@example.com
./cotests admin verify-data --artifacts /srv/cotests/artifacts
```

Recovery issues a 15-minute, single-use random token only for an eligible active
account. Deliver it out of band to the account owner. The command acknowledges the
request generically; the HTTP consume endpoint uses generic invalid/expired/used
token feedback. Tokens are hashed at rest, invalidated on reissue/password change/
disable, and never included in audit. The CLI never initiates judging.

`verify-data` opens/migrates the configured database and verifies every artifact's
exact size/SHA-256, then reports artifact bytes and submission/revision/test counts.
Run against a quiescent installation/restored copy. It fails on missing or corrupt
files without repairing data, scheduling evaluation or scanning public static files.

## Consistent backups and restore

Stop all web writers for the DB/artifact capture interval. A DB-only snapshot is
insufficient: source, PDF and test files live in ARTIFACT_DIR. Preserve private
file permissions and keep the deployment configuration needed to identify paths.

### SQLite

1. Stop the process so all DB handles close (including any WAL writer).
2. Copy the database and the complete private artifact directory to the same backup.
   Use SQLite's `.backup` command if any other DB readers/writers remain; keep web
   artifact writes stopped until both captures finish.
3. Restore to new private paths on a clean instance, with the original still stopped.
4. Set DATABASE_URL to the restored SQLite path and ARTIFACT_DIR to the restored files.
5. Run `admin verify-data --artifacts ...`, compare counts/bytes and start the server.
6. Read a retained statement/sample/source and confirm saved-not-judged state.

### PostgreSQL

1. Stop web writers; use matching PostgreSQL tools (17 in the rehearsal).
2. `pg_dump --format=custom --file=cotests.dump "$DATABASE_URL"`, then capture all
   artifact files while writes remain stopped.
3. Restore into a newly created empty database with
   `pg_restore --exit-on-error --no-owner --dbname="$RESTORE_DATABASE_URL" cotests.dump`.
4. Restore artifacts to a new private directory. Point DATABASE_URL/ARTIFACT_DIR
   there, run `admin verify-data`, compare inventory and start the server.
5. Check permissions, retained revision/test/source reads and health/readiness.

Never run two writable installations against the same DB/artifact copy. Retain the
pre-upgrade consistent backup for rollback; do not attempt to downgrade a migrated
database in place. No restart/restore path automatically evaluates old submissions.

## Automated verification

```bash
go test -race ./...
go vet ./...
go build ./...
go mod verify
```

SQLite contracts always run. To include PostgreSQL contracts, migration 7→8 and a
native pg_dump/psql restore into a fresh database:

```bash
COTESTS_TEST_POSTGRES_DSN="postgres://user:pass@localhost:5432/cotests_test?sslmode=disable" \
  go test -race ./...
```

Use only a disposable database/user with CREATE SCHEMA and CREATEDB permissions.
Ordinary integration tests create/drop random schemas. The restore test additionally
creates/drops a random `restore_cotests_test_*` database. Native `pg_dump` and `psql`
must match the server; if unavailable, that native restore case is skipped explicitly.

For a local Docker/OrbStack PostgreSQL service, avoid installing host clients:

```bash
COTESTS_TEST_POSTGRES_DSN="postgres://cotests:cotests_test@localhost:55432/cotests_test?sslmode=disable" \
COTESTS_PG_TOOLS_CONTAINER=cotests-mr2-test \
  go test -race ./...
```

The tools run inside that container on its local port 5432; the Go tests use the
host DSN. CI sets this variable to its PostgreSQL service container ID.

Coverage includes fresh migration/idempotent upgrade, version-5/7 content retention,
parallel identical/conflicting retry admission, file/metadata rollback, source and
owner quotas, schedule boundaries, membership loss, source privacy, question
audiences/publication, password/session rotation, single-use concurrent recovery,
disabled accounts and abuse limits. Existing file tests rehearse crash-orphan/staging
cleanup. Restore tests retain source, published statement/PDF and hidden test bytes,
then deliberately corrupt a copy to verify integrity failure.

## Bounded workload record

Reproduction (not a judging benchmark):

```bash
go test ./tests/submission -run '^$' -bench BenchmarkSaveSource -benchtime=20x
```

2026-10-23, Apple M1 Pro/darwin-arm64, Go 1.26.10, SQLite in memory with real private
file writes/fsync: 20 unique 1024-byte sources, **5.19 ms/op**, **0.20 MB/s**,
**20480 retained source bytes**, approximately 142654 B/op and 1760 allocations/op.
Includes eligibility, immutable file/metadata persistence, retry/quotas, audit and
Noop. Setup/password hashing is outside timing. This small local run is a bounded
correctness/workload observation, not a production concurrency capacity promise.

## Dependency review

The review upgraded pgx from 5.6.0 to 5.9.2 and x/text from 0.38.0 to 0.41.0,
addressing reachable GO-2026-5004, GO-2026-5970 and GO-2026-6629. Binary inspection
also identified old standard-library findings, so the minimum toolchain is now
Go 1.26.10. Module checksums were verified.

```bash
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
go build -o /tmp/cotests-review .
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 -mode=binary /tmp/cotests-review
```

Post-update source/binary scans report zero reachable vulnerabilities. The scanner
reports four additional module advisories whose vulnerable packages/symbols are
not called; this is not a claim that every transitive module has no advisories.
Repeat the review before release and when dependencies/toolchains change.
