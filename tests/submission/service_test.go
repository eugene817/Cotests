package submission_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/judge"
	"cotests/internal/submission"
	"cotests/tests/internal/testutil"
	"gorm.io/gorm"
)

type recordingJudge struct{ calls atomic.Int32 }

func (j *recordingJudge) RequestEvaluation(context.Context, uint) error {
	j.calls.Add(1)
	return judge.ErrUnavailable
}

func TestSubmissionDatabaseContract(t *testing.T) {
	for name, factory := range map[string]func(*testing.T) *gorm.DB{"sqlite": testutil.NewDatabase, "postgres": testutil.NewPostgresDatabase} {
		t.Run(name, func(t *testing.T) {
			f := testutil.NewContentFixture(t, factory(t))
			ctx := context.Background()
			j := &recordingJudge{}
			s := &submission.Service{Content: f.Content, Judge: j, MaxSourceBytes: 4096, MaxSubmissions: 100}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			source := "int main() { return 0; }\n"
			var wg sync.WaitGroup
			results := make(chan *db.Submission, 4)
			errs := make(chan error, 4)
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					item, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "retry-key", strings.NewReader(source))
					results <- item
					errs <- err
				}()
			}
			wg.Wait()
			close(errs)
			close(results)
			for err := range errs {
				must(err)
			}
			var saved *db.Submission
			for item := range results {
				if saved != nil && item.ID != saved.ID {
					t.Fatal("parallel retries created multiple submissions")
				}
				saved = item
			}
			if j.calls.Load() != 1 {
				t.Fatalf("judge calls=%d", j.calls.Load())
			}
			if saved.RevisionID != f.Revision.ID || submission.Present(saved).Status != "saved_not_judged" {
				t.Fatal("wrong pinned revision/status")
			}
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "retry-key", strings.NewReader("different")); !errors.Is(err, content.ErrConflict) {
				t.Fatalf("conflicting retry: %v", err)
			}
			if _, err := s.Save(ctx, f.Outsider, f.Assignment.ID, "cpp", "outsider", strings.NewReader(source)); !errors.Is(err, content.ErrForbidden) {
				t.Fatalf("outsider: %v", err)
			}
			if _, err := s.Get(ctx, f.Outsider, saved.ID); !errors.Is(err, content.ErrForbidden) {
				t.Fatalf("source leaked: %v", err)
			}
			_, err := s.Get(ctx, f.Organizer, saved.ID)
			must(err)
			fileRecord, err := s.Source(ctx, f.Participant, saved.ID)
			must(err)
			file, err := f.Content.Store.Open(fileRecord)
			must(err)
			raw, err := io.ReadAll(file)
			must(err)
			must(file.Close())
			if string(raw) != source {
				t.Fatal("source bytes changed")
			}
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "python", "language", strings.NewReader(source)); err == nil {
				t.Fatal("unsupported language accepted")
			}
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "large", strings.NewReader(strings.Repeat("x", 4097))); !errors.Is(err, artifact.ErrTooLarge) {
				t.Fatalf("oversized source: %v", err)
			}
			past := time.Now().Add(-time.Hour)
			f.Contest.EndAt = &past
			must(db.UpdateContest(f.Content.DB, f.Contest))
			_, err = s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "retry-key", strings.NewReader(source))
			must(err)
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "late", strings.NewReader(source)); !errors.Is(err, content.ErrForbidden) {
				t.Fatalf("late submission: %v", err)
			}
			f.Contest.EndAt = nil
			must(db.UpdateContest(f.Content.DB, f.Contest))
			failure := errors.New("submission metadata failed")
			must(f.Content.DB.Callback().Create().After("gorm:create").Register("test:submission_failure", func(tx *gorm.DB) {
				if tx.Statement.Table == "submissions" {
					tx.AddError(failure)
				}
			}))
			_, err = s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "rollback", strings.NewReader(source))
			if !errors.Is(err, failure) {
				t.Fatalf("expected metadata failure: %v", err)
			}
			must(f.Content.DB.Callback().Create().Remove("test:submission_failure"))
			entries, err := os.ReadDir(f.Content.Store.Root)
			must(err)
			if len(entries) != 1 {
				t.Fatalf("rollback left %d files", len(entries))
			}
			zero := 0
			must(f.Content.DB.Model(f.Participant).Update("submission_limit", zero).Error)
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "quota", strings.NewReader(source)); !errors.Is(err, artifact.ErrQuota) {
				t.Fatalf("submission quota: %v", err)
			}
			must(f.Content.DB.Model(f.Participant).Update("submission_limit", nil).Error)
			one := int64(1)
			must(f.Content.DB.Model(f.Participant).Update("storage_limit_bytes", one).Error)
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "storage", strings.NewReader(source)); !errors.Is(err, artifact.ErrQuota) {
				t.Fatalf("storage quota: %v", err)
			}
			must(f.Content.DB.Model(f.Participant).Update("storage_limit_bytes", nil).Error)
			if err := db.DeleteContest(f.Content.DB, f.Contest.ID); !db.IsReferenceError(err) {
				t.Fatalf("history cascade: %v", err)
			}
			if err := f.Content.DB.Delete(&db.SeriesProblem{}, f.Assignment.ID).Error; !db.IsReferenceError(err) {
				t.Fatalf("assignment delete: %v", err)
			}
			must(f.Content.RemoveMember(ctx, f.Organizer, f.Contest.ID, f.Participant.ID))
			_, err = s.Get(ctx, f.Participant, saved.ID)
			must(err)
			old := time.Now().Add(-2 * time.Hour)
			must(f.Content.DB.Model(fileRecord).Update("created_at", old).Error)
			_, err = f.Content.Collect(ctx, f.Admin)
			must(err)
			file, err = f.Content.Store.Open(fileRecord)
			must(err)
			must(file.Close())
			must(db.ArchiveContest(f.Content.DB, f.Contest.ID))
			if _, err := s.Save(ctx, f.Participant, f.Assignment.ID, "cpp", "archived", strings.NewReader(source)); err == nil {
				t.Fatal("archived contest accepted submission")
			}
		})
	}
}

func TestConcurrentConflictAndQuotaAdmission(t *testing.T) {
	for engine, factory := range map[string]func(*testing.T) *gorm.DB{"sqlite": testutil.NewDatabase, "postgres": testutil.NewPostgresDatabase} {
		t.Run(engine, func(t *testing.T) {
			for _, mode := range []string{"conflicting retry", "count quota"} {
				t.Run(mode, func(t *testing.T) {
					f := testutil.NewContentFixture(t, factory(t))
					j := &recordingJudge{}
					s := &submission.Service{Content: f.Content, Judge: j, MaxSourceBytes: 4096, MaxSubmissions: 1}
					results := make(chan error, 2)
					var wg sync.WaitGroup
					for i := 0; i < 2; i++ {
						wg.Add(1)
						go func(i int) {
							defer wg.Done()
							key, source := "same", "alpha"
							if i == 1 {
								if mode == "conflicting retry" {
									source = "beta"
								} else {
									key = "other"
								}
							}
							_, err := s.Save(t.Context(), f.Participant, f.Assignment.ID, "cpp", key, strings.NewReader(source))
							results <- err
						}(i)
					}
					wg.Wait()
					close(results)
					success, rejected := 0, 0
					for err := range results {
						if err == nil {
							success++
							continue
						}
						want := content.ErrConflict
						if mode == "count quota" {
							want = artifact.ErrQuota
						}
						if !errors.Is(err, want) {
							t.Fatal(err)
						}
						rejected++
					}
					if success != 1 || rejected != 1 || j.calls.Load() != 1 {
						t.Fatalf("admission: %d saves, %d rejects, %d judge calls", success, rejected, j.calls.Load())
					}
					var count int64
					if err := f.Content.DB.Model(&db.Submission{}).Count(&count).Error; err != nil {
						t.Fatal(err)
					}
					if count != 1 {
						t.Fatal("concurrent admission persisted excess rows")
					}
					entries, err := os.ReadDir(f.Content.Store.Root)
					if err != nil {
						t.Fatal(err)
					}
					if len(entries) != 1 {
						t.Fatal("rejected admission left source files")
					}
				})
			}
		})
	}
}
