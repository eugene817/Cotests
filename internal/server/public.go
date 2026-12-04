package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"cotests/internal/content"
	"cotests/internal/db"
)

const maxSamplePreviewBytes = 64 << 10

func (h *Handler) PublicContests(w http.ResponseWriter, r *http.Request) {
	contests, err := db.ListPublicContests(h.DB.WithContext(r.Context()))
	if err != nil {
		log.Printf("list public contests: %v", err)
		http.Error(w, "Could not load contests.", http.StatusInternalServerError)
		return
	}
	now := time.Now().UTC()
	cards := make([]PublicContestCard, 0, len(contests))
	for _, contest := range contests {
		cards = append(cards, PublicContestCard{
			Contest: contest,
			Status:  scheduleStatus(now, contest.StartAt, contest.EndAt, nil, contest.ArchivedAt != nil),
		})
	}
	data := PageData{
		Title:        "Contests",
		User:         UserFromContext(r.Context()),
		Template:     "public_contests",
		Contests:     contests,
		ContestCards: cards,
	}
	h.render(w, "layout", h.withCSRFToken(w, r, data))
}

func (h *Handler) PublicContest(w http.ResponseWriter, r *http.Request) {
	contestID, err := routeID(r, "contestID")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	database := h.DB.WithContext(ctx)
	contest, err := db.GetPublicContest(database, contestID)
	if err != nil {
		renderLoadError(w, r, err, "get public contest", "Could not load contest.")
		return
	}
	seriesList, err := db.ListSeries(database, contest.ID)
	if err != nil {
		log.Printf("list public series: %v", err)
		http.Error(w, "Could not load series.", http.StatusInternalServerError)
		return
	}
	user := UserFromContext(ctx)
	now := time.Now().UTC()
	views := make([]PublicSeriesView, 0, len(seriesList))
	for _, item := range seriesList {
		view := PublicSeriesView{
			Series: item,
			Status: scheduleStatus(now, item.StartAt, item.EndAt, item.ReleaseAt, contest.ArchivedAt != nil),
		}
		err := h.Content.CanReadSeries(ctx, user, &item)
		switch {
		case err == nil:
			tasks, err := db.ListSeriesTasks(database, item.ID)
			if err != nil {
				log.Printf("list series tasks: %v", err)
				http.Error(w, "Could not load series tasks.", http.StatusInternalServerError)
				return
			}
			view.CanRead = true
			view.Tasks = tasks
		case errors.Is(err, content.ErrUnauthorized):
			view.NeedLogin = true
			view.AccessHint = "Sign in as a contest participant to view released tasks."
		case errors.Is(err, content.ErrForbidden):
			view.AccessHint = seriesAccessHint(now, contest, &item)
		default:
			log.Printf("check series access: %v", err)
			http.Error(w, "Could not load series.", http.StatusInternalServerError)
			return
		}
		views = append(views, view)
	}
	data := PageData{
		Title:         contest.Title,
		User:          user,
		Template:      "public_contest",
		Contest:       contest,
		ContestStatus: scheduleStatus(now, contest.StartAt, contest.EndAt, nil, contest.ArchivedAt != nil),
		Series:        seriesList,
		PublicSeries:  views,
	}
	h.render(w, "layout", h.withCSRFToken(w, r, data))
}

func (h *Handler) PublicAssignment(w http.ResponseWriter, r *http.Request) {
	contestID, err := routeID(r, "contestID")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	assignmentID, err := routeID(r, "assignmentID")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	database := h.DB.WithContext(ctx)
	contest, err := db.GetPublicContest(database, contestID)
	if err != nil {
		renderLoadError(w, r, err, "get public contest", "Could not load contest.")
		return
	}
	var assignment db.SeriesProblem
	if err := database.First(&assignment, assignmentID).Error; err != nil {
		renderLoadError(w, r, err, "get assignment", "Could not load task.")
		return
	}
	series, err := db.GetSeries(database, assignment.SeriesID)
	if err != nil {
		renderLoadError(w, r, err, "get series", "Could not load task.")
		return
	}
	if series.ContestID != contest.ID {
		http.NotFound(w, r)
		return
	}

	user := UserFromContext(ctx)
	now := time.Now().UTC()
	seriesStatus := scheduleStatus(now, series.StartAt, series.EndAt, series.ReleaseAt, contest.ArchivedAt != nil)
	release := series.ReleaseAt
	if release == nil {
		release = series.StartAt
	}

	stmt, err := h.Content.Statement(ctx, user, assignmentID)
	if err != nil {
		if errors.Is(err, content.ErrUnauthorized) || errors.Is(err, content.ErrForbidden) {
			status := http.StatusForbidden
			needLogin := false
			msg := seriesAccessHint(now, contest, series)
			if errors.Is(err, content.ErrUnauthorized) {
				status = http.StatusUnauthorized
				needLogin = true
				msg = "Sign in as a contest participant to read this task statement."
			}
			data := h.withCSRFToken(w, r, PageData{
				Title:         contest.Title,
				User:          user,
				Template:      "participant_problem",
				Contest:       contest,
				ContestStatus: scheduleStatus(now, contest.StartAt, contest.EndAt, nil, contest.ArchivedAt != nil),
				ProblemView: &ParticipantProblemView{
					AssignmentID:  assignmentID,
					SeriesID:      series.ID,
					SeriesTitle:   series.Title,
					SeriesStatus:  seriesStatus,
					Code:          assignment.Code,
					AccessDenied:  true,
					NeedLogin:     needLogin,
					AccessMessage: msg,
					ReleasedAt:    release,
				},
			})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(status)
			h.render(w, "layout", data)
			return
		}
		renderLoadError(w, r, err, "load statement", "Could not load task.")
		return
	}

	var languages []string
	if stmt.Languages != "" {
		_ = json.Unmarshal([]byte(stmt.Languages), &languages)
	}
	samples := make([]SampleView, 0, len(stmt.Samples))
	for _, sample := range stmt.Samples {
		inText, inTrunc := h.readSamplePreview(r, user, sample.InputArtifactID)
		outText, outTrunc := h.readSamplePreview(r, user, sample.OutputArtifactID)
		samples = append(samples, SampleView{
			Position:         sample.Position,
			InputArtifactID:  sample.InputArtifactID,
			OutputArtifactID: sample.OutputArtifactID,
			InputText:        inText,
			OutputText:       outText,
			InputTruncated:   inTrunc,
			OutputTruncated:  outTrunc,
		})
	}
	submitErr := h.Content.CanSubmit(ctx, user, series.ID)
	canSubmit := submitErr == nil
	submitHint := "Source submission UI will be added in the next milestone; judging is currently unavailable."
	if !canSubmit {
		submitHint = "Read-only access: the submission window is closed or your role is not participant."
	}

	data := PageData{
		Title:         stmt.Code + " · " + stmt.Title,
		User:          user,
		Template:      "participant_problem",
		Contest:       contest,
		ContestStatus: scheduleStatus(now, contest.StartAt, contest.EndAt, nil, contest.ArchivedAt != nil),
		ProblemView: &ParticipantProblemView{
			AssignmentID:    stmt.AssignmentID,
			SeriesID:        series.ID,
			SeriesTitle:     series.Title,
			SeriesStatus:    seriesStatus,
			RevisionID:      stmt.RevisionID,
			Title:           stmt.Title,
			Code:            stmt.Code,
			Statement:       stmt.Statement,
			PDFArtifactID:   stmt.PDFArtifactID,
			TimeLimitMillis: stmt.TimeLimitMillis,
			MemoryLimitKiB:  stmt.MemoryLimitKiB,
			Languages:       languages,
			Samples:         samples,
			CanSubmit:       canSubmit,
			SubmitHint:      submitHint,
			ReleasedAt:      release,
		},
	}
	h.render(w, "layout", h.withCSRFToken(w, r, data))
}

func (h *Handler) readSamplePreview(r *http.Request, user *db.User, artifactID uint) (string, bool) {
	item, err := h.Content.Artifact(r.Context(), user, artifactID)
	if err != nil {
		return "", false
	}
	file, err := h.Content.Store.Open(item)
	if err != nil {
		return "", false
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxSamplePreviewBytes+1))
	if err != nil {
		return "", false
	}
	if len(raw) > maxSamplePreviewBytes {
		return string(raw[:maxSamplePreviewBytes]), true
	}
	return string(raw), false
}

func scheduleStatus(now time.Time, startAt, endAt, releaseAt *time.Time, archived bool) string {
	if archived {
		return "Archived"
	}
	if endAt != nil && !now.Before(*endAt) {
		return "Ended"
	}
	if startAt != nil && now.Before(*startAt) {
		if releaseAt != nil && !now.Before(*releaseAt) {
			return "Released"
		}
		return "Upcoming"
	}
	if releaseAt != nil && now.Before(*releaseAt) {
		return "Unreleased"
	}
	return "Open"
}

func seriesAccessHint(now time.Time, contest *db.Contest, series *db.Series) string {
	if contest.StartAt != nil && now.Before(*contest.StartAt) {
		return "This contest has not started yet."
	}
	release := series.ReleaseAt
	if release == nil {
		release = series.StartAt
	}
	if release != nil && now.Before(*release) {
		return "Statements are not released yet. Check back at the scheduled release time."
	}
	return "Contest membership is required to view tasks in this series."
}
