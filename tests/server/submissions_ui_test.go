package server_test

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/importer"
	"cotests/tests/internal/testutil"
)

func TestSubmissionsUIFlow(t *testing.T) {
	router, database, artifactDir := newRealTemplateRouter(t)
	admin := testutil.CreateAdmin(t, database, "sub-admin@example.com")
	organizer := testutil.CreateUser(t, database, "sub-org@example.com")
	participant := testutil.CreateUser(t, database, "sub-part@example.com")
	otherParticipant := testutil.CreateUser(t, database, "sub-part2@example.com")
	outsider := testutil.CreateUser(t, database, "sub-out@example.com")

	svc := &content.Service{
		DB:           database,
		Store:        artifact.Store{Root: artifactDir, MaxBytes: 1 << 20, MaxTotalBytes: 10 << 20},
		ImportLimits: importer.Limits{MaxBytes: 1 << 20, MaxFiles: 100},
	}

	past := time.Now().UTC().Add(-2 * time.Hour)
	future := time.Now().UTC().Add(2 * time.Hour)

	contest := &db.Contest{Title: "Autumn Cup", Description: "Official contest", Visibility: db.ContestPublished, StartAt: &past}
	if err := db.CreateContest(database, contest); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMember(t.Context(), admin, contest.ID, organizer.ID, "organizer"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMember(t.Context(), organizer, contest.ID, participant.ID, "participant"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMember(t.Context(), organizer, contest.ID, otherParticipant.ID, "participant"); err != nil {
		t.Fatal(err)
	}

	openSeries := &db.Series{ContestID: contest.ID, Title: "Round 1", Position: 0, StartAt: &past, EndAt: &future}
	if err := svc.SaveSeries(t.Context(), organizer, openSeries); err != nil {
		t.Fatal(err)
	}

	tl := int64(1000)
	ml := int64(65536)
	problem := &db.Problem{OwnerID: organizer.ID, Title: "Two Sum", Code: "TWOSUM"}
	revision := &db.ProblemRevision{
		Statement:        "Find two numbers that add up to target.",
		LanguageMetadata: `["cpp","go"]`,
		TimeLimitMillis:  &tl,
		MemoryLimitKiB:   &ml,
	}
	if err := db.CreateProblem(database, problem, revision); err != nil {
		t.Fatal(err)
	}
	if err := db.PublishRevision(database, revision.ID, past); err != nil {
		t.Fatal(err)
	}
	assignment := &db.SeriesProblem{SeriesID: openSeries.ID, PublishedRevisionID: revision.ID, Code: "A", Position: 0}
	if err := svc.Assign(t.Context(), organizer, assignment); err != nil {
		t.Fatal(err)
	}

	partSession := &http.Cookie{Name: "session_token", Value: testutil.CreateSession(t, database, participant.ID)}
	partCSRF := getCSRFCookie(t, router, "/contests", partSession)

	otherSession := &http.Cookie{Name: "session_token", Value: testutil.CreateSession(t, database, otherParticipant.ID)}

	orgSession := &http.Cookie{Name: "session_token", Value: testutil.CreateSession(t, database, organizer.ID)}

	outSession := &http.Cookie{Name: "session_token", Value: testutil.CreateSession(t, database, outsider.ID)}
	outCSRF := getCSRFCookie(t, router, "/contests", outSession)

	taskPath := fmt.Sprintf("/contests/%d/assignments/%d", contest.ID, assignment.ID)
	submitPath := taskPath + "/submissions"

	// 1. Participant views problem page and sees the interactive submit form
	taskReq := httptest.NewRequest(http.MethodGet, taskPath, nil)
	taskReq.AddCookie(partSession)
	taskRec := httptest.NewRecorder()
	router.ServeHTTP(taskRec, taskReq)
	if taskRec.Code != http.StatusOK {
		t.Fatalf("task page = %d", taskRec.Code)
	}
	taskHTML := taskRec.Body.String()
	for _, expected := range []string{
		"Submit solution",
		"id=\"submission-form\"",
		"name=\"language\"",
		"<option value=\"cpp\">cpp</option>",
		"<option value=\"go\">go</option>",
		"id=\"submission-source\"",
		"id=\"submission-file\"",
		"id=\"submission-feedback\"",
		"Saved — not judged",
	} {
		if !strings.Contains(taskHTML, expected) {
			t.Fatalf("task page missing expected submission element %q:\n%s", expected, taskHTML)
		}
	}

	// 2. Submit solution via paste (HTMX)
	postPaste := func(session, csrf *http.Cookie, lang, source, key string) *httptest.ResponseRecorder {
		vals := url.Values{
			"csrf_token":      {csrf.Value},
			"language":        {lang},
			"source":          {source},
			"idempotency_key": {key},
		}
		req := formRequest(http.MethodPost, submitPath, vals, session, csrf)
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-CSRF-Token", csrf.Value)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	source1 := "#include <iostream>\nint main(){ std::cout << \"42\\n\"; }\n"
	subRec1 := postPaste(partSession, partCSRF, "cpp", source1, "sub-key-1")
	if subRec1.Code != http.StatusOK {
		t.Fatalf("submit solution 1 = %d: %s", subRec1.Code, subRec1.Body.String())
	}
	subHTML1 := subRec1.Body.String()
	if !strings.Contains(subHTML1, "Saved — not judged") || !strings.Contains(subHTML1, "Submission #1") {
		t.Fatalf("unexpected feedback HTML 1: %s", subHTML1)
	}

	// 3. Idempotent retry with identical key and source returns the exact same submission
	subRecRetry := postPaste(partSession, partCSRF, "cpp", source1, "sub-key-1")
	if subRecRetry.Code != http.StatusOK || !strings.Contains(subRecRetry.Body.String(), "Submission #1") {
		t.Fatalf("idempotent retry failed: %d %s", subRecRetry.Code, subRecRetry.Body.String())
	}

	// 4. Conflicting retry with same key but different code returns 409 Conflict
	subRecConflict := postPaste(partSession, partCSRF, "cpp", "int different(){}", "sub-key-1")
	if subRecConflict.Code != http.StatusConflict || !strings.Contains(subRecConflict.Body.String(), "Submission conflicts") {
		t.Fatalf("conflict retry = %d %s", subRecConflict.Code, subRecConflict.Body.String())
	}

	// 5. Submit second solution via multipart file upload
	postFile := func(session, csrf *http.Cookie, lang, key, filename string, content []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("csrf_token", csrf.Value)
		_ = mw.WriteField("language", lang)
		_ = mw.WriteField("idempotency_key", key)
		part, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(content)
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, submitPath, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-CSRF-Token", csrf.Value)
		req.AddCookie(session)
		req.AddCookie(csrf)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	fileContent := []byte("package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(42)\n}\n")
	subRecFile := postFile(partSession, partCSRF, "go", "sub-key-2", "main.go", fileContent)
	if subRecFile.Code != http.StatusOK || !strings.Contains(subRecFile.Body.String(), "Submission #2") {
		t.Fatalf("submit file = %d %s", subRecFile.Code, subRecFile.Body.String())
	}

	// 6. Validation errors: disallowed language, empty source
	disallowedLangRec := postPaste(partSession, partCSRF, "python", "print(42)", "sub-key-3")
	if disallowedLangRec.Code != http.StatusBadRequest || !strings.Contains(disallowedLangRec.Body.String(), "language is not allowed") {
		t.Fatalf("disallowed lang = %d %s", disallowedLangRec.Code, disallowedLangRec.Body.String())
	}
	emptySourceRec := postPaste(partSession, partCSRF, "cpp", "", "sub-key-4")
	if emptySourceRec.Code != http.StatusBadRequest || !strings.Contains(emptySourceRec.Body.String(), "source must not be empty") {
		t.Fatalf("empty source = %d %s", emptySourceRec.Code, emptySourceRec.Body.String())
	}

	// 7. Large source (> 1 MiB) rejected with 413
	hugeContent := bytes.Repeat([]byte("a"), (1<<20)+10)
	hugeRec := postFile(partSession, partCSRF, "cpp", "sub-key-huge", "huge.cpp", hugeContent)
	if hugeRec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(hugeRec.Body.String(), "exceeds the size limit") {
		t.Fatalf("huge file = %d %s", hugeRec.Code, hugeRec.Body.String())
	}

	// 8. Outsider submission is rejected with 403 Forbidden
	outsiderRec := postPaste(outSession, outCSRF, "cpp", "int main(){}", "sub-out-1")
	if outsiderRec.Code != http.StatusForbidden || !strings.Contains(outsiderRec.Body.String(), "Submissions are closed or you are not an authorized participant") {
		t.Fatalf("outsider submit = %d %s", outsiderRec.Code, outsiderRec.Body.String())
	}

	// 9. Submissions list page (/submissions)
	// Participant visits /submissions -> sees both submission #1 and #2
	subsReq := httptest.NewRequest(http.MethodGet, "/submissions", nil)
	subsReq.AddCookie(partSession)
	subsRec := httptest.NewRecorder()
	router.ServeHTTP(subsRec, subsReq)
	if subsRec.Code != http.StatusOK {
		t.Fatalf("GET /submissions = %d", subsRec.Code)
	}
	subsHTML := subsRec.Body.String()
	for _, expected := range []string{
		"My Submissions",
		"#1",
		"#2",
		">A<",
		"Two Sum",
		"Autumn Cup",
		"Round 1",
		"<code>cpp</code>",
		"<code>go</code>",
		"Saved — not judged",
		"/submissions/1",
		"/submissions/2",
	} {
		if !strings.Contains(subsHTML, expected) {
			t.Fatalf("submissions list missing %q:\n%s", expected, subsHTML)
		}
	}

	// Filter by assignment
	filterReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/submissions?assignment_id=%d", assignment.ID), nil)
	filterReq.AddCookie(partSession)
	filterRec := httptest.NewRecorder()
	router.ServeHTTP(filterRec, filterReq)
	if filterRec.Code != http.StatusOK || !strings.Contains(filterRec.Body.String(), "Filtered by task") {
		t.Fatalf("filtered submissions list = %d %s", filterRec.Code, filterRec.Body.String())
	}

	// Another participant visiting /submissions sees their own empty state, not participant 1's submissions
	otherSubsReq := httptest.NewRequest(http.MethodGet, "/submissions", nil)
	otherSubsReq.AddCookie(otherSession)
	otherSubsRec := httptest.NewRecorder()
	router.ServeHTTP(otherSubsRec, otherSubsReq)
	if otherSubsRec.Code != http.StatusOK || !strings.Contains(otherSubsRec.Body.String(), "No submissions found") {
		t.Fatalf("other participant should have 0 submissions: %d %s", otherSubsRec.Code, otherSubsRec.Body.String())
	}

	// Anonymous access redirects to /login
	anonSubsReq := httptest.NewRequest(http.MethodGet, "/submissions", nil)
	anonSubsRec := httptest.NewRecorder()
	router.ServeHTTP(anonSubsRec, anonSubsReq)
	if anonSubsRec.Code != http.StatusSeeOther || anonSubsRec.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous /submissions = %d -> %s", anonSubsRec.Code, anonSubsRec.Header().Get("Location"))
	}

	// 10. Submission detail and source inspection (/submissions/{id})
	detailReq := httptest.NewRequest(http.MethodGet, "/submissions/1", nil)
	detailReq.AddCookie(partSession)
	detailRec := httptest.NewRecorder()
	router.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /submissions/1 = %d", detailRec.Code)
	}
	detailHTML := detailRec.Body.String()
	for _, expected := range []string{
		"Submission #1",
		"A. Two Sum",
		"Autumn Cup · Round 1",
		"Revision 1 (immutable)",
		"Saved — not judged",
		"#include &lt;iostream&gt;",
		"std::cout &lt;&lt; &#34;42\\n&#34;;",
		"/api/v1/submissions/1/source?download=1",
	} {
		if !strings.Contains(detailHTML, expected) {
			t.Fatalf("detail page missing %q:\n%s", expected, detailHTML)
		}
	}

	// Another participant inspecting submission 1 gets 403 Forbidden
	otherDetailReq := httptest.NewRequest(http.MethodGet, "/submissions/1", nil)
	otherDetailReq.AddCookie(otherSession)
	otherDetailRec := httptest.NewRecorder()
	router.ServeHTTP(otherDetailRec, otherDetailReq)
	if otherDetailRec.Code != http.StatusForbidden {
		t.Fatalf("other participant inspecting sub 1 = %d, want 403", otherDetailRec.Code)
	}

	// Organizer CAN inspect participant's submission
	orgDetailReq := httptest.NewRequest(http.MethodGet, "/submissions/1", nil)
	orgDetailReq.AddCookie(orgSession)
	orgDetailRec := httptest.NewRecorder()
	router.ServeHTTP(orgDetailRec, orgDetailReq)
	if orgDetailRec.Code != http.StatusOK {
		t.Fatalf("organizer inspecting sub 1 = %d, want 200", orgDetailRec.Code)
	}

	// Download source via API returns exact plaintext bytes
	downReq := httptest.NewRequest(http.MethodGet, "/api/v1/submissions/1/source?download=1", nil)
	downReq.AddCookie(partSession)
	downRec := httptest.NewRecorder()
	router.ServeHTTP(downRec, downReq)
	if downRec.Code != http.StatusOK || downRec.Body.String() != source1 {
		t.Fatalf("download source = %d %q", downRec.Code, downRec.Body.String())
	}
}
