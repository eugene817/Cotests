// Package content owns MR1 authorization, transactions and private content workflows.
package content

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/db"
	"cotests/internal/importer"
	"gorm.io/gorm"
)

var (
	ErrForbidden    = errors.New("access denied")
	ErrUnauthorized = errors.New("authentication required")
	ErrConflict     = errors.New("resource is not editable or request conflicts with current state")
)

type ValidationError = db.ValidationError

func invalid(message string) error { return ValidationError{Message: message} }

type Service struct {
	DB           *gorm.DB
	Store        artifact.Store
	ImportLimits importer.Limits
	Now          func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) database(ctx context.Context) *gorm.DB { return s.DB.WithContext(ctx) }

func (s *Service) withDB(tx *gorm.DB) *Service {
	local := *s
	local.DB = tx
	return &local
}

func (s *Service) activeActor(ctx context.Context, actor *db.User) error {
	if err := requireUser(actor); err != nil {
		return err
	}
	_, err := db.ActiveUser(s.database(ctx), actor.ID)
	return err
}

func requireUser(user *db.User) error {
	if user == nil || user.DisabledAt != nil {
		return ErrUnauthorized
	}
	return nil
}

func admin(user *db.User) bool { return user != nil && user.Role == db.RoleAdmin }

func conflictDraft(err error) error {
	if errors.Is(err, db.ErrNotDraft) {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return err
}
