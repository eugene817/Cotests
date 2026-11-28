package app_test

import (
	"bytes"
	"html/template"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"cotests/internal/app"
	"cotests/internal/db"
	"cotests/static"
)

func TestEmbeddedTemplatesParse(t *testing.T) {
	sub := static.FS()
	if _, err := template.ParseFS(sub, "templates/*.html"); err != nil {
		t.Fatalf("parse templates: %v", err)
	}
}

func TestRunAdminCreate(t *testing.T) {
	database, closeDatabase, err := app.OpenDatabase(filepath.Join(t.TempDir(), "cotests.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(closeDatabase)

	passwords := []string{"password1", "password1"}
	var output bytes.Buffer
	err = app.RunAdminCreate([]string{"--email", " ADMIN@example.com ", "--name", "Admin"}, database, func(string) (string, error) {
		password := passwords[0]
		passwords = passwords[1:]
		return password, nil
	}, &output)
	if err != nil {
		t.Fatalf("run admin create: %v", err)
	}

	user, err := db.GetUserByEmail(database, "admin@example.com")
	if err != nil {
		t.Fatalf("load administrator: %v", err)
	}
	if user.Role != db.RoleAdmin || user.Name != "Admin" {
		t.Fatalf("administrator = %#v", user)
	}
	if !strings.Contains(output.String(), "Created administrator admin@example.com") {
		t.Fatalf("command output = %q", output.String())
	}
}

func TestRunAdminCreateRejectsDuplicateAndMismatchedPasswords(t *testing.T) {
	database, closeDatabase, err := app.OpenDatabase(filepath.Join(t.TempDir(), "cotests.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(closeDatabase)
	if _, err := db.CreateAdmin(database, "admin@example.com", "password1", "Admin"); err != nil {
		t.Fatalf("seed admin: %v", err)
	}

	for _, test := range []struct {
		name      string
		passwords []string
		want      string
	}{
		{"duplicate", []string{"password1", "password1"}, "already exists"},
		{"mismatch", []string{"password1", "password2"}, "do not match"},
	} {
		t.Run(test.name, func(t *testing.T) {
			passwords := append([]string(nil), test.passwords...)
			err := app.RunAdminCreate([]string{"--email", "admin@example.com"}, database, func(string) (string, error) {
				password := passwords[0]
				passwords = passwords[1:]
				return password, nil
			}, io.Discard)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("run admin create error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestRunCommandRejectsUnknownCommand(t *testing.T) {
	err := app.RunCommand([]string{"admin", "delete"}, "unused", nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("run command error = %v", err)
	}
}

func TestOperatorRecoveryAndDataVerification(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operator.db")
	database, closeDatabase, err := app.OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDatabase()
	user, err := db.CreateUser(database, "recovery@example.com", "password1", "User")
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := app.RunCommand([]string{"admin", "recover", "--email", user.Email}, path, nil, &output); err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(output.String())
	token := fields[len(fields)-1]
	if len(token) != 64 {
		t.Fatalf("recovery command did not return token: %q", output.String())
	}
	var record db.RecoveryToken
	if err := database.Where("user_id = ?", user.ID).First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if record.TokenHash == token || record.TokenHash != db.HashToken(token) {
		t.Fatal("recovery command stored raw token")
	}
	output.Reset()
	if err := app.RunCommand([]string{"admin", "verify-data", "--artifacts", t.TempDir()}, path, nil, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Verified 0 artifacts") {
		t.Fatalf("unexpected verification: %s", output.String())
	}
}
