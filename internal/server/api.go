package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"

	"cotests/internal/account"
	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/judge"
	"cotests/internal/submission"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

type apiHandler struct {
	service     *content.Service
	pages       *Handler
	accounts    *account.Service
	submissions *submission.Service
}

type apiOperation func(http.ResponseWriter, *http.Request) (any, error)

func (a *apiHandler) routes(r chi.Router) {
	a.submissionRoutes(r)
	a.accountRoutes(r)
	a.administrationRoutes(r)
	a.contestRoutes(r)
	a.problemRoutes(r)

	r.Get("/csrf", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		data := a.pages.withCSRFToken(w, r, PageData{})
		return map[string]string{"csrf_token": data.CSRFToken}, nil
	}))
}

func (a *apiHandler) database(r *http.Request) *gorm.DB {
	return a.service.DB.WithContext(r.Context())
}

func apiAdmin(r *http.Request) error {
	user := UserFromContext(r.Context())
	if user == nil {
		return content.ErrUnauthorized
	}
	if user.Role != db.RoleAdmin {
		return content.ErrForbidden
	}
	return nil
}

func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func apiError(w http.ResponseWriter, err error) {
	status, code, message := http.StatusInternalServerError, "internal", "Internal server error"
	var validation content.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, content.ErrUnauthorized):
		status, code, message = 401, "unauthorized", err.Error()
	case errors.Is(err, content.ErrForbidden):
		status, code, message = 403, "forbidden", "Access denied"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, code, message = 404, "not_found", "Resource not found"
	case errors.Is(err, content.ErrConflict), errors.Is(err, db.ErrNotDraft), errors.Is(err, db.ErrArchived), db.IsReferenceError(err), errors.Is(err, artifact.ErrQuota), db.IsDuplicateError(err):
		status, code, message = 409, "conflict", "Request conflicts with current state"
	case errors.As(err, &validation):
		status, code, message = 400, "validation", validation.Error()
	case errors.As(err, &tooLarge), errors.Is(err, artifact.ErrTooLarge):
		status, code, message = 413, "too_large", "Request exceeds size limit"
	case errors.Is(err, judge.ErrUnavailable):
		status, code, message = 503, "unavailable", "Judging and rankings are unavailable"
	default:
		log.Printf("content API: %v", err)
	}
	jsonResponse(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func endpoint(operation apiOperation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := operation(w, r)
		if err != nil {
			apiError(w, err)
			return
		}
		if value == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		jsonResponse(w, http.StatusOK, value)
	}
}

func idEndpoint(operation func(*http.Request, uint) (any, error)) http.HandlerFunc {
	return endpoint(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id, err := routeID(r, "id")
		if err != nil {
			return nil, err
		}
		return operation(r, id)
	})
}

func decodeBody[T any](r *http.Request) (T, error) {
	var value T
	err := decodeJSON(r, &value)
	return value, err
}

func (a *apiHandler) serveArtifact(w http.ResponseWriter, r *http.Request, item *db.Artifact, contentType, filename string, attachment bool) {
	file, err := a.service.Store.Open(item)
	if err != nil {
		apiError(w, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if attachment {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	}
	http.ServeContent(w, r, filename, item.CreatedAt, file)
}

func decodeJSON(r *http.Request, value any) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return content.ValidationError{Message: "Content-Type must be application/json"}
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return err
		}
		return content.ValidationError{Message: "Invalid JSON body: " + err.Error()}
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return content.ValidationError{Message: "Expected one JSON value"}
	}
	return nil
}

func pagination(r *http.Request, database *gorm.DB) (*gorm.DB, error) {
	limit, offset, err := pageBounds(r)
	if err != nil {
		return nil, err
	}
	return database.Limit(limit).Offset(offset), nil
}

func pageBounds(r *http.Request) (int, int, error) {
	limit, offset := 50, 0
	for key, dest := range map[string]*int{"limit": &limit, "offset": &offset} {
		if raw := r.URL.Query().Get(key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 {
				return 0, 0, content.ValidationError{Message: "Invalid pagination"}
			}
			*dest = value
		}
	}
	if limit < 1 || limit > 100 {
		return 0, 0, content.ValidationError{Message: "limit must be between 1 and 100"}
	}
	return limit, offset, nil
}

func apiList[T any](r *http.Request, query *gorm.DB, order string) (any, error) {
	query, err := pagination(r, query)
	if err != nil {
		return nil, err
	}
	items := []T{}
	err = query.Order(order).Find(&items).Error
	return items, err
}

func upload(r *http.Request, fn func(io.Reader) (any, error)) (any, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, content.ValidationError{Message: "Expected multipart upload"}
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		return nil, content.ValidationError{Message: "Expected file field"}
	}
	defer part.Close()
	// Validate the entire envelope before committing effects; the reader is bounded
	// by route middleware. Reject duplicate/extra fields deterministically.
	file, err := os.CreateTemp("", "cotests-upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := io.Copy(file, part); err != nil {
		return nil, err
	}
	if _, err := reader.NextPart(); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, content.ValidationError{Message: "Only one file is allowed"}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return fn(file)
}
