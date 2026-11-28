package account_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"cotests/internal/account"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/tests/internal/testutil"
	"gorm.io/gorm"
)

func TestAccountDatabaseContract(t *testing.T) {
	for name, factory := range map[string]func(*testing.T) *gorm.DB{"sqlite": testutil.NewDatabase, "postgres": testutil.NewPostgresDatabase} {
		t.Run(name, func(t *testing.T) {
			database := factory(t)
			ctx := context.Background()
			now := time.Now().UTC()
			s := &account.Service{DB: database, Now: func() time.Time { return now }}
			admin := testutil.CreateAdmin(t, database, "admin@account.test")
			user := testutil.CreateUser(t, database, "user@account.test")
			other := testutil.CreateUser(t, database, "other@account.test")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			first := testutil.CreateSession(t, database, user.ID)
			second := testutil.CreateSession(t, database, user.ID)
			foreign := testutil.CreateSession(t, database, other.ID)
			updated, err := s.UpdateProfile(ctx, user, " New name ")
			must(err)
			if updated.Name != "New name" {
				t.Fatal("name was not normalized")
			}
			if _, err := s.UpdateProfile(ctx, user, strings.Repeat("x", 201)); err == nil {
				t.Fatal("unbounded profile accepted")
			}
			if _, err := s.Sessions(ctx, user, foreign, 50, 0); !errors.Is(err, content.ErrUnauthorized) {
				t.Fatalf("foreign session accepted: %v", err)
			}
			if _, err := s.ChangePassword(ctx, user, first, "wrong", "password2"); err == nil {
				t.Fatal("current password was not checked")
			}
			rotated, err := s.ChangePassword(ctx, user, first, "password1", "password2")
			must(err)
			for _, token := range []string{first, second} {
				if _, err := db.GetSessionByToken(database, token); !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Fatal("old session survived rotation")
				}
			}
			rows, err := s.Sessions(ctx, user, rotated, 50, 0)
			must(err)
			if len(rows) != 1 || !rows[0].Current {
				t.Fatal("rotation did not retain exactly the current session")
			}
			bytes, err := json.Marshal(rows)
			must(err)
			if strings.Contains(string(bytes), rotated) || strings.Contains(string(bytes), "token_hash") {
				t.Fatal("session credential leaked")
			}
			if err := s.RevokeSession(ctx, other, rows[0].ID); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatal("foreign session revoked")
			}
			must(s.RevokeSession(ctx, user, rows[0].ID))
			missing, err := s.IssueRecovery(ctx, "missing@account.test")
			must(err)
			if missing != "" {
				t.Fatal("unknown account received token")
			}
			expired, err := s.IssueRecovery(ctx, user.Email)
			must(err)
			var record db.RecoveryToken
			must(database.Where("user_id = ?", user.ID).First(&record).Error)
			if record.TokenHash == expired || record.TokenHash != db.HashToken(expired) {
				t.Fatal("recovery token stored raw")
			}
			now = now.Add(15 * time.Minute)
			if err := s.Recover(ctx, expired, "password3"); err == nil {
				t.Fatal("expiry boundary accepted")
			}
			token, err := s.IssueRecovery(ctx, user.Email)
			must(err)
			testutil.CreateSession(t, database, user.ID)
			var wg sync.WaitGroup
			results := make(chan error, 2)
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); results <- s.Recover(ctx, token, "password3") }()
			}
			wg.Wait()
			close(results)
			success := 0
			for err := range results {
				if err == nil {
					success++
				} else {
					var validation db.ValidationError
					if !errors.As(err, &validation) {
						t.Fatal(err)
					}
				}
			}
			if success != 1 {
				t.Fatalf("recovery succeeded %d times", success)
			}
			var count int64
			must(database.Model(&db.Session{}).Where("user_id = ?", user.ID).Count(&count).Error)
			if count != 0 {
				t.Fatal("recovery retained sessions")
			}
			fresh, err := db.GetUserByEmail(database, user.Email)
			must(err)
			if !fresh.CheckPassword("password3") || fresh.CheckPassword("password2") {
				t.Fatal("recovery did not change password")
			}
			testutil.CreateSession(t, database, user.ID)
			must(s.SetDisabled(ctx, admin, user.ID, true, ""))
			if _, _, err := db.CreateSession(database, user.ID); err == nil {
				t.Fatal("disabled account got a session")
			}
			if _, err := s.User(ctx, user); !errors.Is(err, content.ErrUnauthorized) {
				t.Fatal("disabled actor still authorized")
			}
			must(database.Model(&db.Session{}).Where("user_id = ?", user.ID).Count(&count).Error)
			if count != 0 {
				t.Fatal("disabled account retained sessions")
			}
			must(s.SetDisabled(ctx, admin, user.ID, false, ""))
			_, _, err = db.CreateSession(database, user.ID)
			must(err)
		})
	}
}
