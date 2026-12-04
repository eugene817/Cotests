package db

import (
	"strings"

	"gorm.io/gorm"
)

func CreateContest(database *gorm.DB, contest *Contest) error {
	if err := validateContest(contest); err != nil {
		return err
	}
	return Write(database, func(tx *gorm.DB) error {
		if err := tx.Create(contest).Error; err != nil {
			return err
		}
		return Audit(tx, "contest.create", "contest", contest.ID)
	})
}

func ListContests(database *gorm.DB) ([]Contest, error) {
	var contests []Contest
	if err := database.Order("id DESC").Find(&contests).Error; err != nil {
		return nil, err
	}
	return contests, nil
}

func GetContest(database *gorm.DB, contestID uint) (*Contest, error) {
	var contest Contest
	if err := database.First(&contest, contestID).Error; err != nil {
		return nil, err
	}
	return &contest, nil
}

func ListPublicContests(database *gorm.DB) ([]Contest, error) {
	var contests []Contest
	if err := database.Where("visibility = ?", ContestPublished).
		Order("start_at ASC, id DESC").
		Find(&contests).Error; err != nil {
		return nil, err
	}
	return contests, nil
}

func GetPublicContest(database *gorm.DB, contestID uint) (*Contest, error) {
	var contest Contest
	if err := database.Where("id = ?", contestID).
		Where("visibility = ?", ContestPublished).
		First(&contest).Error; err != nil {
		return nil, err
	}
	return &contest, nil
}

func UpdateContest(database *gorm.DB, contest *Contest) error {
	if contest.ID == 0 {
		return gorm.ErrRecordNotFound
	}
	if err := validateContest(contest); err != nil {
		return err
	}
	return Write(database, func(tx *gorm.DB) error {
		if err := EditableContest(tx, contest.ID); err != nil {
			return err
		}
		result := tx.Model(&Contest{}).Where("id = ?", contest.ID).Updates(map[string]any{
			"title":       contest.Title,
			"description": contest.Description,
			"visibility":  contest.Visibility,
			"start_at":    contest.StartAt,
			"end_at":      contest.EndAt,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return Audit(tx, "contest.update."+contest.Visibility, "contest", contest.ID)
	})
}

func DeleteContest(database *gorm.DB, contestID uint) error {
	return Write(database, func(tx *gorm.DB) error {
		if err := EditableContest(tx, contestID); err != nil {
			return err
		}
		result := tx.Delete(&Contest{}, contestID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

func validateContest(contest *Contest) error {
	contest.Title = strings.TrimSpace(contest.Title)
	contest.Description = strings.TrimSpace(contest.Description)
	if contest.Visibility == "" {
		contest.Visibility = ContestDraft
	}
	if contest.Title == "" {
		return ValidationError{"contest title is required"}
	}
	if len(contest.Title) > 300 || len(contest.Description) > 100000 {
		return ValidationError{"contest fields are too large"}
	}
	if contest.Visibility != ContestDraft && contest.Visibility != ContestPublished {
		return ValidationError{"invalid contest visibility"}
	}
	if contest.StartAt != nil && contest.EndAt != nil && !contest.EndAt.After(*contest.StartAt) {
		return ValidationError{"contest end time must be after start time"}
	}
	return nil
}

func CreateSeries(database *gorm.DB, series *Series) error {
	if err := validateSeries(series); err != nil {
		return err
	}
	if err := EditableContest(database, series.ContestID); err != nil {
		return err
	}
	return database.Omit("Contest").Create(series).Error
}

type SeriesTaskSummary struct {
	AssignmentID uint
	SeriesID     uint
	Code         string
	Position     int
	Title        string
	RevisionID   uint
}

func ListSeriesTasks(database *gorm.DB, seriesID uint) ([]SeriesTaskSummary, error) {
	var tasks []SeriesTaskSummary
	if err := database.Table("series_problems sp").
		Select("sp.id AS assignment_id, sp.series_id, sp.code, sp.position, p.title, sp.published_revision_id AS revision_id").
		Joins("JOIN problems p ON p.id = sp.problem_id").
		Where("sp.series_id = ?", seriesID).
		Order("sp.position ASC, sp.id ASC").
		Scan(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func ListSeries(database *gorm.DB, contestID uint) ([]Series, error) {
	var series []Series
	if err := database.Where("contest_id = ?", contestID).Order("position ASC").Find(&series).Error; err != nil {
		return nil, err
	}
	return series, nil
}

func GetSeries(database *gorm.DB, seriesID uint) (*Series, error) {
	var series Series
	if err := database.First(&series, seriesID).Error; err != nil {
		return nil, err
	}
	return &series, nil
}

func UpdateSeries(database *gorm.DB, series *Series) error {
	if series.ID == 0 {
		return gorm.ErrRecordNotFound
	}
	if err := validateSeries(series); err != nil {
		return err
	}
	if err := EditableContest(database, series.ContestID); err != nil {
		return err
	}
	result := database.Model(&Series{}).Where("id = ? AND contest_id = ?", series.ID, series.ContestID).Updates(map[string]any{
		"title":      series.Title,
		"position":   series.Position,
		"start_at":   series.StartAt,
		"end_at":     series.EndAt,
		"release_at": series.ReleaseAt,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func validateSeries(series *Series) error {
	series.Title = strings.TrimSpace(series.Title)
	if series.ContestID == 0 {
		return ValidationError{"contest is required"}
	}
	if series.Title == "" || len(series.Title) > 300 {
		return ValidationError{"series title must contain between 1 and 300 bytes"}
	}
	if series.Position < 0 {
		return ValidationError{"series position must not be negative"}
	}
	if series.StartAt != nil && series.EndAt != nil && !series.EndAt.After(*series.StartAt) {
		return ValidationError{"series end time must be after start time"}
	}
	return nil
}

func DeleteSeries(database *gorm.DB, seriesID uint) error {
	return Write(database, func(tx *gorm.DB) error {
		series, err := GetSeries(tx, seriesID)
		if err != nil {
			return err
		}
		if err := EditableContest(tx, series.ContestID); err != nil {
			return err
		}
		result := tx.Delete(&Series{}, seriesID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}
