# Frontend TODO

## Purpose

Track frontend work remaining after backend MR 1 and MR 2 (B0–B8).

This is a working backlog, not a final visual specification. A full application
walkthrough and UX review are still pending. Refine this list after reviewing
the application in a browser.

Backend contracts: [HTTP_API.md](HTTP_API.md).
Backend status and remaining scope: [ROADMAP.md](ROADMAP.md).

## Current State

- Existing pages cover authentication, contest/series administration,
  public contest browsing, and basic administrator-only problem authoring.
- Backend MR 1 adds scoped memberships, schedules, revisioned content,
  assignments, protected files, and ZIP preview/commit.
- Frontend coverage of these operations is incomplete.
- Backend MR 2 provides submissions/history/source downloads, account/session
  lifecycle, questions/replies/publication, archives, quota controls and audit.
- MR 2 browser integration remains frontend technical debt; none of the backend
  completion checkboxes substitutes for browser verification.
- Judging is unavailable; language/checker identifiers are metadata only.

## Implementation Guidelines

- Keep Go templates, HTMX, and small JavaScript modules.
- Follow the existing Digital Atelier design tokens.
- Use shared backend authorization and validation rules.
- Treat statements as plain text until a safe Markdown rendering policy exists.
- Do not display fabricated scores, verdicts, rankings, or queue states.
- Complete useful end-to-end workflows before visual polish.

## P1 — Participant Content Browsing

- [ ] Complete navigation: contest → series → problem.
- [ ] Show series schedules and release states.
- [ ] List tasks available to the current participant.
- [ ] Display statement, language metadata, and optional limits.
- [ ] Display sample input/output with preserved whitespace and copy actions.
- [ ] Provide authorized PDF and sample downloads.
- [ ] Handle upcoming, ended, inaccessible, and missing content clearly.
- [ ] Explain membership requirements when access is denied.
- [ ] Keep released content readable after the contest ends.
- [ ] Add breadcrumbs and clear return navigation.

## P1 — Series Composition

- [ ] Add a task-management section to the series page.
- [ ] Select a task from the authorized problem library.
- [ ] Select a specific published revision.
- [ ] Set the assignment code and position.
- [ ] Reorder and remove task assignments.
- [ ] Display the assigned revision number.
- [ ] Make it clear that publishing a new revision does not automatically
      replace an existing assignment.
- [ ] Link to a participant-style statement preview.

## P1 — Problem Library and Authoring

- [ ] Make authoring navigation available to scoped organizers.
- [ ] List authorized problems with pagination.
- [ ] Create and edit problem titles and codes.
- [ ] Display revision history and distinguish drafts from publications.
- [ ] Edit draft statements and optional limit/language/checker metadata.
- [ ] Upload and replace draft PDFs.
- [ ] Preview statements and samples.
- [ ] Publish a revision with a clear explanation of immutability.
- [ ] Make published revisions read-only.
- [ ] Create a new draft from the latest revision.
- [ ] Preserve entered content when validation fails.

## P1 — Tests and ZIP Import

- [ ] List sample and hidden tests in an author-only section.
- [ ] Create, edit, and delete draft tests.
- [ ] Edit position, sample flag, points metadata, and time overrides.
- [ ] Provide authorized input/output downloads.
- [ ] Keep hidden tests out of participant views and browser payloads.
- [ ] Upload a ZIP and display preview results before confirmation.
- [ ] Show file names, sizes, validation errors, and preview expiry.
- [ ] Confirm import and refresh the test list.
- [ ] Handle expired previews and retryable failures.
- [ ] Explain the supported flat `.in`/`.out` format and upload limits.

## P2 — Contest Access and Scheduling

- [ ] Organize contest management into overview, series, and membership sections.
- [ ] Show publication status separately from opening/closing dates.
- [ ] Edit series start, end, and statement-release timestamps.
- [ ] Show the timezone explicitly.
- [ ] Reorder series without manually inventing intermediate positions.
- [ ] List and remove participants.
- [ ] Add existing users as participants.
- [ ] Allow platform administrators to manage organizer membership.
- [ ] Distinguish platform administration from scoped organizer permissions.

### User Lookup Integration

- [ ] Connect the member picker to `GET /api/v1/users?search=...` (3..200 bytes,
      literal email/name match, pagination; organizers/admins only).
- [ ] Display only returned ID/name/email; handle empty results and disabled users
      disappearing from lookup. Participants cannot browse the account directory.

## P2 — Shared Request and UI States

- [ ] Integrate CSRF handling for JSON and multipart requests.
- [ ] Refresh CSRF state after authentication changes or server restart.
- [ ] Handle expired sessions without silently losing editor content.
- [ ] Display field validation, access denial, conflicts, and upload limits.
- [ ] Show upload/import progress or an appropriate busy state.
- [ ] Prevent accidental repeated actions while requests are running.
- [ ] Provide clear empty, success, and failure states.
- [ ] Keep normal form and HTMX behavior consistent where both are supported.
- [ ] Add pagination controls to backed lists.
- [ ] Ensure authorized downloads handle lost access gracefully.

## P1 — Source Collection (MR 2 Integration)

- [ ] Add paste/file modes to the participant task page, one source per submission.
- [ ] Read the language choices from the pinned revision's JSON-string metadata;
      an empty list allows a trimmed 1..100-byte identifier, not an installed-compiler promise.
- [ ] Submit JSON `language, source` or one multipart `file` with `?language=...`
      to `POST /api/v1/assignments/{id}/submissions`; include CSRF and Idempotency-Key.
- [ ] Keep one retry key for the same pending assignment/language/source bytes.
      Preserve it across network uncertainty; generate a new key for a new attempt.
- [ ] Preserve editor/file state on errors. Do not silently resubmit edited content
      with an old key; explain 409 conflicts and let the user inspect own history.
- [ ] Enforce/display the configured source-byte limit (default 1 MiB), empty-source
      validation, language restrictions and current eligibility. Retain exact bytes/newlines.
- [ ] Show a pending state during saving and a confirmation containing saved ID/time.
- [ ] Show **Saved — not judged** consistently. Do not poll for a queue/verdict,
      display invented scores, or imply background evaluation.
- [ ] Explain closed/archived rounds, membership loss, disabled sessions, 413 limits
      and 409 quotas without discarding source. Identical saved retries remain retrievable.

## P1 — History and Source Inspection

- [ ] Add own paginated history (`GET /submissions`, optional assignment_id filter),
      detail and exact source viewing/download (`/submissions/{id}/source?download=1`).
- [ ] Display pinned assignment/revision, language, server timestamp and saved status.
- [ ] Keep own history accessible after contest closure/archive or membership loss.
- [ ] Give organizers a contest-scoped submission view; global filtered inspection is admin-only.
- [ ] Treat source as plain text with preserved whitespace; never execute/render it as HTML.
- [ ] Render ranking/rejudge 503/unavailable as a deliberate disabled capability,
      not a loading state or retry loop.

## P2 — Profile and Session Lifecycle

- [ ] Integrate `GET/PUT /me`: name only (1..200 trimmed UTF-8 bytes); email/role read-only.
- [ ] Add current/new password form. After successful `/me/password`, refresh CSRF
      for the new cookie and explain that all other sessions were revoked.
- [ ] List paginated own sessions with created/expiry/current fields; support revocation.
- [ ] Handle revoking the current session, disabled accounts and expired sessions
      by clearing authenticated UI and preserving unsent editor content appropriately.
- [ ] Add self-disable form requiring current password and explain loss of access.
- [ ] Add recovery-token/password form for `/account/recovery`; token delivery is
      operator-assisted CLI, with 15-minute expiry. No web issuance/email-change flow exists.
- [ ] Show generic invalid/expired/used-token feedback; after success return to login.
- [ ] Handle account operation 429 responses without automatic password/token retries.

## P2 — Contest Questions

- [ ] Add paginated question feed and a private-question form with optional assignment.
- [ ] Use the current contest's readable assignments; preserve text on validation errors.
- [ ] Show participants their own/private and public questions; show managers the full feed.
- [ ] Display replies and provide organizer-only reply forms.
- [ ] Make publication a separate deliberate action explaining that the question
      and existing replies become visible to current contest members.
- [ ] Handle revoked membership, unpublished/mismatched tasks and archived contests.
- [ ] Render question/reply bodies as text; enforce the 8000 UTF-8-byte limit.

## P2 — Archives, Quotas and Audit

- [ ] Add contest/problem archive actions and visible read-only archive states.
- [ ] Explain deletion 409 as retained history, and offer archive when appropriate.
- [ ] Hide/disable mutation controls for archived entities while retaining permitted reads.
- [ ] Add paginated admin account profiles and disable/enable controls. Self changes
      require password; disabling revokes sessions/recovery credentials immediately.
- [ ] Add per-user quota usage/effective/default/override display and editing.
      Null restores deployment defaults; zero blocks new usage; reductions keep existing data.
- [ ] Display global storage limit separately from per-user metadata usage;
      retained previews/orphans can consume storage until GC.
- [ ] Add paginated admin audit feed with actor/action/target/time; actor zero is
      a local operator. Never request/display passwords, recovery tokens or source bodies here.
- [ ] Keep admin-only controls distinct from scoped organizer actions and test direct URLs.

## Application Walkthrough and UX Review

- [ ] Review the whole application as a guest, participant, organizer, and admin.
- [ ] Review navigation, terminology, and permission-related dead ends.
- [ ] Verify mobile layouts, long statements, and wide test data.
- [ ] Verify keyboard navigation, focus, labels, and error announcements.
- [ ] Replace fragile inline layout styles with reusable classes where needed.
- [ ] Check visual consistency against the existing design system.
- [ ] Record findings here and reprioritize after the walkthrough.

## First Frontend Completion Gate

An organizer can prepare and publish a contest entirely through the UI,
including tasks, tests, PDFs, assignments, schedules, and membership.

A participant can sign in, navigate to released tasks, read statements and
samples, and download permitted files. Hidden tests and unreleased content
remain inaccessible.

## MR 2 Browser Completion Gate

- [ ] Participant saves pasted/file source once, can resolve a lost response with
      the same retry key, and retrieves only their own history/source.
- [ ] Organizer inspects only authorized contest submissions and manages questions
      without exposing private conversations to other participants.
- [ ] Profile/password/session/recovery/disable paths work with refreshed CSRF and
      meaningful validation, expiry, conflict, quota and abuse-limit states.
- [ ] Archives retain readable history; ranking/judging remain explicitly unavailable.
- [ ] Exercise all paths as normal requests/HTMX where supported, on mobile and
      keyboard-only, including long source/text, expired sessions and network failures.

Both workflows handle validation failures and expired sessions clearly.
