package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"cotests/internal/content"
	"cotests/internal/db"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (a *apiHandler) problemRoutes(r chi.Router) {
	r.Get("/problems", endpoint(a.problems))
	r.Post("/problems", endpoint(a.createProblem))
	r.Get("/problems/{id}", endpoint(a.problem))
	r.Put("/problems/{id}", endpoint(a.updateProblem))

	r.Get("/problems/{id}/revisions", endpoint(a.revisions))
	r.Post("/problems/{id}/revisions", endpoint(a.newRevision))
	r.Get("/revisions/{id}", endpoint(a.revision))
	r.Put("/revisions/{id}", endpoint(a.updateRevision))
	r.Post("/revisions/{id}/publish", endpoint(a.publish))

	r.Get("/revisions/{id}/tests", endpoint(a.tests))
	r.Post("/revisions/{id}/tests", idEndpoint(a.saveTest))
	r.Put("/revisions/{id}/tests/{testID}", idEndpoint(a.saveTest))
	r.Delete("/revisions/{id}/tests/{testID}", idEndpoint(a.deleteTest))

	r.Post("/revisions/{id}/pdf", idEndpoint(a.uploadPDF))
	r.Post("/revisions/{id}/imports", idEndpoint(a.previewZIP))
	r.Post("/revisions/{id}/imports/{previewID}/commit", idEndpoint(a.commitZIP))

	r.Get("/artifacts/{id}", a.download)
	r.Post("/artifacts/gc", endpoint(a.gcArtifacts))
}

func (a *apiHandler) gcArtifacts(w http.ResponseWriter, r *http.Request) (any, error) {
	n, err := a.service.Collect(r.Context(), UserFromContext(r.Context()))
	return map[string]int{"removed": n}, err
}

func (a *apiHandler) problems(w http.ResponseWriter, r *http.Request) (any, error) {
	actor := UserFromContext(r.Context())
	if err := a.service.CanAuthor(r.Context(), actor); err != nil {
		return nil, err
	}
	q := a.database(r).Model(&db.Problem{})
	if actor.Role != db.RoleAdmin {
		q = q.Where("owner_id = ?", actor.ID)
	}
	return apiList[db.Problem](r, q, "id DESC")
}

func (a *apiHandler) createProblem(w http.ResponseWriter, r *http.Request) (any, error) {
	actor := UserFromContext(r.Context())
	if err := a.service.CanAuthor(r.Context(), actor); err != nil {
		return nil, err
	}
	input, err := decodeBody[struct {
		Title     string   `json:"title"`
		Code      string   `json:"code"`
		Statement string   `json:"statement"`
		Languages []string `json:"languages"`
		Checker   string   `json:"checker"`
	}](r)
	if err != nil {
		return nil, err
	}
	languages := "[]"
	if input.Languages != nil {
		raw, _ := json.Marshal(input.Languages)
		languages = string(raw)
	}
	problem := &db.Problem{OwnerID: actor.ID, Title: input.Title, Code: input.Code}
	revision := &db.ProblemRevision{Statement: input.Statement, LanguageMetadata: languages, CheckerMetadata: input.Checker}
	if err := db.CreateProblem(a.database(r), problem, revision); err != nil {
		return nil, err
	}
	return map[string]any{"problem": problem, "revision": revision}, nil
}

func (a *apiHandler) problem(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.loadProblem(r)
}

func (a *apiHandler) loadProblem(r *http.Request) (*db.Problem, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	return a.service.ManageProblem(r.Context(), UserFromContext(r.Context()), id)
}

func (a *apiHandler) updateProblem(w http.ResponseWriter, r *http.Request) (any, error) {
	item, err := a.loadProblem(r)
	if err != nil {
		return nil, err
	}
	if item.ArchivedAt != nil {
		return nil, db.ErrArchived
	}
	input, err := decodeBody[struct {
		Title string `json:"title"`
		Code  string `json:"code"`
	}](r)
	if err != nil {
		return nil, err
	}
	input.Title = strings.TrimSpace(input.Title)
	input.Code = strings.TrimSpace(input.Code)
	if input.Title == "" || input.Code == "" || len(input.Title) > 300 || len(input.Code) > 64 {
		return nil, content.ValidationError{Message: "Invalid title or code"}
	}
	err = db.Write(a.database(r), func(tx *gorm.DB) error {
		fresh, err := db.GetProblem(tx, item.ID)
		if err != nil {
			return err
		}
		if fresh.ArchivedAt != nil {
			return db.ErrArchived
		}
		return tx.Model(item).Updates(map[string]any{"title": input.Title, "code": input.Code}).Error
	})
	item.Title = input.Title
	item.Code = input.Code
	return item, err
}

func (a *apiHandler) revisions(w http.ResponseWriter, r *http.Request) (any, error) {
	problem, err := a.loadProblem(r)
	if err != nil {
		return nil, err
	}
	return apiList[db.ProblemRevision](r, a.database(r).Where("problem_id = ?", problem.ID), "number DESC")
}

func (a *apiHandler) newRevision(w http.ResponseWriter, r *http.Request) (any, error) {
	problem, err := a.loadProblem(r)
	if err != nil {
		return nil, err
	}
	return db.CreateDraftRevision(a.database(r), problem.ID)
}

func (a *apiHandler) revision(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.loadRevision(r)
}

func (a *apiHandler) loadRevision(r *http.Request) (*db.ProblemRevision, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	return a.service.Revision(r.Context(), UserFromContext(r.Context()), id)
}

func (a *apiHandler) updateRevision(w http.ResponseWriter, r *http.Request) (any, error) {
	item, err := a.loadRevision(r)
	if err != nil {
		return nil, err
	}
	if item.State != db.RevisionDraft {
		return nil, content.ErrConflict
	}
	input, err := decodeBody[struct {
		Statement       string   `json:"statement"`
		Languages       []string `json:"languages"`
		Checker         string   `json:"checker"`
		TimeLimitMillis *int64   `json:"time_limit_millis"`
		MemoryLimitKiB  *int64   `json:"memory_limit_kib"`
	}](r)
	if err != nil {
		return nil, err
	}
	if input.Languages == nil {
		input.Languages = []string{}
	}
	raw, _ := json.Marshal(input.Languages)
	item.Statement = input.Statement
	item.LanguageMetadata = string(raw)
	item.CheckerMetadata = input.Checker
	item.TimeLimitMillis = input.TimeLimitMillis
	item.MemoryLimitKiB = input.MemoryLimitKiB
	return item, db.UpdateDraftRevision(a.database(r), item)
}

func (a *apiHandler) publish(w http.ResponseWriter, r *http.Request) (any, error) {
	item, err := a.loadRevision(r)
	if err != nil {
		return nil, err
	}
	if item.State != db.RevisionDraft {
		return nil, content.ErrConflict
	}
	return nil, db.PublishRevision(a.database(r), item.ID, time.Now())
}

func (a *apiHandler) tests(w http.ResponseWriter, r *http.Request) (any, error) {
	revision, err := a.loadRevision(r)
	if err != nil {
		return nil, err
	}
	return apiList[db.TestCase](r, a.database(r).Where("problem_revision_id = ?", revision.ID), "position")
}

func (a *apiHandler) saveTest(r *http.Request, id uint) (any, error) {
	var tid uint
	if r.Method == http.MethodPut {
		var err error
		if tid, err = routeID(r, "testID"); err != nil {
			return nil, err
		}
	}
	input, err := decodeBody[content.TestInput](r)
	if err != nil {
		return nil, err
	}
	return a.service.SaveTest(r.Context(), UserFromContext(r.Context()), id, tid, input)
}

func (a *apiHandler) deleteTest(r *http.Request, id uint) (any, error) {
	tid, err := routeID(r, "testID")
	if err != nil {
		return nil, err
	}
	return nil, a.service.DeleteTest(r.Context(), UserFromContext(r.Context()), id, tid)
}

func (a *apiHandler) uploadPDF(r *http.Request, id uint) (any, error) {
	if _, err := a.service.Revision(r.Context(), UserFromContext(r.Context()), id); err != nil {
		return nil, err
	}
	return upload(r, func(source io.Reader) (any, error) {
		return a.service.UploadPDF(r.Context(), UserFromContext(r.Context()), id, source)
	})
}

func (a *apiHandler) previewZIP(r *http.Request, id uint) (any, error) {
	if _, err := a.service.Revision(r.Context(), UserFromContext(r.Context()), id); err != nil {
		return nil, err
	}
	return upload(r, func(source io.Reader) (any, error) {
		return a.service.PreviewZIP(r.Context(), UserFromContext(r.Context()), id, source)
	})
}

func (a *apiHandler) commitZIP(r *http.Request, id uint) (any, error) {
	pid, err := routeID(r, "previewID")
	if err != nil {
		return nil, err
	}
	return nil, a.service.CommitZIP(r.Context(), UserFromContext(r.Context()), id, pid)
}

func (a *apiHandler) download(w http.ResponseWriter, r *http.Request) {
	id, err := routeID(r, "id")
	if err != nil {
		apiError(w, err)
		return
	}
	item, err := a.service.Artifact(r.Context(), UserFromContext(r.Context()), id)
	if err != nil {
		apiError(w, err)
		return
	}
	a.serveArtifact(w, r, item, item.ContentType, item.Filename, true)
}
