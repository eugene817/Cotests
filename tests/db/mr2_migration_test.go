package db_test

import (
	"testing"
	"time"

	"cotests/internal/db"
	"cotests/tests/internal/testutil"
	"gorm.io/gorm"
)

func TestMR2UpgradePreservesExistingData(t *testing.T) {
	for name, factory := range map[string]func(*testing.T) *gorm.DB{"sqlite": testutil.NewDatabase, "postgres": testutil.NewPostgresDatabase} {
		t.Run(name, func(t *testing.T) {
			database := factory(t)
			f := testutil.NewContentFixture(t, database)
			start := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
			if err := database.Model(f.Series).Update("release_at", start).Error; err != nil {
				t.Fatal(err)
			}
			// Remove only migration-8 additions to reconstruct the installed MR1
			// shape, retaining its real rows, indexes and foreign keys.
			for _, table := range []string{"replies", "questions", "recovery_tokens", "submissions", "audit_events", "write_locks"} {
				if err := database.Migrator().DropTable(table); err != nil {
					t.Fatal(err)
				}
			}
			for _, column := range []struct{ table, name string }{{"users", "disabled_at"}, {"users", "storage_limit_bytes"}, {"users", "submission_limit"}, {"contests", "archived_at"}, {"problems", "archived_at"}} {
				if err := database.Exec("ALTER TABLE " + column.table + " DROP COLUMN " + column.name).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := database.Exec("DELETE FROM schema_migrations WHERE version = 8").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(database); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(database); err != nil {
				t.Fatal(err)
			}
			user, err := db.GetUserByEmail(database, f.Participant.Email)
			if err != nil {
				t.Fatal(err)
			}
			if user.ID != f.Participant.ID || user.DisabledAt != nil || !user.CheckPassword("password1") {
				t.Fatal("upgrade changed account")
			}
			series, err := db.GetSeries(database, f.Series.ID)
			if err != nil {
				t.Fatal(err)
			}
			if series.ReleaseAt == nil || !series.ReleaseAt.Equal(start) {
				t.Fatal("upgrade changed schedule")
			}
			revision, err := db.GetProblemRevision(database, f.Revision.ID)
			if err != nil {
				t.Fatal(err)
			}
			if revision.Statement != f.Revision.Statement {
				t.Fatal("upgrade changed content")
			}
			var count int64
			if err := database.Model(&db.Submission{}).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatal("upgrade fabricated submissions")
			}
		})
	}
}
