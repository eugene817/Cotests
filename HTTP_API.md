# Backend HTTP API — MR 1 and MR 2

Base path: `/api/v1`. JSON keys are snake_case. All timestamps are RFC3339;
authorization compares absolute UTC instants. Nullable metadata stays `null`.
Statements are plain source text, not trusted HTML.

## Session and request protection

Use the existing `/login` and `/logout` forms and the `session_token` cookie.
`GET /api/v1/csrf` works anonymously or authenticated and returns
`{"csrf_token":"..."}`, setting the CSRF cookie when necessary. Obtain a new
token after login/logout, session rotation or server restart. Tokens are HMAC
signed with a per-process secret and bound to the presented session cookie.

Send both cookies and `X-CSRF-Token` on **every mutation**. JSON bodies require
`Content-Type: application/json`; unknown fields and additional JSON values fail.
PDF/ZIP uploads require `multipart/form-data` with exactly one `file` part and
the CSRF header. The header avoids parsing multipart before authorization.
Same-origin requests may omit Origin; an explicitly different Origin is rejected.
`PUBLIC_URL` is the authoritative origin behind a proxy; forwarded headers are
not trusted for authorization or rate-limit addresses.

## Responses

Reads and creations return 200 plus an object/array; bodyless mutations return
204. Lists are arrays with `limit=1..100` (default 50), `offset=0..` and stable
ordering: descending ID for contests/problems, ascending position for series,
assignments/tests, descending number for revisions, ascending ID for members.
Related ORM objects, password hashes and private storage keys are never serialized.

Errors have this form:

```json
{"error":{"code":"forbidden","message":"Access denied"}}
```

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | validation | Invalid fields, JSON, ZIP or pagination |
| 401 | unauthorized | Session required |
| 403 | forbidden | Missing permission or invalid CSRF/origin |
| 404 | not_found | Missing resource or mismatched parent ID |
| 409 | conflict | Immutable revision, duplicate identity/position, expired import or storage quota |
| 413 | too_large | Request or individual artifact exceeds its byte limit |
| 429 | rate_limit | Account operation/authentication budget exhausted |
| 503 | unavailable | Judging, ranking or rejudge is unavailable |
| 500 | internal | Operational failure, details only in server log |

## Inputs and routes

PUT replaces the listed editable fields; omitted optional fields become null or
empty. IDs, ownership, revision state/number and file references are server-owned.
They cannot be changed by adding JSON fields.

| Routes | Input / response |
| --- | --- |
| `GET, POST /contests` | POST: `title, description?, visibility` (`draft`/`published`), `start_at?, end_at?`. Admin creates. Returns contest. |
| `GET, PUT, DELETE /contests/{id}` | PUT: same fields. Manager updates, admin deletes. Discovery of published schedules is public. |
| `GET, PUT /contests/{id}/members` | PUT: `user_id, role` (`organizer`/`participant`). Returns 204. Only admin changes organizer membership. |
| `DELETE /contests/{id}/members/{userID}` | Revoke membership, 204. |
| `GET, POST /contests/{id}/series` | POST: `title, position, start_at?, end_at?, release_at?`. Returns series. Public list contains schedule metadata only. |
| `PUT /contests/{id}/series/order` | `{"ids":[3,1,2]}`: complete set exactly once, 204. |
| `PUT, DELETE /series/{id}` | PUT: same fields as series creation. |
| `GET, POST /series/{id}/problems` | POST: `revision_id, code, position`. Returns assignment. GET requires released-content access or management. |
| `DELETE /series/{id}/problems/{assignmentID}` | Remove only the assignment belonging to this series. |
| `PUT /series/{id}/problems/order` | Complete assignment IDs exactly once, 204. |
| `GET, POST /problems` | POST: `title, code, statement?, languages?, checker?`. Returns `{problem, revision}`. Library list is scoped to the author; admin sees all. |
| `GET, PUT /problems/{id}` | PUT: `title, code`. No ownership transfer. |
| `GET, POST /problems/{id}/revisions` | POST without body creates the next draft, copying latest metadata and test references. Returns revision. |
| `GET, PUT /revisions/{id}` | PUT: `statement, languages, checker?, time_limit_millis?, memory_limit_kib?`. Returns revision. |
| `POST /revisions/{id}/publish` | No body, 204. Requires nonempty statement or PDF. |
| `GET, POST /revisions/{id}/tests` | POST: `position, is_sample?, input, output, points?, time_limit_override_millis?`. Returns test with private artifact IDs. |
| `PUT, DELETE /revisions/{id}/tests/{testID}` | PUT: same test fields; replacement bytes get new immutable artifacts. |
| `POST /revisions/{id}/pdf` | Multipart PDF upload/replacement; returns artifact metadata. |
| `POST /revisions/{id}/imports` | Multipart flat `.in`/`.out` ZIP; returns `{id, expires_at, tests:[{name,input_bytes,output_bytes}]}` without inserting tests. |
| `POST /revisions/{id}/imports/{previewID}/commit` | No body, 204. Appends hidden tests in filename order. Repeating a committed preview on an editable revision succeeds without duplicates. |
| `GET /assignments/{id}` | Participant statement projection, described below. |
| `GET /artifacts/{id}` | Authorized attachment, GET range requests, `private, no-store`, `nosniff`. |
| `POST /artifacts/gc` | Admin only, returns `{"removed":N}`. |

`languages` is an array of up to 100 distinct nonempty identifiers (up to 100 bytes
each). Revision responses expose `language_metadata` as its stored JSON **string**
for compatibility with the existing model; e.g. `"[\"cpp\",\"python\"]"`.
The checker identifier is metadata only (up to 200 bytes). Limits must be positive,
points non-negative; positions are zero-based non-negative integers.
Titles: up to 300 bytes; problem/assignment codes: up to 64; statement: 512 KiB.

Example participant response:

```json
{
  "assignment_id": 1,
  "revision_id": 2,
  "title": "Sum",
  "code": "A",
  "statement": "Add two integers.",
  "pdf_artifact_id": null,
  "time_limit_millis": 1000,
  "memory_limit_kib": 65536,
  "language_metadata": "[\"cpp\"]",
  "samples": [{"position":0,"input_artifact_id":3,"output_artifact_id":4}]
}
```

This projection has no hidden-test IDs, checker configuration, scores or verdicts.
Artifact authorization is checked again when downloading; removal of membership
or a later release date immediately removes participant access to file URLs.

## Persistence and deployment

Migration 6 adds memberships, series dates and persistent import previews.
Migration 7 scopes assignment-code uniqueness to each series (different rounds
can both use `A`) without changing content. Existing series dates are
null; contest start still gates participant statement release.

`MAX_ARTIFACT_BYTES` defaults to 10 MiB; `MAX_IMPORT_BYTES` to 50 MiB compressed
and decompressed; `MAX_IMPORT_FILES` to 100 archive entries; `MAX_STORAGE_BYTES`
to 1 GiB. Upload limits cannot exceed 512 MiB or 10000 entries. JSON/form requests
have a 1 MiB cap; multipart envelopes get 64 KiB of overhead above their payload
limit. Storage quotas count committed immutable files, including retained previews
and orphans pending collection. Deploy one web process per artifact directory;
quota admission is serialized within that process.

ZIP previews belong to one actor and revision and expire after one hour. A commit
is a single DB transaction; failed operations compensate new files. A crash may
leave unreferenced files. Run the admin GC operation periodically: it expires old
preview references and removes generated files/metadata unreferenced by any
revision, test or retained preview, with a one-hour minimum grace period. It
never removes content merely because its owner account lost membership.

`GET /live` is DB-independent liveness; existing `GET /health` checks DB readiness.
Keep both data and artifacts in backups; the restore rehearsal is MR 2/B8.

## Verification

`tests/server/api_test.go` exercises the complete HTTP author/participant flow.
`tests/content/service_test.go` runs the policy, revision, concurrency, quota
and import contract on SQLite and, with `COTESTS_TEST_POSTGRES_DSN`, PostgreSQL.
CI provisions a disposable PostgreSQL service. The same DSN enables the existing
migration checks; each integration test creates/drops only its random schema.

## MR 2 — Saved submissions

| Routes | Input / response |
| --- | --- |
| `POST /assignments/{id}/submissions` | JSON `language, source`, plus `Idempotency-Key` header. Alternatively multipart with exactly one `file` and `?language=cpp`. Returns submission metadata with `status: "saved_not_judged"`. |
| `GET /submissions` | Current user's history, optionally `?assignment_id=N`; descending ID, usual pagination. |
| `GET /submissions/{id}` | Own submission or authorized organizer/admin inspection. |
| `GET /submissions/{id}/source` | Exact source bytes as `text/plain`, private/no-store/nosniff. `?download=1` makes an attachment named `source.txt`. |
| `GET /contests/{id}/submissions` | Managers only; history scoped to the contest. |
| `GET /admin/submissions` | Admin only; optional `author_id` and `assignment_id` filters. |
| `POST /submissions/{id}/rejudge` | Managers only, always 503/unavailable; no evaluation requested. |
| `GET /contests/{id}/ranking` | Contest members/managers only, always 503/unavailable. |

All lists and detail responses expose IDs, author, pinned assignment/revision,
source artifact ID, language, creation time and `status`. They never expose retry
keys, request fingerprints or storage paths. Verdict, score, runtime, memory and
queue states are absent. There is no submission update/delete route.

`Idempotency-Key` is 1..128 trimmed bytes, unique per user. The fingerprint covers
assignment, language and exact source bytes (no whitespace/newline normalization).
An identical retry returns the original 200 response without another judge call;
different reuse returns 409. Retries remain valid after a schedule closes or
membership is revoked, provided the account is active. New submissions require
participant membership, a published pinned revision, an unarchived problem and
contest, released content and both UTC half-open submission windows. Language is
1..100 trimmed bytes and must match the revision's nonempty language list; an
empty list permits any such identifier without promising an installed compiler.

Own history/source remains readable after membership loss, schedule closure or
archiving. Organizer inspection requires current management authority. Generic
`/artifacts/{id}` does not give participants access to source artifacts; use the
submission source endpoint.

`MAX_SOURCE_BYTES` defaults to 1 MiB (maximum 10 MiB). Empty source fails with 400;
oversize fails with 413. JSON source envelopes allow six times the source bound
plus 64 KiB for JSON escaping; actual decoded/file source has the same byte bound.
Multipart filenames are ignored. Source is stored unchanged in private immutable
storage. Saving source and metadata is atomic with compensating file cleanup;
Noop runs only after a new commit and cannot undo it. Restarts never enqueue old
submissions.

## MR 2 — Accounts

| Routes | Input / response |
| --- | --- |
| `GET /me` | Own profile: `id, email, name, role, disabled_at, storage_limit_bytes, submission_limit`. |
| `PUT /me` | `name` only, 1..200 trimmed UTF-8 bytes; returns profile. Email/role/limits cannot be changed here. |
| `POST /me/password` | `current_password, password`; checks the current live session, changes password, revokes all sessions/recovery tokens and sets one new session cookie; 204. |
| `GET /me/sessions` | Paginated active sessions: `id, created_at, expires_at, current`. No token/hash fields. |
| `DELETE /me/sessions/{id}` | Revoke an own session, 204; foreign/missing IDs are 404. Revoking the current session makes subsequent authenticated requests fail. |
| `POST /me/disable` | `password`; disable self and revoke sessions/recovery tokens, clear session cookie; 204. |
| `POST /account/recovery` | `token, password`; may be anonymous but requires CSRF. Consume a valid recovery token once, change password and revoke sessions; 204. Does not log in automatically. |
| `GET /users?search=...` | Admin/organizers only. Literal, case-insensitive email/name substring (3..200 bytes), ordinary pagination. Only active accounts and `id, email, name`; no full account directory for participants. |

Passwords retain the existing bcrypt byte-length rules. Password changes and
recovery/disable operations share the bounded authentication work/rate budget;
429 responses use the usual error envelope. Obtain a fresh `/csrf` token after
session rotation, login or cookie changes. Old session-bound CSRF fails with 403.
Disabled accounts cannot log in, obtain sessions or use authenticated APIs.

Operator recovery is issued locally:

```bash
./cotests admin recover --email user@example.com
```

The command prints a generic acknowledgement and, only for an eligible account,
a random token to deliver out of band. There is no public issue/lookup endpoint.
Only SHA-256 is stored; expiry is 15 minutes, a new issue invalidates previous
tokens, concurrent consumes permit one success, and unknown/used/expired tokens
share the same 400 validation message. Disabling or changing password invalidates
outstanding tokens. Email changes/mail-based recovery are not implemented.

## MR 2 — Questions, archives and administration

| Routes | Input / response |
| --- | --- |
| `GET, POST /contests/{id}/questions` | POST: `body, assignment_id?`; always creates a private question. GET: own/public questions for members, all questions for managers; descending ID/pagination. |
| `GET /questions/{id}` | Private: author/managers only; public: current contest members/managers. |
| `GET, POST /questions/{id}/replies` | GET inherits question audience and is paginated ascending ID. POST: `body`, managers only; returns immutable reply. |
| `POST /questions/{id}/publish` | Managers explicitly publish the question and existing replies; 204. |
| `POST /contests/{id}/archive` | Managers archive a contest, 204; retained content/history stays readable under existing permissions. |
| `POST /problems/{id}/archive` | Owner/admin archives a reusable problem, 204. |
| `GET /admin/users` | Admin-only paginated account profiles, including disabled accounts. |
| `PUT /admin/users/{id}/disabled` | `disabled` boolean, plus `password` for self-disable/enable. Admin enables/disables; all target sessions and recovery tokens are revoked. |
| `GET, PUT /admin/users/{id}/quotas` | PUT replaces `storage_limit_bytes, submission_limit` (non-negative integers or null). GET includes effective defaults and committed byte/submission usage. |
| `GET /admin/audit` | Admin-only descending-ID paginated audit feed: `id, actor_id, action, target, target_id, created_at`. Actor zero denotes a local operator. |

Questions/replies are plain text, 1..8000 trimmed UTF-8 bytes. Optional assignment
must belong to this contest and be readable by the author. Publication is never
implicit in a reply or question creation. Losing membership removes question
access; sources in one's own submission history follow the separate retention rule.
Archived contests reject new questions/replies, membership changes, series edits,
assignments, reordering and submissions. Archived problems reject new drafts,
revision/test changes/publication and new assignments. Existing statements, tests,
questions and submissions are retained. Referenced assignments/revisions/source
files cannot be destructively deleted; blocked deletes return 409, including
existing MR1 contest/series/assignment routes.

`MAX_OWNER_BYTES` defaults to 256 MiB across all committed artifact metadata for
one user; `MAX_SUBMISSIONS` defaults to 10000 saved submissions per user. Account
overrides apply to both content uploads/imports and source collection. Null uses
the deployment default, zero blocks new usage. Lowering a quota preserves existing
data. Global `MAX_STORAGE_BYTES` still counts physical committed files/orphans.
Quota/credential/retry admissions use a shared DB write lock on both databases;
deploy one process per artifact directory as before. GC retains every source
referenced by a submission.

Audit accompanies membership changes, contest publication/updates, revision
publication, imports, saves, question operations, archives, profile/password/session,
recovery and quota/disable changes in their database transactions. It excludes
passwords, token values, question bodies and source contents.
Membership event targets encode `contest/{contest_id}/member` and the target user
ID, retaining the contest scope even after membership removal.

Migration 8 adds the MR2 schema and nullable archive/account columns without
rewriting applied migrations. Restrictive submission/question foreign keys protect
history from cascades. [RELEASE.md](RELEASE.md) documents upgrade/restore rehearsal,
file-integrity verification and the bounded storage benchmark.
