package persistence

import (
	"fmt"

	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/driver"
	mysqlstore "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/mysql"
	postgresstore "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/postgres"
	sqlitestore "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/sqlite"
	ormdialect "github.com/domainry/domainry-orm/dialect"
	"github.com/domainry/domainry-orm/query"
)

type databaseEngine interface {
	Renderer(string) ormdialect.Renderer
}

func Renderer(name driver.Name, schema string) (query.Renderer, error) {
	var engine databaseEngine
	switch name {
	case driver.SQLite:
		engine = sqlitestore.NewEngine()
	case driver.MySQL:
		engine = mysqlstore.NewEngine()
	case driver.Postgres:
		engine = postgresstore.NewEngine()
	default:
		return nil, fmt.Errorf("unsupported Monitor database driver %q", name)
	}
	return engine.Renderer(schema), nil
}
