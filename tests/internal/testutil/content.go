package testutil

import (
	"context"
	"testing"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"gorm.io/gorm"
)

type ContentFixture struct {
	Content                                 *content.Service
	Admin, Organizer, Participant, Outsider *db.User
	Contest                                 *db.Contest
	Series                                  *db.Series
	Problem                                 *db.Problem
	Revision                                *db.ProblemRevision
	Assignment                              *db.SeriesProblem
}

func NewContentFixture(t *testing.T, database *gorm.DB) *ContentFixture {
	t.Helper()
	f := &ContentFixture{Content: &content.Service{DB: database, Store: artifact.Store{Root: t.TempDir(), MaxBytes: 4096, MaxTotalBytes: 1 << 20, MaxOwnerBytes: 1 << 19}}}
	f.Admin = CreateAdmin(t, database, "admin@mr2.test")
	f.Organizer = CreateUser(t, database, "organizer@mr2.test")
	f.Participant = CreateUser(t, database, "participant@mr2.test")
	f.Outsider = CreateUser(t, database, "outsider@mr2.test")
	f.Contest = &db.Contest{Title: "Contest", Visibility: db.ContestPublished}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.CreateContest(database, f.Contest))
	must(f.Content.SetMember(context.Background(), f.Admin, f.Contest.ID, f.Organizer.ID, "organizer"))
	must(f.Content.SetMember(context.Background(), f.Organizer, f.Contest.ID, f.Participant.ID, "participant"))
	f.Series = &db.Series{ContestID: f.Contest.ID, Title: "Round"}
	must(f.Content.SaveSeries(context.Background(), f.Organizer, f.Series))
	f.Problem = &db.Problem{OwnerID: f.Organizer.ID, Title: "Problem", Code: "p"}
	f.Revision = &db.ProblemRevision{Statement: "Immutable statement", LanguageMetadata: `["cpp"]`}
	must(db.CreateProblem(database, f.Problem, f.Revision))
	must(db.PublishRevision(database, f.Revision.ID, time.Now()))
	f.Assignment = &db.SeriesProblem{SeriesID: f.Series.ID, PublishedRevisionID: f.Revision.ID, Code: "A"}
	must(f.Content.Assign(context.Background(), f.Organizer, f.Assignment))
	return f
}
