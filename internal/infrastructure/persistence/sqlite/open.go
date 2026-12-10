package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	ormdialect "github.com/domainry/domainry-orm/dialect"
	_ "modernc.org/sqlite"
)

type Resources struct {
	Database *sql.DB
	Renderer ormdialect.Renderer
}

func Open(ctx context.Context, path string) (Resources, error) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) {
		return Resources{}, errors.New("MONITOR_DATABASE_PATH must be an absolute path in authenticated mode")
	}
	parent := filepath.Dir(path)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return Resources{}, errors.New("MONITOR_DATABASE_PATH parent directory is unavailable")
	}
	dsn := (&url.URL{Scheme: "file", Path: path}).String() + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)"
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		return Resources{}, errors.New("open Monitor operator state database")
	}
	database.SetMaxOpenConns(1)
	database.SetMaxIdleConns(1)
	closeOnFailure := func(failure error) (Resources, error) {
		return Resources{}, errors.Join(failure, database.Close())
	}
	if err = database.PingContext(ctx); err != nil {
		return closeOnFailure(errors.New("connect Monitor operator state database"))
	}
	if err = os.Chmod(path, 0o600); err != nil {
		return closeOnFailure(errors.New("secure Monitor operator state database"))
	}
	return Resources{Database: database, Renderer: NewEngine().Renderer("")}, nil
}
