package saas

import monitoringhttp "github.com/domainry/domainry-monitoring/internal/transport/http/saas"

type Options = monitoringhttp.Options
type Server = monitoringhttp.Handler
type ProductGuard = monitoringhttp.ProductGuard

func New(options Options) (*Server, error) { return monitoringhttp.New(options) }
