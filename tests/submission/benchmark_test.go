package submission_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/judge"
	"cotests/internal/submission"
)

// BenchmarkSaveSource measures the bounded storage workflow, never judging.
func BenchmarkSaveSource(b *testing.B) {
	database, err := db.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	pool, _ := database.DB()
	b.Cleanup(func() { _ = pool.Close() })
	check := func(err error) {
		b.Helper()
		if err != nil {
			b.Fatal(err)
		}
	}
	check(db.Migrate(database))
	user, err := db.CreateUser(database, "bench@example.test", "password1", "Bench")
	check(err)
	contest := &db.Contest{Title: "Bench", Visibility: db.ContestPublished}
	check(db.CreateContest(database, contest))
	series := &db.Series{ContestID: contest.ID, Title: "Round"}
	check(db.CreateSeries(database, series))
	check(database.Create(&db.ContestMembership{ContestID: contest.ID, UserID: user.ID, Role: "participant"}).Error)
	problem := &db.Problem{OwnerID: user.ID, Title: "Problem", Code: "bench"}
	revision := &db.ProblemRevision{Statement: "Statement"}
	check(db.CreateProblem(database, problem, revision))
	check(db.PublishRevision(database, revision.ID, time.Now()))
	assignment := &db.SeriesProblem{SeriesID: series.ID, ProblemID: problem.ID, PublishedRevisionID: revision.ID, Code: "A"}
	check(database.Create(assignment).Error)
	policy := &content.Service{DB: database, Store: artifact.Store{Root: b.TempDir(), MaxBytes: 4096}}
	s := &submission.Service{Content: policy, Judge: judge.Noop{}, MaxSourceBytes: 4096, MaxSubmissions: b.N + 1}
	source := strings.Repeat("x", 1024)
	b.ReportAllocs()
	b.SetBytes(int64(len(source)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := s.Save(context.Background(), user, assignment.ID, "cpp", fmt.Sprintf("bench-%d", i), strings.NewReader(source))
		check(err)
	}
	b.StopTimer()
	b.ReportMetric(float64(b.N*len(source)), "retained-bytes")
}
