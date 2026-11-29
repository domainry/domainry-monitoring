// Package saas exposes the standalone Domainry Monitor product facade.
package saas

import assembly "github.com/domainry/domainry-monitoring/internal/assembly/saas"

type Options = assembly.Options
type Server = assembly.Server
type ProductGuard = assembly.ProductGuard

func New(options Options) (*Server, error) { return assembly.New(options) }
