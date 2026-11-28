package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cotests/internal/account"
	"cotests/internal/artifact"
	"cotests/internal/auth"
	"cotests/internal/config"
	"cotests/internal/db"
	"cotests/internal/maintenance"
	"cotests/internal/server"
	"cotests/static"

	"golang.org/x/term"
	"gorm.io/gorm"
)

// Main runs the command-line application or HTTP server.
func Main() {
	runtime, err := config.Load(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	if err := config.EnsureDataDir(runtime.DataDir); err != nil {
		log.Fatal(err)
	}
	if err := config.EnsureDataDir(runtime.ArtifactDir); err != nil {
		log.Fatal(err)
	}
	dsn := runtime.DatabaseDSN
	if len(os.Args) > 1 {
		if err := RunCommand(os.Args[1:], dsn, terminalPasswordPrompt(os.Stdin, os.Stdout), os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}

	database, closeDatabase, err := OpenDatabase(dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer closeDatabase()
	log.Println("migrations applied")

	sub := static.FS()

	tpl, err := template.ParseFS(sub, "templates/*.html")
	if err != nil {
		log.Fatalf("templates: %v", err)
	}

	r := server.NewRouter(database, http.FileServer(http.FS(sub)), tpl, server.Config{
		SecureCookies:    runtime.SecureCookies,
		PublicURL:        runtime.PublicURL,
		ArtifactDir:      runtime.ArtifactDir,
		MaxArtifactBytes: runtime.MaxArtifactBytes,
		MaxStorageBytes:  runtime.MaxStorageBytes,
		MaxImportBytes:   runtime.MaxImportBytes,
		MaxImportFiles:   runtime.MaxImportFiles,
		MaxSourceBytes:   runtime.MaxSourceBytes,
		MaxOwnerBytes:    runtime.MaxOwnerBytes,
		MaxSubmissions:   runtime.MaxSubmissions,
	})
	httpServer := &http.Server{Addr: runtime.ListenAddress, Handler: r, ReadHeaderTimeout: 5 * time.Second}

	go func() {
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		<-quit
		log.Println("shutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	if runtime.PublicURL != nil {
		log.Printf("listening on %s (public URL %s)", runtime.ListenAddress, runtime.PublicURL)
	} else {
		log.Printf("listening on %s", runtime.ListenAddress)
	}
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server: %v", err)
	}
}

type passwordPrompt func(label string) (string, error)

// OpenDatabase opens and migrates the database, returning its cleanup function.
func OpenDatabase(dsn string) (*gorm.DB, func(), error) {
	database, err := db.Open(dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("db: %w", err)
	}

	sqlDB, err := database.DB()
	if err != nil {
		return nil, nil, fmt.Errorf("db underlying: %w", err)
	}
	closeDatabase := func() {
		if err := sqlDB.Close(); err != nil {
			log.Printf("close database: %v", err)
		}
	}
	if err := db.Migrate(database); err != nil {
		closeDatabase()
		return nil, nil, fmt.Errorf("migrate: %w", err)
	}
	return database, closeDatabase, nil
}

// RunCommand executes an operator command using the supplied password prompt.
func RunCommand(args []string, dsn string, prompt passwordPrompt, output io.Writer) error {
	if len(args) < 2 || args[0] != "admin" || (args[1] != "create" && args[1] != "recover" && args[1] != "verify-data") {
		return errors.New("usage: cotests admin create|recover|verify-data [options]")
	}
	database, closeDatabase, err := OpenDatabase(dsn)
	if err != nil {
		return err
	}
	defer closeDatabase()
	if args[1] == "verify-data" {
		flags := flag.NewFlagSet("admin verify-data", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		root := flags.String("artifacts", "", "artifact directory from the backup")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || *root == "" {
			return errors.New("usage: cotests admin verify-data --artifacts /path/to/artifacts")
		}
		report, err := maintenance.Verify(context.Background(), database, artifact.Store{Root: *root})
		if err != nil {
			return err
		}
		fmt.Fprintf(output, "Verified %d artifacts (%d bytes), %d submissions, %d revisions, %d tests.\n", report.Artifacts, report.Bytes, report.Submissions, report.Revisions, report.Tests)
		return nil
	}

	if args[1] == "recover" {
		flags := flag.NewFlagSet("admin recover", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		email := flags.String("email", "", "account email")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || *email == "" {
			return errors.New("usage: cotests admin recover --email user@example.com")
		}
		token, err := (&account.Service{DB: database}).IssueRecovery(context.Background(), *email)
		if err != nil {
			return err
		}
		fmt.Fprintln(output, "Recovery request processed. Eligible tokens expire in 15 minutes.")
		if token != "" {
			fmt.Fprintln(output, token)
		}
		return nil
	}

	return RunAdminCreate(args[2:], database, prompt, output)
}

// RunAdminCreate creates an administrator in an already-open database.
func RunAdminCreate(args []string, database *gorm.DB, prompt passwordPrompt, output io.Writer) error {
	flags := flag.NewFlagSet("admin create", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	emailFlag := flags.String("email", "", "administrator email")
	nameFlag := flags.String("name", "", "administrator display name")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *emailFlag == "" {
		return errors.New("usage: cotests admin create --email admin@example.com [--name \"Administrator\"]")
	}

	email, err := auth.NormalizeEmail(*emailFlag)
	if err != nil {
		return err
	}
	password, err := prompt("Administrator password: ")
	if err != nil {
		return fmt.Errorf("read administrator password: %w", err)
	}
	confirmation, err := prompt("Confirm password: ")
	if err != nil {
		return fmt.Errorf("read administrator password confirmation: %w", err)
	}
	if password != confirmation {
		return errors.New("administrator passwords do not match")
	}
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}

	var user *db.User
	err = db.Write(database, func(tx *gorm.DB) error {
		var err error
		user, err = db.CreateAdmin(tx, email, password, *nameFlag)
		if err != nil {
			return err
		}
		return db.Audit(tx, "account.admin.create", "user", user.ID)
	})
	if err != nil {
		if db.IsDuplicateError(err) {
			return fmt.Errorf("an account already exists for %s", email)
		}
		return fmt.Errorf("create administrator: %w", err)
	}
	fmt.Fprintf(output, "Created administrator %s (user ID %d).\n", user.Email, user.ID)
	return nil
}

func terminalPasswordPrompt(input *os.File, output io.Writer) passwordPrompt {
	return func(label string) (string, error) {
		if !term.IsTerminal(int(input.Fd())) {
			return "", errors.New("administrator password prompt requires an interactive terminal")
		}
		if _, err := fmt.Fprint(output, label); err != nil {
			return "", err
		}
		password, err := term.ReadPassword(int(input.Fd()))
		fmt.Fprintln(output)
		if err != nil {
			return "", err
		}
		return string(password), nil
	}
}
