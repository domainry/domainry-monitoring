package mysql

import ormdialect "github.com/domainry/domainry-orm/dialect"

type Engine struct{ dialect ormdialect.Dialect }

func NewEngine() Engine {
	dialect, _ := ormdialect.New(ormdialect.MySQL)
	return Engine{dialect: dialect}
}

func (engine Engine) Renderer(schema string) ormdialect.Renderer {
	return engine.dialect.WithSchema(schema)
}
