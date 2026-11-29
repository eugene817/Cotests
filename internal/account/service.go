// Package account owns profile, session and operator-assisted recovery changes.
package account

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"cotests/internal/auth"
	"cotests/internal/content"
	"cotests/internal/db"
	"gorm.io/gorm"
)

type Service struct {
	DB  *gorm.DB
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

type Profile struct {
	ID                uint       `json:"id"`
	Email             string     `json:"email"`
	Name              string     `json:"name"`
	Role              string     `json:"role"`
	DisabledAt        *time.Time `json:"disabled_at"`
	StorageLimitBytes *int64     `json:"storage_limit_bytes"`
	SubmissionLimit   *int       `json:"submission_limit"`
}

func Present(user *db.User) Profile {
	return Profile{user.ID, user.Email, user.Name, user.Role, user.DisabledAt, user.StorageLimitBytes, user.SubmissionLimit}
}

func (s *Service) withDB(tx *gorm.DB) *Service {
	local := *s
	local.DB = tx
	return &local
}

func (s *Service) User(ctx context.Context, actor *db.User) (*db.User, error) {
	if actor == nil {
		return nil, content.ErrUnauthorized
	}
	user, err := db.ActiveUser(s.DB.WithContext(ctx), actor.ID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, content.ErrUnauthorized
	}
	return user, err
}

func (s *Service) UpdateProfile(ctx context.Context, actor *db.User, name string) (*db.User, error) {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 200 || !utf8.ValidString(name) {
		return nil, db.ValidationError{Message: "name must contain 1..200 UTF-8 bytes"}
	}
	var result *db.User
	err := db.Write(s.DB.WithContext(db.WithActor(ctx, actorID(actor))), func(tx *gorm.DB) error {
		user, err := s.withDB(tx).User(ctx, actor)
		if err != nil {
			return err
		}
		if err := tx.Model(user).Update("name", name).Error; err != nil {
			return err
		}
		result = user
		return db.Audit(tx, "account.profile", "user", user.ID)
	})
	return result, err
}

func actorID(actor *db.User) uint {
	if actor == nil {
		return 0
	}
	return actor.ID
}

func (s *Service) ChangePassword(ctx context.Context, actor *db.User, currentToken, oldPassword, password string) (string, error) {
	if err := auth.ValidatePassword(password); err != nil {
		return "", db.ValidationError{Message: err.Error()}
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	var token string
	err = db.Write(s.DB.WithContext(db.WithActor(ctx, actorID(actor))), func(tx *gorm.DB) error {
		user, err := s.withDB(tx).User(ctx, actor)
		if err != nil {
			return err
		}
		session, err := db.GetSessionByToken(tx, currentToken)
		if err != nil || session.UserID != user.ID || !s.now().Before(session.ExpiresAt) {
			return content.ErrUnauthorized
		}
		if !user.CheckPassword(oldPassword) {
			return db.ValidationError{Message: "current password is incorrect"}
		}
		if err := tx.Model(user).Update("password_hash", hash).Error; err != nil {
			return err
		}
		if err := revokeCredentials(tx, user.ID); err != nil {
			return err
		}
		_, token, err = db.CreateSession(tx, user.ID)
		if err != nil {
			return err
		}
		return db.Audit(tx, "account.password", "user", user.ID)
	})
	return token, err
}

func revokeCredentials(tx *gorm.DB, userID uint) error {
	if err := tx.Where("user_id = ?", userID).Delete(&db.Session{}).Error; err != nil {
		return err
	}
	return tx.Where("user_id = ?", userID).Delete(&db.RecoveryToken{}).Error
}

type Session struct {
	ID        uint      `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Current   bool      `json:"current"`
}

func (s *Service) Sessions(ctx context.Context, actor *db.User, currentToken string, limit, offset int) ([]Session, error) {
	user, err := s.User(ctx, actor)
	if err != nil {
		return nil, err
	}
	current, err := db.GetSessionByToken(s.DB.WithContext(ctx), currentToken)
	if err != nil {
		return nil, content.ErrUnauthorized
	}
	if current.UserID != user.ID || !s.now().Before(current.ExpiresAt) {
		return nil, content.ErrUnauthorized
	}
	var rows []db.Session
	if err := s.DB.WithContext(ctx).Where("user_id = ? AND expires_at > ?", user.ID, s.now()).Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := []Session{}
	for _, row := range rows {
		result = append(result, Session{row.ID, row.CreatedAt, row.ExpiresAt, row.ID == current.ID})
	}
	return result, nil
}

func (s *Service) RevokeSession(ctx context.Context, actor *db.User, id uint) error {
	return db.Write(s.DB.WithContext(db.WithActor(ctx, actorID(actor))), func(tx *gorm.DB) error {
		user, err := s.withDB(tx).User(ctx, actor)
		if err != nil {
			return err
		}
		result := tx.Where("id = ? AND user_id = ?", id, user.ID).Delete(&db.Session{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return db.Audit(tx, "session.revoke", "session", id)
	})
}

func (s *Service) SetDisabled(ctx context.Context, actor *db.User, target uint, disabled bool, password string) error {
	return db.Write(s.DB.WithContext(db.WithActor(ctx, actorID(actor))), func(tx *gorm.DB) error {
		user, err := s.withDB(tx).User(ctx, actor)
		if err != nil {
			return err
		}
		if user.Role != db.RoleAdmin && (target != user.ID || !disabled) {
			return content.ErrForbidden
		}
		if target == user.ID && !user.CheckPassword(password) {
			return db.ValidationError{Message: "current password is incorrect"}
		}
		var account db.User
		if err := tx.First(&account, target).Error; err != nil {
			return err
		}
		var at *time.Time
		if disabled {
			now := s.now()
			at = &now
		}
		if err := tx.Model(&account).Update("disabled_at", at).Error; err != nil {
			return err
		}
		if err := revokeCredentials(tx, target); err != nil {
			return err
		}
		action := "account.enable"
		if disabled {
			action = "account.disable"
		}
		return db.Audit(tx, action, "user", target)
	})
}

// IssueRecovery is operator-only. Unknown/disabled accounts produce no token.
// A new token invalidates all previous recovery attempts for this account.
func (s *Service) IssueRecovery(ctx context.Context, email string) (string, error) {
	email, err := auth.NormalizeEmail(email)
	if err != nil {
		return "", db.ValidationError{Message: "invalid email"}
	}
	var token string
	err = db.Write(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		var user db.User
		err := tx.Where("email = ? AND disabled_at IS NULL", email).First(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", user.ID).Delete(&db.RecoveryToken{}).Error; err != nil {
			return err
		}
		token, err = db.GenerateToken()
		if err != nil {
			return err
		}
		if err := tx.Create(&db.RecoveryToken{UserID: user.ID, TokenHash: db.HashToken(token), ExpiresAt: s.now().Add(15 * time.Minute)}).Error; err != nil {
			return err
		}
		return db.Audit(tx, "account.recovery.issue", "user", user.ID)
	})
	return token, err
}

func (s *Service) Recover(ctx context.Context, token, password string) error {
	if err := auth.ValidatePassword(password); err != nil {
		return db.ValidationError{Message: err.Error()}
	}
	if len(token) != 64 {
		return db.ValidationError{Message: "invalid or expired recovery token"}
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return db.Write(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		var record db.RecoveryToken
		err := tx.Where("token_hash = ? AND used_at IS NULL AND expires_at > ?", db.HashToken(token), s.now()).First(&record).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return db.ValidationError{Message: "invalid or expired recovery token"}
		}
		if err != nil {
			return err
		}
		if _, err := db.ActiveUser(tx, record.UserID); errors.Is(err, gorm.ErrRecordNotFound) {
			return db.ValidationError{Message: "invalid or expired recovery token"}
		} else if err != nil {
			return err
		}
		if err := tx.Model(&db.User{}).Where("id = ?", record.UserID).Update("password_hash", hash).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", record.UserID).Delete(&db.Session{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&db.RecoveryToken{}).Where("user_id = ? AND used_at IS NULL", record.UserID).Update("used_at", s.now()).Error; err != nil {
			return err
		}
		return db.Audit(tx.WithContext(db.WithActor(ctx, record.UserID)), "account.recovery.consume", "user", record.UserID)
	})
}
