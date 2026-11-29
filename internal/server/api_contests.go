package server

import (
	"net/http"
	"time"

	"cotests/internal/db"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (a *apiHandler) contestRoutes(r chi.Router) {
	r.Get("/contests", endpoint(a.contests))
	r.Post("/contests", endpoint(a.createContest))
	r.Get("/contests/{id}", endpoint(a.contest))
	r.Put("/contests/{id}", endpoint(a.updateContest))
	r.Delete("/contests/{id}", idEndpoint(a.deleteContest))

	r.Get("/contests/{id}/members", endpoint(a.members))
	r.Put("/contests/{id}/members", idEndpoint(a.setMember))
	r.Delete("/contests/{id}/members/{userID}", idEndpoint(a.deleteMember))

	r.Get("/contests/{id}/series", endpoint(a.listSeries))
	r.Post("/contests/{id}/series", idEndpoint(a.saveSeries))
	r.Put("/contests/{id}/series/order", idEndpoint(a.orderSeries))
	r.Put("/series/{id}", idEndpoint(a.saveSeries))
	r.Delete("/series/{id}", idEndpoint(a.deleteSeries))

	r.Get("/series/{id}/problems", idEndpoint(a.assignments))
	r.Post("/series/{id}/problems", idEndpoint(a.assign))
	r.Put("/series/{id}/problems/order", idEndpoint(a.orderProblems))
	r.Delete("/series/{id}/problems/{assignmentID}", idEndpoint(a.unassign))

	r.Get("/assignments/{id}", idEndpoint(func(r *http.Request, id uint) (any, error) {
		return a.service.Statement(r.Context(), UserFromContext(r.Context()), id)
	}))
}

func (a *apiHandler) manager(r *http.Request) (uint, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return 0, err
	}
	return id, a.service.ManageContest(r.Context(), UserFromContext(r.Context()), id)
}

type contestInput struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Visibility  string     `json:"visibility"`
	StartAt     *time.Time `json:"start_at"`
	EndAt       *time.Time `json:"end_at"`
}

func (i contestInput) model() *db.Contest {
	return &db.Contest{Title: i.Title, Description: i.Description, Visibility: i.Visibility, StartAt: i.StartAt, EndAt: i.EndAt}
}

func (a *apiHandler) contests(w http.ResponseWriter, r *http.Request) (any, error) {
	query := a.database(r).Model(&db.Contest{})
	actor := UserFromContext(r.Context())
	if actor == nil || actor.Role != db.RoleAdmin {
		if actor == nil {
			query = query.Where("visibility = ?", db.ContestPublished)
		} else {
			query = query.Where("visibility = ? OR id IN (SELECT contest_id FROM contest_memberships WHERE user_id = ? AND role = ?)", db.ContestPublished, actor.ID, "organizer")
		}
	}
	return apiList[db.Contest](r, query, "id DESC")
}

func (a *apiHandler) createContest(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	input, err := decodeBody[contestInput](r)
	if err != nil {
		return nil, err
	}
	item := input.model()
	return item, db.CreateContest(a.database(r), item)
}

func (a *apiHandler) contest(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.loadContest(r)
}

func (a *apiHandler) loadContest(r *http.Request) (*db.Contest, error) {
	id, err := routeID(r, "id")
	if err != nil {
		return nil, err
	}
	item, err := db.GetContest(a.database(r), id)
	if err != nil {
		return nil, err
	}
	if item.Visibility != db.ContestPublished {
		if err := a.service.ManageContest(r.Context(), UserFromContext(r.Context()), id); err != nil {
			return nil, err
		}
	}
	return item, nil
}

func (a *apiHandler) updateContest(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := a.manager(r)
	if err != nil {
		return nil, err
	}
	input, err := decodeBody[contestInput](r)
	if err != nil {
		return nil, err
	}
	item := input.model()
	item.ID = id
	return item, db.UpdateContest(a.database(r), item)
}

func (a *apiHandler) deleteContest(r *http.Request, id uint) (any, error) {
	if err := apiAdmin(r); err != nil {
		return nil, err
	}
	return nil, db.DeleteContest(a.database(r), id)
}

func (a *apiHandler) members(w http.ResponseWriter, r *http.Request) (any, error) {
	id, err := a.manager(r)
	if err != nil {
		return nil, err
	}
	return apiList[db.ContestMembership](r, a.database(r).Where("contest_id = ?", id), "id")
}

func (a *apiHandler) setMember(r *http.Request, id uint) (any, error) {
	input, err := decodeBody[struct {
		UserID uint   `json:"user_id"`
		Role   string `json:"role"`
	}](r)
	if err != nil {
		return nil, err
	}
	return nil, a.service.SetMember(r.Context(), UserFromContext(r.Context()), id, input.UserID, input.Role)
}

func (a *apiHandler) deleteMember(r *http.Request, id uint) (any, error) {
	uid, err := routeID(r, "userID")
	if err != nil {
		return nil, err
	}
	return nil, a.service.RemoveMember(r.Context(), UserFromContext(r.Context()), id, uid)
}

func (a *apiHandler) listSeries(w http.ResponseWriter, r *http.Request) (any, error) {
	contest, err := a.loadContest(r)
	if err != nil {
		return nil, err
	}
	return apiList[db.Series](r, a.database(r).Where("contest_id = ?", contest.ID), "position")
}

func (a *apiHandler) saveSeries(r *http.Request, id uint) (any, error) {
	item := &db.Series{ContestID: id}
	if r.Method == http.MethodPut {
		var err error
		if item, err = a.service.Series(r.Context(), UserFromContext(r.Context()), id); err != nil {
			return nil, err
		}
	}
	input, err := decodeBody[struct {
		Title     string     `json:"title"`
		Position  int        `json:"position"`
		StartAt   *time.Time `json:"start_at"`
		EndAt     *time.Time `json:"end_at"`
		ReleaseAt *time.Time `json:"release_at"`
	}](r)
	if err != nil {
		return nil, err
	}
	item.Title = input.Title
	item.Position = input.Position
	item.StartAt = input.StartAt
	item.EndAt = input.EndAt
	item.ReleaseAt = input.ReleaseAt
	return item, a.service.SaveSeries(r.Context(), UserFromContext(r.Context()), item)
}

func (a *apiHandler) deleteSeries(r *http.Request, id uint) (any, error) {
	if _, err := a.service.Series(r.Context(), UserFromContext(r.Context()), id); err != nil {
		return nil, err
	}
	return nil, db.DeleteSeries(a.database(r), id)
}

func (a *apiHandler) orderSeries(r *http.Request, id uint) (any, error) {
	input, err := decodeBody[struct {
		IDs []uint `json:"ids"`
	}](r)
	if err != nil {
		return nil, err
	}
	return nil, a.service.ReorderSeries(r.Context(), UserFromContext(r.Context()), id, input.IDs)
}

func (a *apiHandler) orderProblems(r *http.Request, id uint) (any, error) {
	input, err := decodeBody[struct {
		IDs []uint `json:"ids"`
	}](r)
	if err != nil {
		return nil, err
	}
	return nil, a.service.ReorderProblems(r.Context(), UserFromContext(r.Context()), id, input.IDs)
}

func (a *apiHandler) assignments(r *http.Request, id uint) (any, error) {
	series, err := db.GetSeries(a.database(r), id)
	if err != nil {
		return nil, err
	}
	if err := a.service.CanReadSeries(r.Context(), UserFromContext(r.Context()), series); err != nil {
		return nil, err
	}
	return apiList[db.SeriesProblem](r, a.database(r).Where("series_id = ?", id), "position")
}

func (a *apiHandler) assign(r *http.Request, id uint) (any, error) {
	input, err := decodeBody[struct {
		RevisionID uint   `json:"revision_id"`
		Code       string `json:"code"`
		Position   int    `json:"position"`
	}](r)
	if err != nil {
		return nil, err
	}
	item := &db.SeriesProblem{SeriesID: id, PublishedRevisionID: input.RevisionID, Code: input.Code, Position: input.Position}
	return item, a.service.Assign(r.Context(), UserFromContext(r.Context()), item)
}

func (a *apiHandler) unassign(r *http.Request, id uint) (any, error) {
	series, err := a.service.Series(r.Context(), UserFromContext(r.Context()), id)
	if err != nil {
		return nil, err
	}
	if err := db.EditableContest(a.database(r), series.ContestID); err != nil {
		return nil, err
	}
	aid, err := routeID(r, "assignmentID")
	if err != nil {
		return nil, err
	}
	return nil, db.Write(a.database(r), func(tx *gorm.DB) error {
		if err := db.EditableContest(tx, series.ContestID); err != nil {
			return err
		}
		result := tx.Where("id = ? AND series_id = ?", aid, id).Delete(&db.SeriesProblem{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}
