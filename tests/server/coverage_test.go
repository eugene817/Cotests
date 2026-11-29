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

	"cotests/internal/account"
	"cotests/internal/db"
	"cotests/internal/submission"
	"cotests/tests/internal/testutil"
)

func TestAPIContestsProblemsAndAdminEndpoints(t *testing.T) {
	router, database := newTestRouter(t)
	admin := testutil.CreateAdmin(t, database, "admin-cov@api.test")
	organizer := testutil.CreateUser(t, database, "org-cov@api.test")
	participant := testutil.CreateUser(t, database, "part-cov@api.test")
	outsider := testutil.CreateUser(t, database, "out-cov@api.test")

	ac := newAPIClient(t, router, testutil.CreateSession(t, database, admin.ID))
	oc := newAPIClient(t, router, testutil.CreateSession(t, database, organizer.ID))
	pc := newAPIClient(t, router, testutil.CreateSession(t, database, participant.ID))
	xc := newAPIClient(t, router, testutil.CreateSession(t, database, outsider.ID))
	anon := newAPIClient(t, router, "")

	// Contests CRUD, visibility, memberships, series, assignments
	draftContest := decodeResponse[db.Contest](t, ac.request("POST", "/api/v1/contests", `{"title":"Draft","visibility":"draft"}`, 200))
	pubContest := decodeResponse[db.Contest](t, ac.request("POST", "/api/v1/contests", `{"title":"Public","visibility":"published"}`, 200))
	ac.request("PUT", fmt.Sprintf("/api/v1/contests/%d/members", draftContest.ID), fmt.Sprintf(`{"user_id":%d,"role":"organizer"}`, organizer.ID), 204)
	oc.request("PUT", fmt.Sprintf("/api/v1/contests/%d/members", draftContest.ID), fmt.Sprintf(`{"user_id":%d,"role":"participant"}`, participant.ID), 204)

	if list := decodeResponse[[]db.Contest](t, anon.request("GET", "/api/v1/contests", "", 200)); len(list) != 1 || list[0].ID != pubContest.ID {
		t.Fatalf("anonymous contest list leaked draft: %+v", list)
	}
	if list := decodeResponse[[]db.Contest](t, oc.request("GET", "/api/v1/contests", "", 200)); len(list) != 2 {
		t.Fatalf("organizer contest list = %d", len(list))
	}
	if list := decodeResponse[[]db.Contest](t, ac.request("GET", "/api/v1/contests", "", 200)); len(list) != 2 {
		t.Fatalf("admin contest list = %d", len(list))
	}

	dcp := fmt.Sprintf("/api/v1/contests/%d", draftContest.ID)
	oc.request("GET", dcp, "", 200)
	pc.request("GET", dcp, "", 403)
	anon.request("GET", fmt.Sprintf("/api/v1/contests/%d", pubContest.ID), "", 200)
	oc.request("PUT", dcp, `{"title":"Draft Renamed","visibility":"published"}`, 200)

	members := decodeResponse[[]db.ContestMembership](t, oc.request("GET", dcp+"/members", "", 200))
	if len(members) != 2 {
		t.Fatalf("members count = %d", len(members))
	}
	xc.request("GET", dcp+"/members", "", 403)
	oc.request("DELETE", fmt.Sprintf("%s/members/%d", dcp, participant.ID), "", 204)
	oc.request("DELETE", fmt.Sprintf("%s/members/%d", dcp, organizer.ID), "", 403)
	ac.request("DELETE", fmt.Sprintf("%s/members/%d", dcp, organizer.ID), "", 204)

	// Re-grant organizer to manage series and problem assignments
	ac.request("PUT", dcp+"/members", fmt.Sprintf(`{"user_id":%d,"role":"organizer"}`, organizer.ID), 204)
	s1 := decodeResponse[db.Series](t, oc.request("POST", dcp+"/series", `{"title":"S1","position":0}`, 200))
	s2 := decodeResponse[db.Series](t, oc.request("POST", dcp+"/series", `{"title":"S2","position":1}`, 200))
	if list := decodeResponse[[]db.Series](t, oc.request("GET", dcp+"/series", "", 200)); len(list) != 2 {
		t.Fatalf("series list = %d", len(list))
	}

	// Problems, revisions, tests, update/delete, archive, GC
	created := decodeResponse[struct {
		Problem  db.Problem
		Revision db.ProblemRevision
	}](t, oc.request("POST", "/api/v1/problems", `{"title":"Task 1","code":"T1","statement":"Solve"}`, 200))
	pp := fmt.Sprintf("/api/v1/problems/%d", created.Problem.ID)
	rp := fmt.Sprintf("/api/v1/revisions/%d", created.Revision.ID)

	if list := decodeResponse[[]db.Problem](t, oc.request("GET", "/api/v1/problems", "", 200)); len(list) != 1 {
		t.Fatalf("problems list = %d", len(list))
	}
	oc.request("GET", pp, "", 200)
	xc.request("GET", pp, "", 403)
	oc.request("PUT", pp, `{"title":"Task 1 Updated","code":"T1U"}`, 200)
	oc.request("PUT", pp, `{"title":" ","code":"T1U"}`, 400)

	if revs := decodeResponse[[]db.ProblemRevision](t, oc.request("GET", pp+"/revisions", "", 200)); len(revs) != 1 {
		t.Fatalf("revisions list = %d", len(revs))
	}
	oc.request("PUT", rp, `{"statement":"Updated statement","languages":["cpp","go"],"checker":"ExactDiff","time_limit_millis":1000,"memory_limit_kib":65536}`, 200)
	testCase := decodeResponse[db.TestCase](t, oc.request("POST", rp+"/tests", `{"position":0,"is_sample":true,"input":"1","output":"2"}`, 200))
	oc.request("PUT", fmt.Sprintf("%s/tests/%d", rp, testCase.ID), `{"position":1,"is_sample":false,"input":"3","output":"4"}`, 200)
	oc.request("DELETE", fmt.Sprintf("%s/tests/%d", rp, testCase.ID), "", 204)
	oc.request("POST", rp+"/tests", `{"position":0,"is_sample":true,"input":"a","output":"b"}`, 200)
	oc.request("POST", rp+"/publish", "", 204)
	oc.request("PUT", rp, `{"statement":"Late edit"}`, 409)

	// Assign to series, list assignments, reorder, unassign, delete series & contest
	a1 := decodeResponse[db.SeriesProblem](t, oc.request("POST", fmt.Sprintf("/api/v1/series/%d/problems", s1.ID), fmt.Sprintf(`{"revision_id":%d,"code":"A","position":0}`, created.Revision.ID), 200))
	a2 := decodeResponse[db.SeriesProblem](t, oc.request("POST", fmt.Sprintf("/api/v1/series/%d/problems", s1.ID), fmt.Sprintf(`{"revision_id":%d,"code":"B","position":1}`, created.Revision.ID), 200))
	oc.request("PUT", fmt.Sprintf("/api/v1/series/%d/problems/order", s1.ID), fmt.Sprintf(`{"ids":[%d,%d]}`, a2.ID, a1.ID), 204)
	if items := decodeResponse[[]db.SeriesProblem](t, oc.request("GET", fmt.Sprintf("/api/v1/series/%d/problems", s1.ID), "", 200)); len(items) != 2 || items[0].ID != a2.ID {
		t.Fatalf("reordered assignments = %+v", items)
	}
	oc.request("DELETE", fmt.Sprintf("/api/v1/series/%d/problems/%d", s1.ID, a2.ID), "", 204)
	oc.request("DELETE", fmt.Sprintf("/api/v1/series/%d", s2.ID), "", 204)

	// Delete unused contest
	xc.request("DELETE", fmt.Sprintf("/api/v1/contests/%d", pubContest.ID), "", 403)
	ac.request("DELETE", fmt.Sprintf("/api/v1/contests/%d", pubContest.ID), "", 204)

	// Submission single-get, filters, session revocation (before archiving problem)
	oc.request("PUT", dcp+"/members", fmt.Sprintf(`{"user_id":%d,"role":"participant"}`, participant.ID), 204)
	saved := decodeResponse[submission.Saved](t, pc.requestKey("POST", fmt.Sprintf("/api/v1/assignments/%d/submissions", a1.ID), `{"language":"cpp","source":"int main(){}"}`, "cov-1", 200))
	pc.request("GET", fmt.Sprintf("/api/v1/submissions/%d", saved.ID), "", 200)
	xc.request("GET", fmt.Sprintf("/api/v1/submissions/%d", saved.ID), "", 403)
	pc.request("GET", fmt.Sprintf("/api/v1/submissions?assignment_id=%d", a1.ID), "", 200)
	pc.request("GET", "/api/v1/submissions?assignment_id=bad", "", 404)
	ac.request("GET", fmt.Sprintf("/api/v1/admin/submissions?author_id=%d&assignment_id=%d", participant.ID, a1.ID), "", 200)
	ac.request("GET", "/api/v1/admin/submissions?author_id=0", "", 404)

	// Ranking forbidden for outsider, upload rejects multi-file multipart & missing field
	xc.request("GET", fmt.Sprintf("%s/ranking", dcp), "", 403)
	var multiBody bytes.Buffer
	mw := multipart.NewWriter(&multiBody)
	p1, _ := mw.CreateFormFile("file", "one.txt")
	_, _ = p1.Write([]byte("a"))
	p2, _ := mw.CreateFormFile("file", "two.txt")
	_, _ = p2.Write([]byte("b"))
	_ = mw.Close()
	multiReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/assignments/%d/submissions?language=cpp", a1.ID), &multiBody)
	multiReq.Header.Set("Content-Type", mw.FormDataContentType())
	multiReq.Header.Set("X-CSRF-Token", pc.csrf.Value)
	multiReq.Header.Set("Idempotency-Key", "multi-1")
	multiReq.AddCookie(pc.csrf)
	multiReq.AddCookie(pc.session)
	multiRec := httptest.NewRecorder()
	router.ServeHTTP(multiRec, multiReq)
	if multiRec.Code != http.StatusBadRequest {
		t.Fatalf("multi-file upload = %d, want 400", multiRec.Code)
	}

	// Archive problem & artifacts GC
	xc.request("POST", pp+"/archive", "", 403)
	oc.request("POST", pp+"/archive", "", 204)
	oc.request("PUT", pp, `{"title":"After archive","code":"X"}`, 409)
	oc.request("POST", "/api/v1/artifacts/gc", "", 403)
	ac.request("POST", "/api/v1/artifacts/gc", "", 200)

	// Admin users list, disable/enable
	if users := decodeResponse[[]account.Profile](t, ac.request("GET", "/api/v1/admin/users", "", 200)); len(users) < 4 {
		t.Fatalf("admin users = %d", len(users))
	}
	oc.request("GET", "/api/v1/admin/users", "", 403)
	ac.request("PUT", fmt.Sprintf("/api/v1/admin/users/%d/disabled", outsider.ID), `{}`, 400)
	ac.request("PUT", fmt.Sprintf("/api/v1/admin/users/%d/disabled", outsider.ID), `{"disabled":true}`, 204)
	xc.request("GET", "/api/v1/me", "", 401)
	ac.request("PUT", fmt.Sprintf("/api/v1/admin/users/%d/disabled", outsider.ID), `{"disabled":false}`, 204)

	sessions := decodeResponse[[]account.Session](t, pc.request("GET", "/api/v1/me/sessions", "", 200))
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d", len(sessions))
	}
	pc.request("DELETE", fmt.Sprintf("/api/v1/me/sessions/%d", sessions[0].ID), "", 204)
	pc.request("GET", "/api/v1/me", "", 401)
}

func TestHTMLAdminProblemsAndPublicPages(t *testing.T) {
	router, database := newTestRouter(t)
	admin := testutil.CreateAdmin(t, database, "html-admin@example.com")
	session := &http.Cookie{Name: "session_token", Value: testutil.CreateSession(t, database, admin.ID)}
	csrf := getCSRFCookie(t, router, "/admin/contests", session)

	// Public pages & redirects
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/admin", http.StatusMovedPermanently},
		{"/admin/problems", http.StatusOK},
		{"/admin/contests/999", http.StatusNotFound},
		{"/admin/contests/abc", http.StatusNotFound},
		{"/admin/problems/999", http.StatusNotFound},
		{"/contests", http.StatusOK},
		{"/contests/999", http.StatusNotFound},
		{"/contests/abc", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.AddCookie(session)
		router.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("GET %s = %d, want %d", tc.path, rec.Code, tc.want)
		}
	}

	// Admin contest create with valid/invalid dates + contest detail page + public contest page
	postHTML := func(path string, vals url.Values, want int) *httptest.ResponseRecorder {
		t.Helper()
		vals.Set("csrf_token", csrf.Value)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, formRequest(http.MethodPost, path, vals, session, csrf))
		if rec.Code != want {
			t.Fatalf("POST %s = %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
		return rec
	}

	postHTML("/admin/contests", url.Values{"title": {"Timed"}, "visibility": {"published"}, "start_at": {"bad-date"}}, http.StatusBadRequest)
	postHTML("/admin/contests", url.Values{"title": {"Timed"}, "visibility": {"published"}, "start_at": {"2026-10-21T10:00"}, "end_at": {"2026-10-21T12:00"}}, http.StatusSeeOther)
	postHTML("/admin/contests/1", url.Values{"title": {""}, "visibility": {"published"}}, http.StatusBadRequest)

	for _, path := range []string{"/admin/contests/1", "/contests/1"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(session)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
	}

	// Admin HTML problem workflows
	postHTML("/admin/problems", url.Values{"title": {"HTML Task"}, "code": {"HT1"}, "statement": {"Stmt"}, "language_metadata": {`["cpp"]`}}, http.StatusSeeOther)
	postHTML("/admin/problems", url.Values{"title": {""}, "code": {"HT1"}}, http.StatusBadRequest)
	postHTML("/admin/problems/1/revisions/1/tests", url.Values{"position": {"-1"}, "input": {"1"}, "output": {"2"}}, http.StatusBadRequest)
	postHTML("/admin/problems/1/revisions/1/tests", url.Values{"position": {"0"}, "is_sample": {"on"}, "input": {"1"}, "output": {"2"}}, http.StatusSeeOther)
	postHTML("/admin/problems/1/revisions/1/publish", url.Values{}, http.StatusSeeOther)
	postHTML("/admin/problems/1/revisions/1/publish", url.Values{}, http.StatusBadRequest)
	postHTML("/admin/problems/1/revisions", url.Values{}, http.StatusSeeOther)
	postHTML("/admin/problems/999/revisions", url.Values{}, http.StatusNotFound)

	// Health endpoint returns 503 when DB is closed
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "not ready") {
		t.Fatalf("health after close = %d %q", rec.Code, rec.Body.String())
	}
}
