// Package store defines the store.db capability seam for persistent SQLite storage.
package store

import (
	"database/sql"
	"io/fs"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the SQLite state store inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "store.db"

// Store provides lazy, WAL-mode SQLite access with strict 0700/0600 permissions.
type Store interface {
	HomeDir() string
	DBPath() string
	EnsureHome() error
	DB() (*sql.DB, error)
	MigrateFS(migrations fs.FS, dir string) error
	Close() error
}
