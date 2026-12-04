package server_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/importer"
	"cotests/tests/internal/testutil"
)

func TestParticipantContentBrowsingUI(t *testing.T) {
	router, database, artifactDir := newRealTemplateRouter(t)
	admin := testutil.CreateAdmin(t, database, "ui-admin@example.com")
	organizer := testutil.CreateUser(t, database, "ui-org@example.com")
	participant := testutil.CreateUser(t, database, "ui-part@example.com")
	outsider := testutil.CreateUser(t, database, "ui-out@example.com")

	svc := &content.Service{
		DB:           database,
		Store:        artifact.Store{Root: artifactDir, MaxBytes: 1 << 20, MaxTotalBytes: 10 << 20},
		ImportLimits: importer.Limits{MaxBytes: 1 << 20, MaxFiles: 100},
	}

	past := time.Now().UTC().Add(-2 * time.Hour)
	future := time.Now().UTC().Add(2 * time.Hour)

	contest := &db.Contest{Title: "Spring Olympiad", Description: "Public round", Visibility: db.ContestPublished, StartAt: &past}
	if err := db.CreateContest(database, contest); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMember(t.Context(), admin, contest.ID, organizer.ID, "organizer"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMember(t.Context(), organizer, contest.ID, participant.ID, "participant"); err != nil {
		t.Fatal(err)
	}

	openSeries := &db.Series{ContestID: contest.ID, Title: "Day 1", Position: 0, StartAt: &past, EndAt: &future}
	if err := svc.SaveSeries(t.Context(), organizer, openSeries); err != nil {
		t.Fatal(err)
	}
	futureSeries := &db.Series{ContestID: contest.ID, Title: "Day 2", Position: 1, StartAt: &future, ReleaseAt: &future}
	if err := svc.SaveSeries(t.Context(), organizer, futureSeries); err != nil {
		t.Fatal(err)
	}

	tl := int64(1500)
	ml := int64(262144)
	problem := &db.Problem{OwnerID: organizer.ID, Title: "Prefix Sums", Code: "PSUM"}
	revision := &db.ProblemRevision{
		Statement:        "Compute prefix sums.\n<script>alert(1)</script>",
		LanguageMetadata: `["cpp","go"]`,
		CheckerMetadata:  "secret-custom-checker",
		TimeLimitMillis:  &tl,
		MemoryLimitKiB:   &ml,
	}
	if err := db.CreateProblem(database, problem, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveTest(t.Context(), organizer, revision.ID, 0, content.TestInput{
		Position: 0, IsSample: true, Input: "3\n1 2 3\n", Output: "1 3 6\n",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveTest(t.Context(), organizer, revision.ID, 0, content.TestInput{
		Position: 1, IsSample: false, Input: "SECRET_HIDDEN_IN", Output: "SECRET_HIDDEN_OUT",
	}); err != nil {
		t.Fatal(err)
	}
	pdf, err := svc.UploadPDF(t.Context(), organizer, revision.ID, bytes.NewReader([]byte("%PDF-1.7\nhello")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PublishRevision(database, revision.ID, past); err != nil {
		t.Fatal(err)
	}

	openAssign := &db.SeriesProblem{SeriesID: openSeries.ID, PublishedRevisionID: revision.ID, Code: "A", Position: 0}
	if err := svc.Assign(t.Context(), organizer, openAssign); err != nil {
		t.Fatal(err)
	}
	futureAssign := &db.SeriesProblem{SeriesID: futureSeries.ID, PublishedRevisionID: revision.ID, Code: "B", Position: 0}
	if err := svc.Assign(t.Context(), organizer, futureAssign); err != nil {
		t.Fatal(err)
	}

	// Unrelated contest to test cross-contest assignment mismatch -> 404
	otherContest := &db.Contest{Title: "Other Contest", Visibility: db.ContestPublished}
	if err := db.CreateContest(database, otherContest); err != nil {
		t.Fatal(err)
	}

	get := func(path string, sessionToken string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if sessionToken != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: sessionToken})
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	partToken := testutil.CreateSession(t, database, participant.ID)
	outToken := testutil.CreateSession(t, database, outsider.ID)
	orgToken := testutil.CreateSession(t, database, organizer.ID)

	// 1. Contests listing renders card and status
	listRec := get("/contests", "")
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "Spring Olympiad") || !strings.Contains(listRec.Body.String(), "Open") {
		t.Fatalf("GET /contests = %d %s", listRec.Code, listRec.Body.String())
	}

	// 2. Guest sees login prompt on contest page, no task links
	guestContest := get(fmt.Sprintf("/contests/%d", contest.ID), "")
	if guestContest.Code != http.StatusOK || !strings.Contains(guestContest.Body.String(), "Sign in") || strings.Contains(guestContest.Body.String(), "Prefix Sums") {
		t.Fatalf("guest contest page unexpected: %d %s", guestContest.Code, guestContest.Body.String())
	}

	// 3. Outsider sees membership requirement hint, no task links
	outContest := get(fmt.Sprintf("/contests/%d", contest.ID), outToken)
	if outContest.Code != http.StatusOK || !strings.Contains(outContest.Body.String(), "Contest membership is required") || strings.Contains(outContest.Body.String(), "Prefix Sums") {
		t.Fatalf("outsider contest page unexpected: %d %s", outContest.Code, outContest.Body.String())
	}

	// 4. Participant sees open series task link, but future series remains hidden
	partContest := get(fmt.Sprintf("/contests/%d", contest.ID), partToken)
	body := partContest.Body.String()
	taskURL := fmt.Sprintf("/contests/%d/assignments/%d", contest.ID, openAssign.ID)
	futureTaskURL := fmt.Sprintf("/contests/%d/assignments/%d", contest.ID, futureAssign.ID)
	if partContest.Code != http.StatusOK || !strings.Contains(body, taskURL) || strings.Contains(body, futureTaskURL) || !strings.Contains(body, "Statements are not released yet") {
		t.Fatalf("participant contest page = %d %s", partContest.Code, body)
	}

	// 5. Problem statement access controls: guest 401, outsider 403, unreleased 403, cross-contest 404
	if rec := get(taskURL, ""); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Sign in") {
		t.Fatalf("guest task = %d", rec.Code)
	}
	if rec := get(taskURL, outToken); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Contest membership is required") {
		t.Fatalf("outsider task = %d", rec.Code)
	}
	if rec := get(futureTaskURL, partToken); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Statements are not released yet") {
		t.Fatalf("future task = %d", rec.Code)
	}
	if rec := get(fmt.Sprintf("/contests/%d/assignments/%d", otherContest.ID, openAssign.ID), partToken); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-contest assignment = %d, want 404", rec.Code)
	}

	// 6. Participant views full statement, limits, languages, PDF link, escaped statement, and sample I/O (never hidden tests or checker)
	stmtRec := get(taskURL, partToken)
	stmtBody := stmtRec.Body.String()
	if stmtRec.Code != http.StatusOK {
		t.Fatalf("participant task = %d: %s", stmtRec.Code, stmtBody)
	}
	for _, want := range []string{
		"A. Prefix Sums",
		"1500 ms",
		"262144 KiB",
		"cpp, go",
		fmt.Sprintf("/api/v1/artifacts/%d", pdf.ID),
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"1 2 3",
		"1 3 6",
		"data-copy-target=",
	} {
		if !strings.Contains(stmtBody, want) {
			t.Fatalf("statement page missing %q:\n%s", want, stmtBody)
		}
	}
	for _, forbidden := range []string{"<script>alert(1)</script>", "SECRET_HIDDEN_IN", "SECRET_HIDDEN_OUT", "secret-custom-checker"} {
		if strings.Contains(stmtBody, forbidden) {
			t.Fatalf("statement page leaked %q", forbidden)
		}
	}

	// 7. Organizer can preview unreleased future series and ended contest remains readable for participant
	if rec := get(futureTaskURL, orgToken); rec.Code != http.StatusOK {
		t.Fatalf("organizer preview of unreleased task = %d", rec.Code)
	}
	ended := past.Add(time.Minute)
	contest.EndAt = &ended
	if err := db.UpdateContest(database, contest); err != nil {
		t.Fatal(err)
	}
	endedRec := get(taskURL, partToken)
	if endedRec.Code != http.StatusOK || !strings.Contains(endedRec.Body.String(), "Read-only access") {
		t.Fatalf("ended contest readability = %d %s", endedRec.Code, endedRec.Body.String())
	}
}
