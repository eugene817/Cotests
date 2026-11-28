package release_test

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cotests/internal/artifact"
	"cotests/internal/content"
	"cotests/internal/db"
	"cotests/internal/judge"
	"cotests/internal/maintenance"
	"cotests/internal/submission"
	"cotests/tests/internal/testutil"
	"gorm.io/gorm"
)

func seedBackup(t *testing.T, database *gorm.DB) (*testutil.ContentFixture, *db.Submission) {
	t.Helper()
	f := testutil.NewContentFixture(t, database)
	s := &submission.Service{Content: f.Content, Judge: judge.Noop{}, MaxSourceBytes: 4096, MaxSubmissions: 100}
	item, err := s.Save(t.Context(), f.Participant, f.Assignment.ID, "cpp", "backup", strings.NewReader("saved source\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Retain both public PDF and hidden test files along with the source.
	draft, err := db.CreateDraftRevision(database, f.Problem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Content.SaveTest(t.Context(), f.Organizer, draft.ID, 0, content.TestInput{Input: "hidden input", Output: "hidden output"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Content.UploadPDF(t.Context(), f.Organizer, draft.ID, strings.NewReader("%PDF-1.7\nstatement")); err != nil {
		t.Fatal(err)
	}
	if err := db.PublishRevision(database, draft.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	return f, item
}

func checkBackup(t *testing.T, database *gorm.DB, root string, f *testutil.ContentFixture, item *db.Submission) {
	t.Helper()
	store := artifact.Store{Root: root}
	report, err := maintenance.Verify(t.Context(), database, store)
	if err != nil {
		t.Fatal(err)
	}
	if report.Submissions != 1 || report.Artifacts != 4 || report.Revisions != 2 || report.Tests != 1 {
		t.Fatalf("restored inventory: %#v", report)
	}
	policy := *f.Content
	policy.DB = database
	policy.Store = store
	s := &submission.Service{Content: &policy, Judge: judge.Noop{}, MaxSourceBytes: 4096, MaxSubmissions: 100}
	metadata, err := s.Get(t.Context(), f.Participant, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.RevisionID != item.RevisionID {
		t.Fatal("restored submission changed pinned revision")
	}
	fileRecord, err := s.Source(t.Context(), f.Participant, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.Open(fileRecord)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if string(raw) != "saved source\n" {
		t.Fatal("source changed after restore")
	}
	revision, err := db.GetProblemRevision(database, f.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	if revision.Statement != "Immutable statement" {
		t.Fatal("statement changed after restore")
	}
	if err := os.WriteFile(filepath.Join(root, fileRecord.StorageKey), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := maintenance.Verify(context.Background(), database, store); err == nil {
		t.Fatal("corrupted backup passed verification")
	}
}

func TestSQLiteRestartAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "original.db")
	database, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	f, item := seedBackup(t, database)
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	// Closing all writers makes a byte-for-byte DB/artifact copy consistent.
	copyPath := filepath.Join(t.TempDir(), "restored.db")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(f.Content.Store.Root)); err != nil {
		t.Fatal(err)
	}
	restarted, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	restartedPool, _ := restarted.DB()
	defer restartedPool.Close()
	if err := db.Migrate(restarted); err != nil {
		t.Fatal(err)
	}
	if _, err := maintenance.Verify(t.Context(), restarted, f.Content.Store); err != nil {
		t.Fatal(err)
	}
	restored, err := db.Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	restoredPool, _ := restored.DB()
	defer restoredPool.Close()
	if err := db.Migrate(restored); err != nil {
		t.Fatal(err)
	}
	checkBackup(t, restored, root, f, item)
}

// The optional container prefix lets local rehearsals use matching PostgreSQL
// tools without installing clients on the host. CI uses native client binaries.
func pgTool(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	if container := os.Getenv("COTESTS_PG_TOOLS_CONTAINER"); container != "" {
		return exec.Command("docker", append([]string{"exec", "-i", container, name}, args...)...)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip("install matching pg_dump/psql or set COTESTS_PG_TOOLS_CONTAINER")
	}
	return exec.Command(path, args...)
}

func toolDSN(t *testing.T, dsn string) string {
	t.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Del("search_path")
	parsed.RawQuery = query.Encode()
	if os.Getenv("COTESTS_PG_TOOLS_CONTAINER") != "" {
		parsed.Host = "localhost:5432"
	}
	return parsed.String()
}

func TestPostgresSnapshotRestore(t *testing.T) {
	database := testutil.NewPostgresDatabase(t)
	// Check tools before creating data or a restore database.
	_ = pgTool(t, "pg_dump", "--version")
	_ = pgTool(t, "psql", "--version")
	f, item := seedBackup(t, database)
	var schema string
	if err := database.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	base := os.Getenv("COTESTS_TEST_POSTGRES_DSN")
	dump, err := pgTool(t, "pg_dump", "--dbname", toolDSN(t, base), "--schema", schema, "--no-owner", "--no-acl").Output()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := db.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := admin.DB()
	t.Cleanup(func() { _ = pool.Close() })
	name := "restore_" + schema // generated identifier contains only [a-z0-9_]
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal("restore rehearsal requires disposable CREATEDB permission: ", err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE " + name).Error; err != nil {
			t.Error(err)
		}
	})
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	command := pgTool(t, "psql", "--dbname", toolDSN(t, parsed.String()), "--no-psqlrc", "--set", "ON_ERROR_STOP=1")
	command.Stdin = bytes.NewReader(dump)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("restore: %v: %s", err, output)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	restored, err := db.Open(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	restorePool, _ := restored.DB()
	t.Cleanup(func() { _ = restorePool.Close() })
	if err := db.Migrate(restored); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(f.Content.Store.Root)); err != nil {
		t.Fatal(err)
	}
	checkBackup(t, restored, root, f, item)
}
