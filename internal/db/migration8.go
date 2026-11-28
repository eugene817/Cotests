package db

import "gorm.io/gorm"

func createMR2Schema(database *gorm.DB) error {
	for _, addition := range []struct {
		model   any
		columns []string
	}{
		{&User{}, []string{"DisabledAt", "StorageLimitBytes", "SubmissionLimit"}},
		{&Contest{}, []string{"ArchivedAt"}},
		{&Problem{}, []string{"ArchivedAt"}},
	} {
		for _, column := range addition.columns {
			if !database.Migrator().HasColumn(addition.model, column) {
				if err := database.Migrator().AddColumn(addition.model, column); err != nil {
					return err
				}
			}
		}
	}
	for _, model := range []any{&writeLock{}, &AuditEvent{}, &Submission{}, &RecoveryToken{}, &Question{}, &Reply{}} {
		if err := database.Migrator().CreateTable(model); err != nil {
			return err
		}
	}
	return database.Create(&writeLock{ID: 1}).Error
}
