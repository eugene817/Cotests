package server_test

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"cotests/internal/server"
	"cotests/static"
	"cotests/tests/internal/testutil"

	"gorm.io/gorm"
)

const csrfCookieName = "csrf_token"

func newTestRouter(t *testing.T) (http.Handler, *gorm.DB) {
	t.Helper()

	database := testutil.NewDatabase(t)
	tpl := template.Must(template.New("pages").Parse(`
{{define "layout"}}{{.Content}}{{end}}
{{define "home"}}home{{end}}
{{define "auth_form"}}{{.Error}}<form><input value="{{.CSRFToken}}"></form>{{end}}
{{define "auth_form_content"}}{{.Error}}<form><input value="{{.CSRFToken}}"></form>{{end}}
{{define "admin"}}admin{{end}}
{{define "contest_detail"}}contest detail{{end}}
{{define "contest_card"}}{{.Title}}{{end}}
{{define "contest_list"}}{{range .}}{{template "contest_card" .}}{{else}}No contests yet{{end}}{{end}}
{{define "admin_error"}}{{.Error}}{{end}}
{{define "public_contests"}}public contests{{end}}
{{define "public_contest"}}public contest{{end}}
{{define "participant_problem"}}participant problem{{end}}
{{define "submissions"}}submissions{{end}}
{{define "submission_detail"}}submission detail{{end}}
{{define "submission_feedback"}}{{.Error}}{{.Status}}{{end}}
{{define "problems"}}problems{{end}}
{{define "problem_detail"}}problem detail{{end}}`))
	return server.NewRouter(database, http.NotFoundHandler(), tpl, server.Config{SecureCookies: true, ArtifactDir: t.TempDir(), MaxArtifactBytes: 1024}), database
}

func newRealTemplateRouter(t *testing.T) (http.Handler, *gorm.DB, string) {
	t.Helper()

	database := testutil.NewDatabase(t)
	tpl, err := template.ParseFS(static.FS(), "templates/*.html")
	if err != nil {
		t.Fatalf("parse real templates: %v", err)
	}
	artifactDir := t.TempDir()
	return server.NewRouter(database, http.FileServer(http.FS(static.FS())), tpl, server.Config{
		SecureCookies:    true,
		ArtifactDir:      artifactDir,
		MaxArtifactBytes: 1 << 20,
	}), database, artifactDir
}

func getCSRFCookie(t *testing.T, router http.Handler, path string, cookies ...*http.Cookie) *http.Cookie {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == csrfCookieName {
			return cookie
		}
	}
	t.Fatal("CSRF cookie not set")
	return nil
}

func formRequest(method, path string, values url.Values, cookies ...*http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	return req
}

func sessionCookie(t *testing.T, response *http.Response) *http.Cookie {
	t.Helper()

	for _, cookie := range response.Cookies() {
		if cookie.Name == "session_token" {
			return cookie
		}
	}
	t.Fatal("session cookie not set")
	return nil
}
