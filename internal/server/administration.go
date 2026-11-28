package server

import (
	"net/http"
	"strings"

	"cotests/internal/account"
	"cotests/internal/content"
	"cotests/internal/db"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (a *apiHandler) administrationRoutes(r chi.Router) {
	r.Get("/users", endpoint(a.lookupUsers))
	r.Get("/admin/users", endpoint(a.listUsers))
	r.Put("/admin/users/{id}/disabled", endpoint(a.setDisabled))
	r.Get("/admin/users/{id}/quotas", endpoint(a.quotas))
	r.Put("/admin/users/{id}/quotas", endpoint(a.setQuotas))
	r.Get("/admin/audit", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		if err := apiAdmin(r); err != nil {
			return nil, err
		}
		return apiList[db.AuditEvent](r, a.database(r), "id DESC")
	}))
	r.Post("/contests/{id}/archive", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := a.manager(r)
		if err != nil {
			return nil, err
		}
		return nil, a.service.ArchiveContest(r.Context(), UserFromContext(r.Context()), id)
	}))
	r.Post("/problems/{id}/archive", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		item, err := a.loadProblem(r)
		if err != nil {
			return nil, err
		}
		return nil, a.service.ArchiveProblem(r.Context(), UserFromContext(r.Context()), item.ID)
	}))
	r.Get("/contests/{id}/questions", endpoint(a.questions))
	r.Post("/contests/{id}/questions", endpoint(a.ask))
	r.Get("/questions/{id}", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := routeID(r, "id")
		if err != nil {
			return nil, err
		}
		return a.service.Question(r.Context(), UserFromContext(r.Context()), id)
	}))
	r.Get("/questions/{id}/replies", endpoint(a.replies))
	r.Post("/questions/{id}/replies", endpoint(a.reply))
	r.Post("/questions/{id}/publish", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := routeID(r, "id")
		if err != nil {
			return nil, err
		}
		return nil, a.service.PublishQuestion(r.Context(), UserFromContext(r.Context()), id)
	}))
}

func (a *apiHandler) lookupUsers(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := a.service.CanAuthor(r.Context(), UserFromContext(r.Context())); err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search")))
	if len(search) < 3 || len(search) > 200 {
		return nil, content.ValidationError{Message: "search must contain 3..200 bytes"}
	}
	search = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)
	type user struct {
		ID    uint   `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	return apiList[user](r, a.database(r).Model(&db.User{}).Select("id, email, name").Where("disabled_at IS NULL").Where("LOWER(email) LIKE ? ESCAPE '!' OR LOWER(name) LIKE ? ESCAPE '!'", "%"+search+"%", "%"+search+"%"), "id")
}

func (a *apiHandler) listUsers(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	query, err := pagination(r, a.database(r))
	if err != nil {
		return nil, err
	}
	var rows []db.User
	if err := query.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := []account.Profile{}
	for _, row := range rows {
		result = append(result, account.Present(&row))
	}
	return result, nil
}

func (a *apiHandler) setDisabled(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	var input struct {
		Disabled *bool  `json:"disabled"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		return nil, err
	}
	if input.Disabled == nil {
		return nil, content.ValidationError{Message: "disabled is required"}
	}
	return nil, a.accounts.SetDisabled(r.Context(), UserFromContext(r.Context()), id, *input.Disabled, input.Password)
}

func (a *apiHandler) quotas(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	var user db.User
	if err := a.database(r).First(&user, id).Error; err != nil {
		return nil, err
	}
	var bytes, submissions int64
	if err := a.database(r).Model(&db.Artifact{}).Select("COALESCE(SUM(size_bytes),0)").Where("owner_id = ?", id).Scan(&bytes).Error; err != nil {
		return nil, err
	}
	if err := a.database(r).Model(&db.Submission{}).Where("author_id = ?", id).Count(&submissions).Error; err != nil {
		return nil, err
	}
	storageLimit, submissionLimit := a.service.Store.MaxOwnerBytes, a.submissions.MaxSubmissions
	if user.StorageLimitBytes != nil {
		storageLimit = *user.StorageLimitBytes
	}
	if user.SubmissionLimit != nil {
		submissionLimit = *user.SubmissionLimit
	}
	return map[string]any{"user_id": id, "used_bytes": bytes, "submissions": submissions, "storage_limit_bytes": user.StorageLimitBytes, "submission_limit": user.SubmissionLimit, "effective_storage_limit_bytes": storageLimit, "effective_submission_limit": submissionLimit, "global_storage_limit_bytes": a.service.Store.MaxTotalBytes}, nil
}

func (a *apiHandler) setQuotas(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	var input struct {
		StorageLimitBytes *int64 `json:"storage_limit_bytes"`
		SubmissionLimit   *int   `json:"submission_limit"`
	}
	if err := decodeJSON(r, &input); err != nil {
		return nil, err
	}
	if input.StorageLimitBytes != nil && *input.StorageLimitBytes < 0 || input.SubmissionLimit != nil && *input.SubmissionLimit < 0 {
		return nil, content.ValidationError{Message: "quotas must be non-negative or null"}
	}
	err = db.Write(a.database(r), func(tx *gorm.DB) error {
		if _, err := db.ActiveUser(tx, UserFromContext(r.Context()).ID); err != nil {
			return err
		}
		var user db.User
		if err := tx.First(&user, id).Error; err != nil {
			return err
		}
		if err := tx.Model(&user).Updates(map[string]any{"storage_limit_bytes": input.StorageLimitBytes, "submission_limit": input.SubmissionLimit}).Error; err != nil {
			return err
		}
		return db.Audit(tx, "account.quotas", "user", id)
	})
	return nil, err
}

func (a *apiHandler) questions(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	actor := UserFromContext(r.Context())
	if err := a.service.CanAsk(r.Context(), actor, id); err != nil {
		return nil, err
	}
	query := a.database(r).Where("contest_id = ?", id)
	if err := a.service.ManageContest(r.Context(), actor, id); err != nil {
		if err != content.ErrForbidden {
			return nil, err
		}
		query = query.Where("public = ? OR author_id = ?", true, actor.ID)
	}
	return apiList[db.Question](r, query, "id DESC")
}

func (a *apiHandler) ask(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	var input struct {
		AssignmentID *uint  `json:"assignment_id"`
		Body         string `json:"body"`
	}
	if err := decodeJSON(r, &input); err != nil {
		return nil, err
	}
	return a.service.Ask(r.Context(), UserFromContext(r.Context()), id, input.AssignmentID, input.Body)
}

func (a *apiHandler) replies(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	if _, err := a.service.Question(r.Context(), UserFromContext(r.Context()), id); err != nil {
		return nil, err
	}
	return apiList[db.Reply](r, a.database(r).Where("question_id = ?", id), "id")
}

func (a *apiHandler) reply(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	var input struct {
		Body string `json:"body"`
	}
	if err := decodeJSON(r, &input); err != nil {
		return nil, err
	}
	return a.service.Reply(r.Context(), UserFromContext(r.Context()), id, input.Body)
}
