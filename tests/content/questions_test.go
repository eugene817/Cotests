package content_test

import (
	"context"
	"errors"
	"testing"

	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/tests/internal/testutil"
	"gorm.io/gorm"
)

func TestQuestionPrivacyAndArchives(t *testing.T) {
	for name, factory := range map[string]func(*testing.T) *gorm.DB{"sqlite": testutil.NewDatabase, "postgres": testutil.NewPostgresDatabase} {
		t.Run(name, func(t *testing.T) {
			f := testutil.NewContentFixture(t, factory(t))
			ctx := context.Background()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			question, err := f.Content.Ask(ctx, f.Participant, f.Contest.ID, &f.Assignment.ID, "Please clarify")
			must(err)
			if question.Public {
				t.Fatal("question published implicitly")
			}
			if _, err := f.Content.Question(ctx, f.Outsider, question.ID); !errors.Is(err, content.ErrForbidden) {
				t.Fatal("question leaked outside contest")
			}
			must(f.Content.SetMember(ctx, f.Organizer, f.Contest.ID, f.Outsider.ID, "participant"))
			if _, err := f.Content.Question(ctx, f.Outsider, question.ID); !errors.Is(err, content.ErrForbidden) {
				t.Fatal("private question leaked to other participant")
			}
			if _, err := f.Content.Reply(ctx, f.Participant, question.ID, "answer"); !errors.Is(err, content.ErrForbidden) {
				t.Fatal("participant answered as organizer")
			}
			reply, err := f.Content.Reply(ctx, f.Organizer, question.ID, "Clarification")
			must(err)
			if reply.QuestionID != question.ID {
				t.Fatal("reply lost parent")
			}
			if err := f.Content.PublishQuestion(ctx, f.Participant, question.ID); !errors.Is(err, content.ErrForbidden) {
				t.Fatal("participant published private question")
			}
			must(f.Content.PublishQuestion(ctx, f.Organizer, question.ID))
			_, err = f.Content.Question(ctx, f.Outsider, question.ID)
			must(err)
			other := &db.Contest{Title: "Other", Visibility: db.ContestPublished}
			must(db.CreateContest(f.Content.DB, other))
			if _, err := f.Content.Ask(ctx, f.Admin, other.ID, &f.Assignment.ID, "Wrong scope"); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("cross-contest assignment: %v", err)
			}
			must(db.ArchiveContest(f.Content.DB, f.Contest.ID))
			_, err = f.Content.Question(ctx, f.Participant, question.ID)
			must(err)
			if _, err := f.Content.Ask(ctx, f.Participant, f.Contest.ID, nil, "Archived"); !errors.Is(err, db.ErrArchived) {
				t.Fatalf("archive question: %v", err)
			}
			if _, err := f.Content.Reply(ctx, f.Organizer, question.ID, "Archived"); !errors.Is(err, db.ErrArchived) {
				t.Fatalf("archive reply: %v", err)
			}
			must(db.ArchiveProblem(f.Content.DB, f.Problem.ID))
			if _, err := db.CreateDraftRevision(f.Content.DB, f.Problem.ID); !errors.Is(err, db.ErrArchived) {
				t.Fatalf("archived problem editable: %v", err)
			}
		})
	}
}
