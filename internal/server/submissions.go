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

func (a *apiHandler) submissionRoutes(r chi.Router) {
	r.Post("/assignments/{id}/submissions", idEndpoint(a.saveSubmission))
	r.Get("/submissions", endpoint(a.ownSubmissions))
	r.Get("/submissions/{id}", idEndpoint(a.getSubmission))
	r.Get("/submissions/{id}/source", a.submissionSource)
	r.Post("/submissions/{id}/rejudge", idEndpoint(a.rejudge))
	r.Get("/contests/{id}/submissions", endpoint(a.contestSubmissions))
	r.Get("/admin/submissions", endpoint(a.allSubmissions))
	r.Get("/contests/{id}/ranking", idEndpoint(a.ranking))
}

func (a *apiHandler) saveSubmission(r *http.Request, id uint) (any, error) {
	actor, err := a.accounts.User(r.Context(), UserFromContext(r.Context()))
	if err != nil {
		return nil, err
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	key := r.Header.Get("Idempotency-Key")
	if media == "multipart/form-data" {
		return upload(r, func(source io.Reader) (any, error) {
			saved, err := a.submissions.Save(r.Context(), actor, id, r.URL.Query().Get("language"), key, source)
			if err != nil {
				return nil, err
			}
			return submission.Present(saved), nil
		})
	}
	input, err := decodeBody[struct {
		Language string `json:"language"`
		Source   string `json:"source"`
	}](r)
	if err != nil {
		return nil, err
	}
	saved, err := a.submissions.Save(r.Context(), actor, id, input.Language, key, strings.NewReader(input.Source))
	if err != nil {
		return nil, err
	}
	return submission.Present(saved), nil
}

func (a *apiHandler) getSubmission(r *http.Request, id uint) (any, error) {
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
	if err := query.Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]submission.Saved, 0, len(rows))
	for i := range rows {
		result = append(result, submission.Present(&rows[i]))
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
	a.serveArtifact(w, r, item, "text/plain; charset=utf-8", "source.txt", r.URL.Query().Get("download") == "1")
}

func (a *apiHandler) rejudge(r *http.Request, id uint) (any, error) {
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

func (a *apiHandler) ranking(r *http.Request, id uint) (any, error) {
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
