package content

import (
	"context"
	"errors"
	"time"

	"cotests/internal/db"
)

func (s *Service) ManageContest(ctx context.Context, actor *db.User, id uint) error {
	if err := s.activeActor(ctx, actor); err != nil {
		return err
	}
	var contest db.Contest
	if err := s.database(ctx).First(&contest, id).Error; err != nil {
		return err
	}
	if admin(actor) {
		return nil
	}
	var count int64
	if err := s.database(ctx).Model(&db.ContestMembership{}).Where("contest_id = ? AND user_id = ? AND role = ?", id, actor.ID, "organizer").Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrForbidden
	}
	return nil
}

func (s *Service) ManageProblem(ctx context.Context, actor *db.User, id uint) (*db.Problem, error) {
	if err := s.activeActor(ctx, actor); err != nil {
		return nil, err
	}
	problem, err := db.GetProblem(s.database(ctx), id)
	if err != nil {
		return nil, err
	}
	if !admin(actor) && problem.OwnerID != actor.ID {
		return nil, ErrForbidden
	}
	return problem, nil
}

func (s *Service) Revision(ctx context.Context, actor *db.User, id uint) (*db.ProblemRevision, error) {
	revision, err := db.GetProblemRevision(s.database(ctx), id)
	if err != nil {
		return nil, err
	}
	_, err = s.ManageProblem(ctx, actor, revision.ProblemID)
	return revision, err
}

func (s *Service) CanAuthor(ctx context.Context, actor *db.User) error {
	if err := s.activeActor(ctx, actor); err != nil {
		return err
	}
	if admin(actor) {
		return nil
	}
	var count int64
	if err := s.database(ctx).Model(&db.ContestMembership{}).Where("user_id = ? AND role = ?", actor.ID, "organizer").Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrForbidden
	}
	return nil
}

func (s *Service) CanReadSeries(ctx context.Context, actor *db.User, series *db.Series) error {
	if err := s.ManageContest(ctx, actor, series.ContestID); err == nil {
		return nil
	} else if !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrUnauthorized) {
		return err
	}
	if err := requireUser(actor); err != nil {
		return err
	}
	contest, err := db.GetContest(s.database(ctx), series.ContestID)
	if err != nil {
		return err
	}
	if contest.Visibility != db.ContestPublished {
		return ErrForbidden
	}
	now := s.now()
	if contest.StartAt != nil && now.Before(*contest.StartAt) {
		return ErrForbidden
	}
	release := series.ReleaseAt
	if release == nil {
		release = series.StartAt
	}
	if release != nil && now.Before(*release) {
		return ErrForbidden
	}
	var count int64
	if err := s.database(ctx).Model(&db.ContestMembership{}).Where("contest_id = ? AND user_id = ?", series.ContestID, actor.ID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrForbidden
	}
	return nil
}

// CanSubmit is the shared eligibility policy for MR2; no submission is created here.
func (s *Service) CanSubmit(ctx context.Context, actor *db.User, seriesID uint) error {
	if err := requireUser(actor); err != nil {
		return err
	}
	series, err := db.GetSeries(s.database(ctx), seriesID)
	if err != nil {
		return err
	}
	if err := s.CanReadSeries(ctx, actor, series); err != nil {
		return err
	}
	var count int64
	if err := s.database(ctx).Model(&db.ContestMembership{}).Where("contest_id = ? AND user_id = ? AND role = ?", series.ContestID, actor.ID, "participant").Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrForbidden
	}
	contest, err := db.GetContest(s.database(ctx), series.ContestID)
	if err != nil {
		return err
	}
	if contest.Visibility != db.ContestPublished || contest.ArchivedAt != nil {
		return ErrForbidden
	}
	now := s.now()
	for _, window := range [][2]*time.Time{{contest.StartAt, contest.EndAt}, {series.StartAt, series.EndAt}} {
		if window[0] != nil && now.Before(*window[0]) || window[1] != nil && !now.Before(*window[1]) {
			return ErrForbidden
		}
	}
	return nil
}
