package server

import (
	"io"
	"mime"
	"net/http"
	"strings"

	"cotests/internal/db"
	"cotests/internal/judge"
	"cotests/internal/submission"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (a *apiHandler) mr2Routes(r chi.Router) {
	r.Post("/assignments/{id}/submissions", endpoint(a.saveSubmission))
	r.Get("/submissions", endpoint(a.ownSubmissions))
	r.Get("/submissions/{id}", endpoint(a.getSubmission))
	r.Get("/submissions/{id}/source", a.submissionSource)
	r.Post("/submissions/{id}/rejudge", endpoint(a.rejudge))
	r.Get("/contests/{id}/submissions", endpoint(a.contestSubmissions))
	r.Get("/admin/submissions", endpoint(a.allSubmissions))
	r.Get("/contests/{id}/ranking", endpoint(a.ranking))
	a.accountRoutes(r)
	a.administrationRoutes(r)
}

func (a *apiHandler) saveSubmission(w http.ResponseWriter, r *http.Request) (any, error) {
	actor, err := a.accounts.User(r.Context(), UserFromContext(r.Context()))
	if err != nil {
		return nil, err
	}
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	save := func(language string, source io.Reader) (any, error) {
		item, err := a.submissions.Save(r.Context(), actor, id, language, r.Header.Get("Idempotency-Key"), source)
		if err != nil {
			return nil, err
		}
		return submission.Present(item), nil
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media == "multipart/form-data" {
		return upload(r, func(source io.Reader) (any, error) { return save(r.URL.Query().Get("language"), source) })
	}
	var input struct {
		Language string `json:"language"`
		Source   string `json:"source"`
	}
	if err := decodeJSON(r, &input); err != nil {
		return nil, err
	}
	return save(input.Language, strings.NewReader(input.Source))
}

func (a *apiHandler) getSubmission(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	item, err := a.submissions.Get(r.Context(), UserFromContext(r.Context()), id)
	if err != nil {
		return nil, err
	}
	return submission.Present(item), nil
}

func (a *apiHandler) listSubmissions(r *http.Request, query *gorm.DB) (any, error) {
	query, err := pagination(r, query)
	if err != nil {
		return nil, err
	}
	var rows []db.Submission
	if err := query.Order("submissions.id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := []submission.Saved{}
	for _, row := range rows {
		result = append(result, submission.Present(&row))
	}
	return result, nil
}

func (a *apiHandler) ownSubmissions(w http.ResponseWriter, r *http.Request) (any, error) {
	actor, err := a.accounts.User(r.Context(), UserFromContext(r.Context()))
	if err != nil {
		return nil, err
	}
	query := a.database(r).Where("author_id = ?", actor.ID)
	if raw := r.URL.Query().Get("assignment_id"); raw != "" {
		id, err := parseID(raw)
		if err != nil {
			return nil, err
		}
		query = query.Where("assignment_id = ?", id)
	}
	return a.listSubmissions(r, query)
}

func (a *apiHandler) contestSubmissions(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := a.manager(r)
	if err != nil {
		return nil, err
	}
	return a.listSubmissions(r, a.database(r).Where(`assignment_id IN
		(SELECT sp.id FROM series_problems sp JOIN series s ON s.id = sp.series_id WHERE s.contest_id = ?)`, id))
}

func (a *apiHandler) allSubmissions(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	query := a.database(r)
	for _, field := range []string{"author_id", "assignment_id"} {
		if raw := r.URL.Query().Get(field); raw != "" {
			id, err := parseID(raw)
			if err != nil {
				return nil, err
			}
			query = query.Where(field+" = ?", id)
		}
	}
	return a.listSubmissions(r, query)
}

func (a *apiHandler) submissionSource(w http.ResponseWriter, r *http.Request) {
	id, err := routeID(r, "id")
	if err != nil {
		apiError(w, err)
		return
	}
	item, err := a.submissions.Source(r.Context(), UserFromContext(r.Context()), id)
	if err != nil {
		apiError(w, err)
		return
	}
	file, err := a.service.Store.Open(item)
	if err != nil {
		apiError(w, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="source.txt"`)
	}
	http.ServeContent(w, r, "source.txt", item.CreatedAt, file)
}

func (a *apiHandler) rejudge(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	actor := UserFromContext(r.Context())
	item, err := a.submissions.Get(r.Context(), actor, id)
	if err != nil {
		return nil, err
	}
	var assignment db.SeriesProblem
	if err := a.database(r).First(&assignment, item.AssignmentID).Error; err != nil {
		return nil, err
	}
	if _, err := a.service.Series(r.Context(), actor, assignment.SeriesID); err != nil {
		return nil, err
	}
	return nil, judge.ErrUnavailable
}

func (a *apiHandler) ranking(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	if err := a.service.CanAsk(r.Context(), UserFromContext(r.Context()), id); err != nil {
		return nil, err
	}
	return nil, judge.ErrUnavailable
}

// Use the same bounded authentication budget for expensive account operations.
func (a *apiHandler) accountAttempt(w http.ResponseWriter, r *http.Request) bool {
	if !a.pages.allowAuthAttempt(r, "account:"+r.RemoteAddr) {
		jsonResponse(w, 429, map[string]any{"error": map[string]string{"code": "rate_limit", "message": "Please wait before trying again"}})
		return false
	}
	select {
	case a.pages.authWork <- struct{}{}:
		return true
	default:
		jsonResponse(w, 429, map[string]any{"error": map[string]string{"code": "rate_limit", "message": "Please wait before trying again"}})
		return false
	}
}

func sessionToken(r *http.Request) string {
	cookie, err := r.Cookie("session_token")
	if err != nil {
		return ""
	}
	return cookie.Value
}
