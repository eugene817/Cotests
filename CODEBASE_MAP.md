# Cotests Codebase Map

A quick reference for navigating the repository. For current delivery status and
backlog see [ROADMAP.md](ROADMAP.md), API contracts: [HTTP_API.md](HTTP_API.md),
UI backlog: [FRONTEND_TODO.md](FRONTEND_TODO.md), deployment: [RELEASE.md](RELEASE.md),
and sandbox research: [JUDGE_RESEARCH.md](JUDGE_RESEARCH.md).

---

## Where to Look First

### 1. Server & HTTP (`internal/server/`)
Each file owns a single HTTP domain:
- `router.go` — Chi router setup, middleware wiring, `/static` and `/live` handlers.
- `security.go` — `RequestProtection` middleware: Origin check, HMAC-signed CSRF validation, and route-specific body size caps (`MaxBytesReader`).
- `auth.go` — `AuthMiddleware`, session cookie lookup, and actor injection into request context.
- `handlers.go`, `pages.go` — Base HTML pages (home, login, register) and `PageData` model.
- `public.go` — Public contest and participant browsing pages (`/contests`, `/contests/{id}`, `/contests/{id}/assignments/{aid}`).
- `public_submissions.go` — Participant solution submission (paste/file) and submission history/inspection pages (`/submissions`, `/submissions/{id}`).
- `admin.go` — Organizer/admin HTML pages for contest and series management.
- `problems.go` — Organizer/admin HTML pages for problem and revision authoring.
- **JSON API (`/api/v1`):**
  - `api.go` — Central `/api/v1` route registration and shared helpers (`endpoint`, `jsonResponse`, `apiError`, `decodeJSON`, `pagination`, `upload`).
  - `api_contests.go` — Contest, membership, series, ordering, and task assignment endpoints.
  - `api_problems.go` — Problem, draft, revision, test case, PDF upload, and ZIP import endpoints.
  - `submissions.go` — Source submission, submission history, source download, and ranking placeholder endpoints.
  - `accounts.go` — User profile (`/me`), password change, session management, and recovery endpoints.
  - `administration.go` — Contest questions/replies, user quotas, and audit log endpoints.

### 2. Content Domain Logic (`internal/content/`)
- `service.go` — `Service` struct, access errors (`ErrForbidden`, `ErrUnauthorized`, `ErrConflict`), and shared helpers.
- `access.go` — Permission and schedule policies: `ManageContest`, `ManageProblem`, `CanAuthor`, `CanReadSeries`, `CanSubmit`.
- `contests.go` — Membership management, series CRUD, publishing revision assignments (`Assign`), and reordering.
- `files.go` — Revision lifecycle, test case CRUD, PDF upload, two-phase ZIP import (preview/commit), and artifact garbage collection (`Collect`).
- `questions.go` — Private and public contest questions, organizer replies, and deliberate publication.
- `statements.go` — Participant statement retrieval (`Statement`) and authorized artifact access (`Artifact`).

### 3. Submissions & Storage (`internal/submission/`, `internal/artifact/`)
- `internal/submission/service.go` — Immutable source collection, quota enforcement, `Idempotency-Key` fingerprinting, transactional save, and audit logging.
- `internal/artifact/store.go` — Private file store outside the public web tree, random storage keys with SHA-256 verification, per-owner and global storage quotas.
- `internal/importer/tests.go` — Bounded ZIP extraction and flat `.in`/`.out` test pair validation.

### 4. Database Layer (`internal/db/`)
- `db.go` — SQLite (`MaxOpenConns=1`, `foreign_keys=1`) and PostgreSQL connection setup.
- `models.go` — MR 1 entities: users, sessions, contests, series, memberships, problems, revisions, test cases, artifacts, and import previews.
- `mr2.go` — MR 2 entities: submissions, recovery tokens, questions, replies, audit events, and the serialized `Write` transaction helper.
- `contests.go`, `problems.go`, `users.go`, `sessions.go`, `archive.go` — Database queries and mutation helpers.
- `migrations.go`, `migration8.go` — Explicit versioned schema migrations (never modify applied migrations).

### 5. Auth & Accounts (`internal/auth/`, `internal/account/`)
- `internal/auth/` — Password policy validation and bcrypt hashing.
- `internal/account/service.go` — Profile updates, password changes (with session rotation), session revocation, self-disable, and operator-assisted recovery.

### 6. Future Judge (`internal/judge/`)
- `internal/judge/judge.go` — Provisional `Judge` interface and `Noop` placeholder returning `ErrUnavailable`. Implementation is deferred until code cleanup and frontend completion.

---

## How a Submission is Saved
1. The client sends `POST /api/v1/assignments/{id}/submissions` with source code, language, CSRF token, and `Idempotency-Key`.
2. `internal/server/security.go` validates Origin/CSRF and bounds the request body via `MaxBytesReader`.
3. `internal/submission/service.go` verifies participant eligibility and active time windows via `content.CanSubmit`.
4. A SHA-256 request fingerprint `(assignmentID, language, sha256(source))` is computed. Identical retries with the same key return the existing submission; conflicting payloads return `409 Conflict`.
5. The source bytes are written atomically to `internal/artifact/store.go`. If the database transaction fails, the file is removed from disk.
6. `Judge.RequestEvaluation` is invoked. The current `Noop` returns `ErrUnavailable`, leaving the submission in the `saved_not_judged` state.

## How a Statement Reaches a Participant
1. An organizer prepares a problem draft and publishes an immutable revision. A series pins a specific `PublishedRevisionID` rather than following the latest draft.
2. `internal/content/access.go` (`CanReadSeries`) enforces contest visibility, membership, and release schedules.
3. `internal/content/statements.go` (`Statement`, `Artifact`) returns statements, samples, and authorized PDF downloads while excluding hidden tests.
4. Browser UI coverage is currently partial: the public contest view lists series, while task navigation, source submission, and history views remain in [FRONTEND_TODO.md](FRONTEND_TODO.md).

## Quick Verification Commands
```bash
# Run all tests
go test ./...

# Run static analysis
go vet ./...

# Build single binary
go build -o cotests .
```
