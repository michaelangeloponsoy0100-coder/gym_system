package database

import "database/sql"

// DB is an exported database handle used by other packages.
// It must be initialized by your application (e.g. main) before use.
var DB *sql.DB
