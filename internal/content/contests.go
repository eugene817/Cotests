package content

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"cotests/internal/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Service) SetMember(ctx context.Context, actor *db.User, contestID, userID uint, role string) error {
	return s.setMember(ctx, actor, contestID, userID, role, false)
}

func (s *Service) RemoveMember(ctx context.Context, actor *db.User, contestID, userID uint) error {
	return s.setMember(ctx, actor, contestID, userID, "", true)
}

func (s *Service) setMember(ctx context.Context, actor *db.User, contestID, userID uint, role string, remove bool) error {
	if err := s.ManageContest(ctx, actor, contestID); err != nil {
		return err
	}
	if role != "organizer" && role != "participant" && !remove {
		return invalid("invalid membership role")
	}
	return db.Write(s.database(db.WithActor(ctx, actor.ID)), func(tx *gorm.DB) error {
		if err := s.withDB(tx).ManageContest(ctx, actor, contestID); err != nil {
			return err
		}
		if err := db.EditableContest(tx, contestID); err != nil {
			return err
		}
		// Serialize grants and revocations, including organizer demotion.
		if err := tx.Model(&db.Contest{}).Where("id = ?", contestID).UpdateColumn("id", contestID).Error; err != nil {
			return err
		}
		var existing db.ContestMembership
		err := tx.Where("contest_id = ? AND user_id = ?", contestID, userID).First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if !admin(actor) && (role == "organizer" || existing.Role == "organizer") {
			return ErrForbidden
		}
		var user db.User
		if err := tx.First(&user, userID).Error; err != nil {
			return err
		}
		if remove {
			if err := tx.Where("contest_id = ? AND user_id = ?", contestID, userID).Delete(&db.ContestMembership{}).Error; err != nil {
				return err
			}
			return db.Audit(tx, "membership.remove", fmt.Sprintf("contest/%d/member", contestID), userID)
		}
		member := db.ContestMembership{ContestID: contestID, UserID: userID, Role: role}
		if err := tx.Omit("Contest", "User").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "contest_id"}, {Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"role"})}).Create(&member).Error; err != nil {
			return err
		}
		return db.Audit(tx, "membership.set."+role, fmt.Sprintf("contest/%d/member", contestID), userID)
	})
}

func (s *Service) Series(ctx context.Context, actor *db.User, id uint) (*db.Series, error) {
	series, err := db.GetSeries(s.database(ctx), id)
	if err != nil {
		return nil, err
	}
	if err := s.ManageContest(ctx, actor, series.ContestID); err != nil {
		return nil, err
	}
	return series, nil
}

func (s *Service) SaveSeries(ctx context.Context, actor *db.User, series *db.Series) error {
	return db.Write(s.database(ctx), func(tx *gorm.DB) error {
		if err := s.withDB(tx).ManageContest(ctx, actor, series.ContestID); err != nil {
			return err
		}
		if series.ID == 0 {
			return db.CreateSeries(tx, series)
		}
		return db.UpdateSeries(tx, series)
	})
}

func (s *Service) Assign(ctx context.Context, actor *db.User, assignment *db.SeriesProblem) error {
	return db.Write(s.database(ctx), func(tx *gorm.DB) error {
		return s.withDB(tx).assign(ctx, actor, assignment)
	})
}

func (s *Service) assign(ctx context.Context, actor *db.User, assignment *db.SeriesProblem) error {
	series, err := s.Series(ctx, actor, assignment.SeriesID)
	if err != nil {
		return err
	}
	if err := db.EditableContest(s.database(ctx), series.ContestID); err != nil {
		return err
	}
	revision, err := s.Revision(ctx, actor, assignment.PublishedRevisionID)
	if err != nil {
		return err
	}
	if revision.State != db.RevisionPublished {
		return ErrConflict
	}
	problem, err := db.GetProblem(s.database(ctx), revision.ProblemID)
	if err != nil {
		return err
	}
	if problem.ArchivedAt != nil {
		return db.ErrArchived
	}
	assignment.ProblemID = revision.ProblemID
	assignment.Code = strings.TrimSpace(assignment.Code)
	if assignment.Code == "" || len(assignment.Code) > 64 || assignment.Position < 0 {
		return invalid("invalid assignment code or position")
	}
	return s.database(ctx).Omit("Series", "Problem", "PublishedRevision").Create(assignment).Error
}

func (s *Service) ReorderSeries(ctx context.Context, actor *db.User, contestID uint, ids []uint) error {
	if err := s.ManageContest(ctx, actor, contestID); err != nil {
		return err
	}
	return s.reorder(ctx, contestID, ids, &db.Series{}, &db.Contest{}, "contest_id")
}

func (s *Service) ReorderProblems(ctx context.Context, actor *db.User, seriesID uint, ids []uint) error {
	if _, err := s.Series(ctx, actor, seriesID); err != nil {
		return err
	}
	return s.reorder(ctx, seriesID, ids, &db.SeriesProblem{}, &db.Series{}, "series_id")
}

// reorder requires the complete set and uses a disjoint positive range, retaining
// non-negative check constraints and uniqueness on both supported databases.
func (s *Service) reorder(ctx context.Context, parent uint, ids []uint, model, parentModel any, column string) error {
	return db.Write(s.database(ctx), func(tx *gorm.DB) error {
		contestID := parent
		if column == "series_id" {
			series, err := db.GetSeries(tx, parent)
			if err != nil {
				return err
			}
			contestID = series.ContestID
		}
		if err := db.EditableContest(tx, contestID); err != nil {
			return err
		}
		if err := tx.Model(parentModel).Where("id = ?", parent).UpdateColumn("id", parent).Error; err != nil {
			return err
		}
		var rows []struct {
			ID       uint
			Position int
		}
		if err := tx.Model(model).Where(column+" = ?", parent).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != len(ids) {
			return invalid("order must contain every resource exactly once")
		}
		seen := map[uint]bool{}
		max := 0
		for _, row := range rows {
			seen[row.ID] = true
			if row.Position > max {
				max = row.Position
			}
		}
		if max > 1<<30 || len(ids) > 10000 {
			return invalid("order is too large")
		}
		for i, id := range ids {
			if !seen[id] {
				return invalid("invalid or duplicate order ID")
			}
			delete(seen, id)
			if err := tx.Model(model).Where("id = ?", id).Update("position", max+1+i).Error; err != nil {
				return err
			}
		}
		for i, id := range ids {
			if err := tx.Model(model).Where("id = ?", id).Update("position", i).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
