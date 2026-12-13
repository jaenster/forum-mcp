// Package boards picks the implementation for the software a board runs.
package boards

import (
	"net/url"

	"github.com/jaenster/forum-mcp/internal/forum"
	"github.com/jaenster/forum-mcp/internal/phpbb"
	"github.com/jaenster/forum-mcp/internal/store"
	"github.com/jaenster/forum-mcp/internal/web"
)

// Board is a forum plus what the server reports about its connection.
type Board interface {
	forum.Board
	// Expired reports whether a saved login was rejected by the board.
	Expired() bool
	// Transport describes the kind of client the board sees.
	Transport() string
}

// Open returns the board at base. phpBB is the only software supported.
func Open(base *url.URL, site *store.Site, session web.SessionStore) Board {
	return phpbb.New(base, site, session)
}
