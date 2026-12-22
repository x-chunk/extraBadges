// Package module defines what a feature plugs into the Orbit core. A new
// feature is a new package under internal/modules and one line in cmd/orbit.
package module

import (
	"context"
	"database/sql"

	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

// Module is one server-side feature of Mauve.
type Module interface {
	// ID is the module's stable name in the API.
	ID() string
	// Version is the version of the module's API. It starts at 1 and grows
	// only with additive changes.
	Version() int
	// Config returns the module's public settings for /v1/config, if any.
	Config() map[string]any
	// Migrations build the module's tables, see db.Migrate.
	Migrations() []string
	Routes() []Route
	// Field is the key of the module's data about a user in API responses.
	Field() string
	// Lookup returns what everyone may see about the given users, leaving out
	// those with nothing to show. IDs are positive and unique.
	Lookup(ctx context.Context, ids []int64) (map[int64]any, error)
	// User returns what the admin sees about a user, or nil if the module
	// knows nothing about them.
	User(ctx context.Context, userID int64) (any, error)
	// Stats returns totals for the admin, with no per-user data.
	Stats(ctx context.Context) (map[string]int64, error)
	// DeleteUser erases everything the module holds about a user. The core
	// runs it for all modules in one transaction, so it must use tx only.
	DeleteUser(ctx context.Context, tx *sql.Tx, userID int64) error
}

// Access is who may call a route.
type Access int

const (
	// Admin routes need the admin token.
	Admin Access = iota + 1
	// User routes need an Orbit token; httpx.UserID tells whose it is.
	User
)

// Route is an endpoint of a module. The core checks access and rate limits
// before the handler runs.
type Route struct {
	Pattern string
	Access  Access
	// Limit gives a User route its own bucket per user. When zero, the route
	// shares the core's user bucket.
	Limit   ratelimit.Limit
	Handler httpx.HandlerFunc
}
