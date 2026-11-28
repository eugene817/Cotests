package server_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"cotests/internal/account"
	"cotests/internal/db"
	"cotests/internal/submission"
	"cotests/tests/internal/testutil"
)

func TestMR2HTTPContract(t *testing.T) {
	router, database := newTestRouter(t)
	f := testutil.NewContentFixture(t, database)
	admin := newAPIClient(t, router, testutil.CreateSession(t, database, f.Admin.ID))
	organizer := newAPIClient(t, router, testutil.CreateSession(t, database, f.Organizer.ID))
	participant := newAPIClient(t, router, testutil.CreateSession(t, database, f.Participant.ID))
	outsider := newAPIClient(t, router, testutil.CreateSession(t, database, f.Outsider.ID))
	path := fmt.Sprintf("/api/v1/assignments/%d/submissions", f.Assignment.ID)
	participant.requestKey("POST", path, `{"language":"cpp","source":"original\n"}`, "one", 200)
	saved := decodeResponse[submission.Saved](t, participant.requestKey("POST", path, `{"language":"cpp","source":"original\n"}`, "one", 200))
	if saved.Status != "saved_not_judged" {
		t.Fatal("wrong placeholder status")
	}
	participant.requestKey("POST", path, `{"language":"cpp","source":"different"}`, "one", 409)
	participant.request("POST", path, `{"language":"cpp","source":"original"}`, 400)
	participant.uploadKey(path+"?language=cpp", []byte(strings.Repeat("x", 1500)), "upload", 200)
	participant.uploadKey(path+"?language=cpp", []byte(strings.Repeat("x", (1<<20)+1)), "too-large", 413)
	outsider.requestKey("POST", path, `{"language":"cpp","source":"original"}`, "foreign", 403)
	sp := fmt.Sprintf("/api/v1/submissions/%d", saved.ID)
	if response := participant.request("GET", sp+"/source", "", 200); response.Body.String() != "original\n" {
		t.Fatal("source changed")
	}
	organizer.request("GET", sp+"/source?download=1", "", 200)
	outsider.request("GET", sp+"/source", "", 403)
	participant.request("GET", fmt.Sprintf("/api/v1/artifacts/%d", saved.SourceArtifactID), "", 403)
	participant.request("GET", "/api/v1/submissions?limit=0", "", 400)
	if rows := decodeResponse[[]submission.Saved](t, outsider.request("GET", "/api/v1/submissions", "", 200)); len(rows) != 0 {
		t.Fatal("own history leaked")
	}
	cp := fmt.Sprintf("/api/v1/contests/%d", f.Contest.ID)
	organizer.request("GET", cp+"/submissions", "", 200)
	participant.request("GET", cp+"/submissions", "", 403)
	admin.request("GET", "/api/v1/admin/submissions", "", 200)
	participant.request("GET", "/api/v1/admin/submissions", "", 403)
	organizer.request("POST", sp+"/rejudge", "", 503)
	participant.request("POST", sp+"/rejudge", "", 403)
	participant.request("GET", cp+"/ranking", "", 503)
	admin.request("DELETE", cp, "", 409)
	organizer.request("DELETE", fmt.Sprintf("/api/v1/series/%d/problems/%d", f.Series.ID, f.Assignment.ID), "", 409)
	participant.request("GET", "/api/v1/users?search=org", "", 403)
	organizer.request("GET", "/api/v1/users?search=org", "", 200)
	organizer.request("GET", "/api/v1/users?search=o", "", 400)
	question := decodeResponse[db.Question](t, participant.request("POST", cp+"/questions", `{"body":"Question"}`, 200))
	qp := fmt.Sprintf("/api/v1/questions/%d", question.ID)
	if err := f.Content.SetMember(t.Context(), f.Organizer, f.Contest.ID, f.Outsider.ID, "participant"); err != nil {
		t.Fatal(err)
	}
	outsider.request("GET", qp, "", 403)
	if rows := decodeResponse[[]db.Question](t, outsider.request("GET", cp+"/questions", "", 200)); len(rows) != 0 {
		t.Fatal("question list leaked private body")
	}
	organizer.request("POST", qp+"/replies", `{"body":"Answer"}`, 200)
	participant.request("POST", qp+"/publish", "", 403)
	organizer.request("POST", qp+"/publish", "", 204)
	outsider.request("GET", qp+"/replies", "", 200)
	quotaPath := fmt.Sprintf("/api/v1/admin/users/%d/quotas", f.Participant.ID)
	admin.request("PUT", quotaPath, `{"submission_limit":1,"storage_limit_bytes":1024}`, 204)
	participant.requestKey("POST", path, `{"language":"cpp","source":"second"}`, "two", 409)
	admin.request("GET", quotaPath, "", 200)
	organizer.request("PUT", quotaPath, `{}`, 403)
	organizer.request("POST", cp+"/archive", "", 204)
	organizer.request("POST", cp+"/series", `{"title":"Archived","position":2}`, 409)
	participant.request("POST", cp+"/questions", `{"body":"Archived"}`, 409)
	participant.request("GET", sp+"/source", "", 200)
	audit := admin.request("GET", "/api/v1/admin/audit?limit=100", "", 200)
	if strings.Contains(audit.Body.String(), "original") || strings.Contains(audit.Body.String(), "password1") {
		t.Fatal("audit leaked sensitive payload")
	}
	if !strings.Contains(audit.Body.String(), "submission.save") || !strings.Contains(audit.Body.String(), "question.publish") {
		t.Fatal("audit missing actions")
	}
}

func TestAccountHTTPRotationAndRecovery(t *testing.T) {
	router, database := newTestRouter(t)
	user := testutil.CreateUser(t, database, "user@lifecycle.test")
	client := newAPIClient(t, router, testutil.CreateSession(t, database, user.ID))
	testutil.CreateSession(t, database, user.ID)
	profile := decodeResponse[account.Profile](t, client.request("PUT", "/api/v1/me", `{"name":"New name"}`, 200))
	if profile.Name != "New name" {
		t.Fatal("profile did not update")
	}
	client.request("PUT", "/api/v1/me", `{"name":"x","email":"changed@example.com"}`, 400)
	response := client.request("POST", "/api/v1/me/password", `{"current_password":"password1","password":"password2"}`, 204)
	client.session = sessionCookie(t, response.Result())
	client.request("POST", "/api/v1/me/password", `{"current_password":"password2","password":"password3"}`, 403)
	client.csrf = getCSRFCookie(t, router, "/api/v1/csrf", client.session)
	rows := decodeResponse[[]account.Session](t, client.request("GET", "/api/v1/me/sessions", "", 200))
	if len(rows) != 1 || !rows[0].Current {
		t.Fatal("old sessions survived password rotation")
	}
	token, err := (&account.Service{DB: database}).IssueRecovery(t.Context(), user.Email)
	if err != nil {
		t.Fatal(err)
	}
	anonymous := newAPIClient(t, router, "")
	body, err := json.Marshal(map[string]string{"token": token, "password": "password3"})
	if err != nil {
		t.Fatal(err)
	}
	anonymous.request("POST", "/api/v1/account/recovery", string(body), 204)
	anonymous.request("POST", "/api/v1/account/recovery", string(body), 400)
	client.request("GET", "/api/v1/me", "", 401)
	client = newAPIClient(t, router, testutil.CreateSession(t, database, user.ID))
	client.request("POST", "/api/v1/me/disable", `{"password":"password3"}`, 204)
	client.request("GET", "/api/v1/me", "", 401)
	if _, _, err := db.CreateSession(database, user.ID); err == nil {
		t.Fatal("disabled account obtained session")
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, formRequest("POST", "/login", url.Values{"email": {user.Email}, "password": {"password3"}, "csrf_token": {client.csrf.Value}}, client.csrf, client.session))
	if response.Code != 401 {
		t.Fatalf("disabled login: %d", response.Code)
	}
}

func TestRecoveryAbuseBudget(t *testing.T) {
	router, _ := newTestRouter(t)
	client := newAPIClient(t, router, "")
	for i := 0; i < 10; i++ {
		client.request("POST", "/api/v1/account/recovery", `{"token":"invalid","password":"password1"}`, 400)
	}
	client.request("POST", "/api/v1/account/recovery", `{"token":"invalid","password":"password1"}`, 429)
}
