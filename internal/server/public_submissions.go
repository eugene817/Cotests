package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"gorm.io/gorm"
)

func (h *Handler) SubmitAssignment(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())
	if user == nil {
		if isHTMX(r) {
			h.renderSubmissionFeedback(w, http.StatusUnauthorized, "", 0, time.Time{}, "Please sign in to submit a solution.")
			return
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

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

	database := h.DB.WithContext(r.Context())
	var assignment db.SeriesProblem
	if err := database.First(&assignment, assignmentID).Error; err != nil {
		renderLoadError(w, r, err, "get assignment", "Could not load task.")
		return
	}
	series, err := db.GetSeries(database, assignment.SeriesID)
	if err != nil || series.ContestID != contestID {
		http.NotFound(w, r)
		return
	}

	var language, key string
	var sourceReader io.Reader

	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			h.renderSubmissionFeedback(w, http.StatusBadRequest, "", 0, time.Time{}, "Invalid form submission.")
			return
		}
		language = strings.TrimSpace(r.FormValue("language"))
		key = strings.TrimSpace(r.FormValue("idempotency_key"))
		if file, fileHeader, err := r.FormFile("file"); err == nil {
			defer file.Close()
			if fileHeader.Size > 0 {
				sourceReader = file
			}
		}
		if sourceReader == nil {
			sourceText := r.FormValue("source")
			sourceReader = strings.NewReader(sourceText)
		}
	} else {
		if err := r.ParseForm(); err != nil {
			h.renderSubmissionFeedback(w, http.StatusBadRequest, "", 0, time.Time{}, "Invalid form submission.")
			return
		}
		language = strings.TrimSpace(r.Form.Get("language"))
		key = strings.TrimSpace(r.Form.Get("idempotency_key"))
		sourceText := r.Form.Get("source")
		sourceReader = strings.NewReader(sourceText)
	}

	if key == "" {
		key = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if key == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		key = hex.EncodeToString(b)
	}

	saved, err := h.Submissions.Save(r.Context(), user, assignmentID, language, key, sourceReader)
	if err != nil {
		status := http.StatusBadRequest
		msg := err.Error()
		var valErr db.ValidationError
		switch {
		case errors.Is(err, content.ErrUnauthorized):
			status = http.StatusUnauthorized
			msg = "Authentication required."
		case errors.Is(err, content.ErrForbidden):
			status = http.StatusForbidden
			msg = "Submissions are closed or you are not an authorized participant in this contest."
		case errors.Is(err, content.ErrConflict):
			status = http.StatusConflict
			msg = "Submission conflicts with an existing attempt with this key, or round state has changed."
		case errors.Is(err, artifact.ErrTooLarge):
			status = http.StatusRequestEntityTooLarge
			msg = "Source code exceeds the size limit (maximum 1 MiB)."
		case errors.Is(err, artifact.ErrQuota):
			status = http.StatusConflict
			msg = "Your submission quota has been exceeded."
		case errors.As(err, &valErr):
			status = http.StatusBadRequest
			msg = valErr.Message
		}

		if isHTMX(r) {
			h.renderSubmissionFeedback(w, status, "", 0, time.Time{}, msg)
			return
		}
		renderAccessError(w, status, msg)
		return
	}

	if isHTMX(r) {
		h.renderSubmissionFeedback(w, http.StatusOK, saved.Language, saved.ID, saved.CreatedAt, "")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/submissions/%d", saved.ID), http.StatusSeeOther)
}

func (h *Handler) renderSubmissionFeedback(w http.ResponseWriter, status int, language string, subID uint, createdAt time.Time, errMessage string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	data := SubmissionFeedbackView{
		SubmissionID: subID,
		Language:     language,
		CreatedAt:    createdAt,
		Status:       "Saved — not judged",
		Error:        errMessage,
	}
	if err := h.Tpl.ExecuteTemplate(w, "submission_feedback", data); err != nil {
		log.Printf("render submission feedback: %v", err)
	}
}

func (h *Handler) SubmissionsPage(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())
	if user == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	var assignmentID *uint
	if raw := r.URL.Query().Get("assignment_id"); raw != "" {
		if id, err := parseID(raw); err == nil {
			assignmentID = &id
		}
	}

	submissions, err := db.ListSubmissionsForUser(h.DB.WithContext(r.Context()), user.ID, assignmentID, 100, 0)
	if err != nil {
		log.Printf("list submissions: %v", err)
		http.Error(w, "Could not load submissions.", http.StatusInternalServerError)
		return
	}

	var filterProblem string
	if len(submissions) > 0 && assignmentID != nil {
		filterProblem = submissions[0].ProblemCode + " · " + submissions[0].ProblemTitle
	}

	items := make([]SubmissionItemView, 0, len(submissions))
	for _, s := range submissions {
		items = append(items, SubmissionItemView{
			ID:           s.ID,
			AssignmentID: s.AssignmentID,
			ProblemCode:  s.ProblemCode,
			ProblemTitle: s.ProblemTitle,
			ContestID:    s.ContestID,
			ContestTitle: s.ContestTitle,
			SeriesTitle:  s.SeriesTitle,
			RevisionNum:  s.RevisionNum,
			Language:     s.Language,
			CreatedAt:    s.CreatedAt,
			Status:       "Saved — not judged",
		})
	}

	var filterID uint
	if assignmentID != nil {
		filterID = *assignmentID
	}

	data := PageData{
		Title:         "My Submissions",
		User:          user,
		Template:      "submissions",
		Submissions:   items,
		AssignmentID:  filterID,
		FilterProblem: filterProblem,
	}
	h.render(w, "layout", h.withCSRFToken(w, r, data))
}

func (h *Handler) SubmissionDetailPage(w http.ResponseWriter, r *http.Request) {
	user := UserFromContext(r.Context())
	if user == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	subID, err := routeID(r, "submissionID")
	if err != nil {
		http.NotFound(w, r)
		return
	}

	sub, err := h.Submissions.Get(r.Context(), user, subID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, content.ErrForbidden) || errors.Is(err, content.ErrUnauthorized) {
			renderAccessError(w, http.StatusForbidden, "You do not have access to inspect this submission.")
			return
		}
		renderLoadError(w, r, err, "get submission", "Could not load submission.")
		return
	}

	info, err := db.GetSubmissionInfo(h.DB.WithContext(r.Context()), sub.ID)
	if err != nil {
		renderLoadError(w, r, err, "get submission info", "Could not load submission info.")
		return
	}

	sourceArtifact, err := h.Submissions.Source(r.Context(), user, sub.ID)
	if err != nil {
		renderLoadError(w, r, err, "get submission source", "Could not load source file.")
		return
	}

	file, err := h.Content.Store.Open(sourceArtifact)
	if err != nil {
		renderLoadError(w, r, err, "open source artifact", "Could not read source file.")
		return
	}
	defer file.Close()

	maxPreview := int64(64 << 10)
	raw, err := io.ReadAll(io.LimitReader(file, maxPreview+1))
	if err != nil {
		renderLoadError(w, r, err, "read source preview", "Could not read source content.")
		return
	}

	truncated := int64(len(raw)) > maxPreview
	sourceText := string(raw)
	if truncated {
		sourceText = string(raw[:maxPreview])
	}

	data := PageData{
		Title:    fmt.Sprintf("Submission #%d — %s", info.ID, info.ProblemCode),
		User:     user,
		Template: "submission_detail",
		Submission: &SubmissionDetailView{
			Item: SubmissionItemView{
				ID:           info.ID,
				AssignmentID: info.AssignmentID,
				ProblemCode:  info.ProblemCode,
				ProblemTitle: info.ProblemTitle,
				ContestID:    info.ContestID,
				ContestTitle: info.ContestTitle,
				SeriesTitle:  info.SeriesTitle,
				RevisionNum:  info.RevisionNum,
				Language:     info.Language,
				CreatedAt:    info.CreatedAt,
				Status:       "Saved — not judged",
			},
			Source:      sourceText,
			SourceSize:  sourceArtifact.SizeBytes,
			Truncated:   truncated,
			CanDownload: true,
		},
	}
	h.render(w, "layout", h.withCSRFToken(w, r, data))
}
