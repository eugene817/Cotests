package content

import (
	"context"
	"errors"

	"cotests/internal/db"
)

type PublicSample struct {
	Position         int  `json:"position"`
	InputArtifactID  uint `json:"input_artifact_id"`
	OutputArtifactID uint `json:"output_artifact_id"`
}

type Statement struct {
	AssignmentID    uint           `json:"assignment_id"`
	RevisionID      uint           `json:"revision_id"`
	Title           string         `json:"title"`
	Code            string         `json:"code"`
	Statement       string         `json:"statement"`
	PDFArtifactID   *uint          `json:"pdf_artifact_id"`
	TimeLimitMillis *int64         `json:"time_limit_millis"`
	MemoryLimitKiB  *int64         `json:"memory_limit_kib"`
	Languages       string         `json:"language_metadata"`
	Samples         []PublicSample `json:"samples"`
}

func (s *Service) Statement(ctx context.Context, actor *db.User, id uint) (*Statement, error) {
	var assignment db.SeriesProblem
	if err := s.database(ctx).First(&assignment, id).Error; err != nil {
		return nil, err
	}
	series, err := db.GetSeries(s.database(ctx), assignment.SeriesID)
	if err != nil {
		return nil, err
	}
	if err := s.CanReadSeries(ctx, actor, series); err != nil {
		return nil, err
	}
	revision, err := db.GetProblemRevision(s.database(ctx), assignment.PublishedRevisionID)
	if err != nil {
		return nil, err
	}
	if revision.State != db.RevisionPublished {
		return nil, ErrForbidden
	}
	problem, err := db.GetProblem(s.database(ctx), assignment.ProblemID)
	if err != nil {
		return nil, err
	}
	result := &Statement{
		AssignmentID:    id,
		RevisionID:      revision.ID,
		Title:           problem.Title,
		Code:            assignment.Code,
		Statement:       revision.Statement,
		PDFArtifactID:   revision.PDFArtifactID,
		TimeLimitMillis: revision.TimeLimitMillis,
		MemoryLimitKiB:  revision.MemoryLimitKiB,
		Languages:       revision.LanguageMetadata,
		Samples:         []PublicSample{},
	}
	var tests []db.TestCase
	if err := s.database(ctx).Where("problem_revision_id = ? AND is_sample = ?", revision.ID, true).Order("position").Find(&tests).Error; err != nil {
		return nil, err
	}
	for _, test := range tests {
		result.Samples = append(result.Samples, PublicSample{test.Position, test.InputArtifactID, test.OutputArtifactID})
	}
	return result, nil
}

func (s *Service) Artifact(ctx context.Context, actor *db.User, id uint) (*db.Artifact, error) {
	if err := requireUser(actor); err != nil {
		return nil, err
	}
	var item db.Artifact
	if err := s.database(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	if admin(actor) {
		return &item, nil
	}
	// Ownership of a storage record alone is insufficient: it must still be
	// attached to content for which the user has authority.
	var revisions []db.ProblemRevision
	if err := s.database(ctx).Where("pdf_artifact_id = ? OR id IN (SELECT problem_revision_id FROM test_cases WHERE input_artifact_id = ? OR output_artifact_id = ?)", id, id, id).Find(&revisions).Error; err != nil {
		return nil, err
	}
	for _, revision := range revisions {
		if _, err := s.ManageProblem(ctx, actor, revision.ProblemID); err == nil {
			return &item, nil
		} else if !errors.Is(err, ErrForbidden) {
			return nil, err
		}
		if revision.State != db.RevisionPublished {
			continue
		}
		allowed := revision.PDFArtifactID != nil && *revision.PDFArtifactID == id
		if !allowed {
			var count int64
			if err := s.database(ctx).Model(&db.TestCase{}).Where("problem_revision_id = ? AND is_sample = ? AND (input_artifact_id = ? OR output_artifact_id = ?)", revision.ID, true, id, id).Count(&count).Error; err != nil {
				return nil, err
			}
			allowed = count > 0
		}
		if !allowed {
			continue
		}
		var assignments []db.SeriesProblem
		if err := s.database(ctx).Where("published_revision_id = ?", revision.ID).Find(&assignments).Error; err != nil {
			return nil, err
		}
		for _, assignment := range assignments {
			series, err := db.GetSeries(s.database(ctx), assignment.SeriesID)
			if err != nil {
				return nil, err
			}
			if err := s.CanReadSeries(ctx, actor, series); err == nil {
				return &item, nil
			} else if !errors.Is(err, ErrForbidden) {
				return nil, err
			}
		}
	}
	return nil, ErrForbidden
}
