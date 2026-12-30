// Package sqlite implements the store.db Cordis plugin using pure-Go modernc.org/sqlite.
package sqlite

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var coreMigrations embed.FS

// Plugin provides store.db with lazy WAL-mode SQLite initialization.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "store/sqlite" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Optional(cliseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, cfg any) error {
	overrideHome, _ := cfg.(string)
	s := &sqliteStore{
		ctx:          ctx,
		overrideHome: overrideHome,
	}
	if _, err := ctx.Provide(storeseam.ServiceKey, s); err != nil {
		return err
	}
	ctx.Effect(func() {
		s.mu.Lock()
		s.disposed = true
		s.mu.Unlock()
		_ = s.Close()
	})
	return nil
}

type sqliteStore struct {
	ctx          *cordis.Context
	overrideHome string
	mu           sync.Mutex
	db           *sql.DB
	openedPath   string
	disposed     bool
	extraFS      []migSource
}

type migSource struct {
	fsys fs.FS
	dir  string
}

func (s *sqliteStore) HomeDir() string {
	if s.overrideHome != "" {
		return s.overrideHome
	}
	if reg, ok := cordis.Use[cliseam.Registry](s.ctx, cliseam.ServiceKey); ok && reg.Flags().Home != "" {
		return reg.Flags().Home
	}
	if env := os.Getenv("FAKTRI_HOME"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".faktri"
	}
	return filepath.Join(home, ".faktri")
}

func (s *sqliteStore) DBPath() string {
	return filepath.Join(s.HomeDir(), "faktri.db")
}

func (s *sqliteStore) EnsureHome() error {
	dir := s.HomeDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create home dir %q: %w", dir, err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(dir, 0o700)
	}
	return nil
}

func (s *sqliteStore) DB() (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disposed {
		return nil, fmt.Errorf("store/sqlite: context disposed")
	}
	target := s.DBPath()
	if s.db != nil && s.openedPath == target {
		return s.db, nil
	}
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
	if err := s.EnsureHome(); err != nil {
		return nil, err
	}

	dsn := target + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", target, err)
	}
	db.SetMaxOpenConns(1) // SQLite serializes writers cleanly; avoids SQLITE_BUSY under -race
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite %q: %w", target, err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(target, 0o600)
	}

	if err := applyMigrations(db, coreMigrations, "migrations"); err != nil {
		_ = db.Close()
		return nil, err
	}
	for _, src := range s.extraFS {
		if err := applyMigrations(db, src.fsys, src.dir); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	s.db = db
	s.openedPath = target
	return s.db, nil
}

func (s *sqliteStore) MigrateFS(migrations fs.FS, dir string) error {
	s.mu.Lock()
	s.extraFS = append(s.extraFS, migSource{fsys: migrations, dir: dir})
	db := s.db
	s.mu.Unlock()
	if db != nil {
		return applyMigrations(db, migrations, dir)
	}
	return nil
}

func (s *sqliteStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	s.openedPath = ""
	return err
}

func applyMigrations(db *sql.DB, fsys fs.FS, dir string) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return fmt.Errorf("read migrations dir %q: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	for _, name := range files {
		var exists int
		if err := db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if exists > 0 {
			continue
		}
		raw, err := fs.ReadFile(fsys, dir+"/"+name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(raw)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, name, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
	}
	return nil
}
