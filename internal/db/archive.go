package db

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

var ErrArchived = errors.New("resource is archived")

func EditableContest(database *gorm.DB, id uint) error {
	contest, err := GetContest(database, id)
	if err != nil {
		return err
	}
	if contest.ArchivedAt != nil {
		return ErrArchived
	}
	return nil
}

func ArchiveContest(database *gorm.DB, id uint) error {
	return Write(database, func(tx *gorm.DB) error {
		if _, err := GetContest(tx, id); err != nil {
			return err
		}
		if err := tx.Model(&Contest{}).Where("id = ? AND archived_at IS NULL", id).Update("archived_at", time.Now().UTC()).Error; err != nil {
			return err
		}
		return Audit(tx, "contest.archive", "contest", id)
	})
}

func ArchiveProblem(database *gorm.DB, id uint) error {
	return Write(database, func(tx *gorm.DB) error {
		if _, err := GetProblem(tx, id); err != nil {
			return err
		}
		if err := tx.Model(&Problem{}).Where("id = ? AND archived_at IS NULL", id).Update("archived_at", time.Now().UTC()).Error; err != nil {
			return err
		}
		return Audit(tx, "problem.archive", "problem", id)
	})
}
