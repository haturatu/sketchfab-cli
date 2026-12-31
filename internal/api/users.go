package api

import (
	"context"
	"net/url"
)

// User returns a user given by uid or username.
func (c *Client) User(ctx context.Context, name string) (Object, error) {
	if !uidPattern.MatchString(name) {
		// Undocumented for users, but the documented username search is fuzzy
		// and often leaves out the exact match.
		name = "@" + url.PathEscape(name)
	}
	return c.Get(ctx, "/users/"+name, nil, nil)
}
