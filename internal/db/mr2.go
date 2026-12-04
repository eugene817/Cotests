package db

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// Submission pins both the assignment and revision; restrictive foreign keys
// prevent a cascading delete from destroying collected source or its context.
type Submission struct {
	ID               uint            `gorm:"primaryKey" json:"id"`
	AuthorID         uint            `gorm:"not null;uniqueIndex:idx_submission_retry,priority:1;index" json:"author_id"`
	AssignmentID     uint            `gorm:"not null;index" json:"assignment_id"`
	RevisionID       uint            `gorm:"not null" json:"revision_id"`
	SourceArtifactID uint            `gorm:"not null" json:"source_artifact_id"`
	Language         string          `gorm:"not null" json:"language"`
	IdempotencyKey   string          `gorm:"not null;uniqueIndex:idx_submission_retry,priority:2" json:"-"`
	RequestHash      string          `gorm:"not null" json:"-"`
	CreatedAt        time.Time       `json:"created_at"`
	Author           User            `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	Assignment       SeriesProblem   `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	Revision         ProblemRevision `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	SourceArtifact   Artifact        `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
}

type RecoveryToken struct {
	ID        uint      `gorm:"primaryKey"`
	UserID    uint      `gorm:"not null;index"`
	TokenHash string    `gorm:"not null;uniqueIndex"`
	ExpiresAt time.Time `gorm:"not null"`
	UsedAt    *time.Time
	User      User `gorm:"constraint:OnDelete:CASCADE;"`
}

type Question struct {
	ID           uint           `gorm:"primaryKey" json:"id"`
	ContestID    uint           `gorm:"not null;index" json:"contest_id"`
	AuthorID     uint           `gorm:"not null;index" json:"author_id"`
	AssignmentID *uint          `json:"assignment_id"`
	Body         string         `gorm:"not null" json:"body"`
	Public       bool           `gorm:"not null;default:false" json:"public"`
	CreatedAt    time.Time      `json:"created_at"`
	Contest      Contest        `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	Author       User           `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	Assignment   *SeriesProblem `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
}

type Reply struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	QuestionID uint      `gorm:"not null;index" json:"question_id"`
	AuthorID   uint      `gorm:"not null" json:"author_id"`
	Body       string    `gorm:"not null" json:"body"`
	CreatedAt  time.Time `json:"created_at"`
	Question   Question  `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
	Author     User      `gorm:"constraint:OnDelete:RESTRICT;" json:"-"`
}

type AuditEvent struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ActorID   uint      `gorm:"not null;index" json:"actor_id"`
	Action    string    `gorm:"not null" json:"action"`
	Target    string    `gorm:"not null" json:"target"`
	TargetID  uint      `gorm:"not null" json:"target_id"`
	CreatedAt time.Time `json:"created_at"`
}

type writeLock struct {
	ID uint `gorm:"primaryKey;autoIncrement:false"`
}

// Write serializes admissions, account changes and quota checks on both engines.
// One short database lock keeps the MVP's mutation rules explicit and coherent.
func Write(database *gorm.DB, fn func(*gorm.DB) error) error {
	return database.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&writeLock{}).Where("id = 1").UpdateColumn("id", 1).Error; err != nil {
			return err
		}
		return fn(tx)
	})
}

type actorKey struct{}

func WithActor(ctx context.Context, id uint) context.Context {
	return context.WithValue(ctx, actorKey{}, id)
}

// Audit runs inside the caller's transaction. Actor zero denotes a local operator.
func Audit(tx *gorm.DB, action, target string, id uint) error {
	actor, _ := tx.Statement.Context.Value(actorKey{}).(uint)
	return tx.Create(&AuditEvent{ActorID: actor, Action: action, Target: target, TargetID: id}).Error
}

func ActiveUser(database *gorm.DB, id uint) (*User, error) {
	var user User
	if err := database.Where("id = ? AND disabled_at IS NULL", id).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

type SubmissionInfo struct {
	ID           uint      `json:"id"`
	AuthorID     uint      `json:"author_id"`
	AssignmentID uint      `json:"assignment_id"`
	ProblemCode  string    `json:"problem_code"`
	ProblemTitle string    `json:"problem_title"`
	ContestID    uint      `json:"contest_id"`
	ContestTitle string    `json:"contest_title"`
	SeriesID     uint      `json:"series_id"`
	SeriesTitle  string    `json:"series_title"`
	RevisionID   uint      `json:"revision_id"`
	RevisionNum  int       `json:"revision_number"`
	Language     string    `json:"language"`
	CreatedAt    time.Time `json:"created_at"`
}

func ListSubmissionsForUser(database *gorm.DB, authorID uint, assignmentID *uint, limit, offset int) ([]SubmissionInfo, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	query := database.Table("submissions s").
		Select(`s.id, s.author_id, s.assignment_id, sp.code AS problem_code, p.title AS problem_title,
			c.id AS contest_id, c.title AS contest_title, ser.id AS series_id, ser.title AS series_title,
			s.revision_id, pr.number AS revision_num, s.language, s.created_at`).
		Joins("JOIN series_problems sp ON sp.id = s.assignment_id").
		Joins("JOIN problems p ON p.id = sp.problem_id").
		Joins("JOIN series ser ON ser.id = sp.series_id").
		Joins("JOIN contests c ON c.id = ser.contest_id").
		Joins("JOIN problem_revisions pr ON pr.id = s.revision_id").
		Where("s.author_id = ?", authorID)

	if assignmentID != nil && *assignmentID > 0 {
		query = query.Where("s.assignment_id = ?", *assignmentID)
	}

	var results []SubmissionInfo
	if err := query.Order("s.id DESC").Limit(limit).Offset(offset).Scan(&results).Error; err != nil {
		return nil, err
	}
	return results, nil
}

func GetSubmissionInfo(database *gorm.DB, submissionID uint) (*SubmissionInfo, error) {
	var info SubmissionInfo
	err := database.Table("submissions s").
		Select(`s.id, s.author_id, s.assignment_id, sp.code AS problem_code, p.title AS problem_title,
			c.id AS contest_id, c.title AS contest_title, ser.id AS series_id, ser.title AS series_title,
			s.revision_id, pr.number AS revision_num, s.language, s.created_at`).
		Joins("JOIN series_problems sp ON sp.id = s.assignment_id").
		Joins("JOIN problems p ON p.id = sp.problem_id").
		Joins("JOIN series ser ON ser.id = sp.series_id").
		Joins("JOIN contests c ON c.id = ser.contest_id").
		Joins("JOIN problem_revisions pr ON pr.id = s.revision_id").
		Where("s.id = ?", submissionID).
		Scan(&info).Error
	if err != nil {
		return nil, err
	}
	if info.ID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &info, nil
}
