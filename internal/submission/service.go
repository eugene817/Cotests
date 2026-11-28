// Package submission collects immutable sources without assuming a judge protocol.
package submission

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"strings"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/judge"
	"gorm.io/gorm"
)

type Service struct {
	Content        *content.Service
	Judge          judge.Judge
	MaxSourceBytes int64
	MaxSubmissions int
}

type Saved struct {
	db.Submission
	Status string `json:"status"`
}

func Present(item *db.Submission) Saved { return Saved{Submission: *item, Status: "saved_not_judged"} }

func (s *Service) Save(ctx context.Context, actor *db.User, assignmentID uint, language, key string, source io.Reader) (*db.Submission, error) {
	if actor == nil {
		return nil, content.ErrUnauthorized
	}
	if len(key) < 1 || len(key) > 128 || strings.TrimSpace(key) != key || len(language) < 1 || len(language) > 100 || strings.TrimSpace(language) != language {
		return nil, db.ValidationError{Message: "a language and Idempotency-Key (1..128 bytes) are required"}
	}
	if s.MaxSourceBytes <= 0 {
		return nil, errors.New("source limit is not configured")
	}
	raw, err := io.ReadAll(io.LimitReader(source, s.MaxSourceBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > s.MaxSourceBytes {
		return nil, artifact.ErrTooLarge
	}
	if len(raw) == 0 {
		return nil, db.ValidationError{Message: "source must not be empty"}
	}
	bytesHash := sha256.Sum256(raw)
	payload, _ := json.Marshal([]any{assignmentID, language, hex.EncodeToString(bytesHash[:])})
	hash := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(hash[:])
	var result db.Submission
	var created *db.Artifact
	store := s.Content.Store
	store.MaxBytes = s.MaxSourceBytes
	database := s.Content.DB.WithContext(db.WithActor(ctx, actor.ID))
	err = db.Write(database, func(tx *gorm.DB) error {
		current, err := db.ActiveUser(tx, actor.ID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return content.ErrUnauthorized
		}
		if err != nil {
			return err
		}
		err = tx.Where("author_id = ? AND idempotency_key = ?", actor.ID, key).First(&result).Error
		if err == nil {
			if result.RequestHash != fingerprint {
				return content.ErrConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var assignment db.SeriesProblem
		if err := tx.First(&assignment, assignmentID).Error; err != nil {
			return err
		}
		policy := *s.Content
		policy.DB = tx
		if err := policy.CanSubmit(ctx, current, assignment.SeriesID); err != nil {
			return err
		}
		revision, err := db.GetProblemRevision(tx, assignment.PublishedRevisionID)
		if err != nil {
			return err
		}
		problem, err := db.GetProblem(tx, revision.ProblemID)
		if err != nil {
			return err
		}
		if revision.State != db.RevisionPublished || problem.ArchivedAt != nil {
			return content.ErrConflict
		}
		var languages []string
		if err := json.Unmarshal([]byte(revision.LanguageMetadata), &languages); err != nil {
			return err
		}
		if len(languages) > 0 {
			allowed := false
			for _, name := range languages {
				if name == language {
					allowed = true
				}
			}
			if !allowed {
				return db.ValidationError{Message: "language is not allowed by the assigned revision"}
			}
		}
		limit := s.MaxSubmissions
		if current.SubmissionLimit != nil {
			limit = *current.SubmissionLimit
		}
		var count int64
		if err := tx.Model(&db.Submission{}).Where("author_id = ?", actor.ID).Count(&count).Error; err != nil {
			return err
		}
		if limit <= 0 || count >= int64(limit) {
			return artifact.ErrQuota
		}
		created, err = store.Save(tx, actor.ID, "source.txt", "text/plain; charset=utf-8", bytes.NewReader(raw))
		if err != nil {
			return err
		}
		result = db.Submission{AuthorID: actor.ID, AssignmentID: assignmentID, RevisionID: revision.ID, SourceArtifactID: created.ID, Language: language, IdempotencyKey: key, RequestHash: fingerprint, CreatedAt: time.Now().UTC()}
		if err := tx.Omit("Author", "Assignment", "Revision", "SourceArtifact").Create(&result).Error; err != nil {
			return err
		}
		return db.Audit(tx, "submission.save", "submission", result.ID)
	})
	if err != nil {
		if created != nil {
			_ = store.Remove(created.StorageKey)
		}
		return nil, err
	}
	// Only a newly committed submission triggers the placeholder. Retries and
	// restarts never re-evaluate existing sources; judge failure cannot undo a save.
	if created != nil && s.Judge != nil {
		if err := s.Judge.RequestEvaluation(ctx, result.ID); err != nil && !errors.Is(err, judge.ErrUnavailable) {
			log.Printf("submission %d judge: %v", result.ID, err)
		}
	}
	return &result, nil
}

func (s *Service) Get(ctx context.Context, actor *db.User, id uint) (*db.Submission, error) {
	if actor == nil {
		return nil, content.ErrUnauthorized
	}
	if _, err := db.ActiveUser(s.Content.DB.WithContext(ctx), actor.ID); err != nil {
		return nil, err
	}
	var item db.Submission
	if err := s.Content.DB.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	if actor.ID == item.AuthorID || actor.Role == db.RoleAdmin {
		return &item, nil
	}
	var assignment db.SeriesProblem
	if err := s.Content.DB.WithContext(ctx).First(&assignment, item.AssignmentID).Error; err != nil {
		return nil, err
	}
	if _, err := s.Content.Series(ctx, actor, assignment.SeriesID); err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Service) Source(ctx context.Context, actor *db.User, id uint) (*db.Artifact, error) {
	item, err := s.Get(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	var source db.Artifact
	if err := s.Content.DB.WithContext(ctx).First(&source, item.SourceArtifactID).Error; err != nil {
		return nil, err
	}
	return &source, nil
}
