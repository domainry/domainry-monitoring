package base

import "github.com/domainry/domainry-orm/sqlhost"

// Database is the persistence surface shared by an owned SQL connection and
// a transaction. Pool lifecycle remains the responsibility of the process
// composition root.
type Database interface {
	sqlhost.Database
}
