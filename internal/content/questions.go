package content

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"cotests/internal/db"
	"gorm.io/gorm"
)

// CanAsk also gates public question feeds: only current contest members/managers
// can read them. Private questions additionally require authorship or management.
func (s *Service) CanAsk(ctx context.Context, actor *db.User, contestID uint) error {
	if err := s.ManageContest(ctx, actor, contestID); err == nil {
		return nil
	} else if !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrUnauthorized) {
		return err
	}
	if err := requireUser(actor); err != nil {
		return err
	}
	if _, err := db.ActiveUser(s.database(ctx), actor.ID); err != nil {
		return err
	}
	contest, err := db.GetContest(s.database(ctx), contestID)
	if err != nil {
		return err
	}
	if contest.Visibility != db.ContestPublished {
		return ErrForbidden
	}
	var count int64
	if err := s.database(ctx).Model(&db.ContestMembership{}).Where("contest_id = ? AND user_id = ?", contestID, actor.ID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrForbidden
	}
	return nil
}

func questionBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if len(body) == 0 || len(body) > 8000 || !utf8.ValidString(body) {
		return "", invalid("question/reply must contain 1..8000 UTF-8 bytes")
	}
	return body, nil
}

func (s *Service) Ask(ctx context.Context, actor *db.User, contestID uint, assignmentID *uint, body string) (*db.Question, error) {
	if err := requireUser(actor); err != nil {
		return nil, err
	}
	body, err := questionBody(body)
	if err != nil {
		return nil, err
	}
	item := &db.Question{ContestID: contestID, AuthorID: actor.ID, AssignmentID: assignmentID, Body: body}
	err = db.Write(s.database(db.WithActor(ctx, actor.ID)), func(tx *gorm.DB) error {
		local := *s
		local.DB = tx
		if err := local.CanAsk(ctx, actor, contestID); err != nil {
			return err
		}
		if err := db.EditableContest(tx, contestID); err != nil {
			return err
		}
		if assignmentID != nil {
			var assignment db.SeriesProblem
			if err := tx.First(&assignment, *assignmentID).Error; err != nil {
				return err
			}
			series, err := db.GetSeries(tx, assignment.SeriesID)
			if err != nil {
				return err
			}
			if series.ContestID != contestID {
				return gorm.ErrRecordNotFound
			}
			if err := local.CanReadSeries(ctx, actor, series); err != nil {
				return err
			}
		}
		if err := tx.Omit("Contest", "Author", "Assignment").Create(item).Error; err != nil {
			return err
		}
		return db.Audit(tx, "question.ask", "question", item.ID)
	})
	return item, err
}

func (s *Service) Question(ctx context.Context, actor *db.User, id uint) (*db.Question, error) {
	var item db.Question
	if err := s.database(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	if err := s.CanAsk(ctx, actor, item.ContestID); err != nil {
		return nil, err
	}
	if !item.Public && item.AuthorID != actor.ID {
		if err := s.ManageContest(ctx, actor, item.ContestID); err != nil {
			return nil, err
		}
	}
	return &item, nil
}

func (s *Service) Reply(ctx context.Context, actor *db.User, id uint, body string) (*db.Reply, error) {
	if err := requireUser(actor); err != nil {
		return nil, err
	}
	body, err := questionBody(body)
	if err != nil {
		return nil, err
	}
	item := &db.Reply{QuestionID: id, AuthorID: actor.ID, Body: body}
	err = db.Write(s.database(db.WithActor(ctx, actor.ID)), func(tx *gorm.DB) error {
		local := *s
		local.DB = tx
		question, err := local.Question(ctx, actor, id)
		if err != nil {
			return err
		}
		if err := local.ManageContest(ctx, actor, question.ContestID); err != nil {
			return err
		}
		if err := db.EditableContest(tx, question.ContestID); err != nil {
			return err
		}
		if err := tx.Omit("Question", "Author").Create(item).Error; err != nil {
			return err
		}
		return db.Audit(tx, "question.reply", "question", id)
	})
	return item, err
}

func (s *Service) PublishQuestion(ctx context.Context, actor *db.User, id uint) error {
	if err := requireUser(actor); err != nil {
		return err
	}
	return db.Write(s.database(db.WithActor(ctx, actor.ID)), func(tx *gorm.DB) error {
		local := *s
		local.DB = tx
		question, err := local.Question(ctx, actor, id)
		if err != nil {
			return err
		}
		if err := local.ManageContest(ctx, actor, question.ContestID); err != nil {
			return err
		}
		if err := db.EditableContest(tx, question.ContestID); err != nil {
			return err
		}
		if err := tx.Model(question).Update("public", true).Error; err != nil {
			return err
		}
		return db.Audit(tx, "question.publish", "question", id)
	})
}

func (s *Service) ArchiveContest(ctx context.Context, actor *db.User, id uint) error {
	if err := requireUser(actor); err != nil {
		return err
	}
	return db.Write(s.database(db.WithActor(ctx, actor.ID)), func(tx *gorm.DB) error {
		local := *s
		local.DB = tx
		if err := local.ManageContest(ctx, actor, id); err != nil {
			return err
		}
		return db.ArchiveContest(tx, id)
	})
}

func (s *Service) ArchiveProblem(ctx context.Context, actor *db.User, id uint) error {
	if err := requireUser(actor); err != nil {
		return err
	}
	return db.Write(s.database(db.WithActor(ctx, actor.ID)), func(tx *gorm.DB) error {
		local := *s
		local.DB = tx
		if _, err := local.ManageProblem(ctx, actor, id); err != nil {
			return err
		}
		return db.ArchiveProblem(tx, id)
	})
}
