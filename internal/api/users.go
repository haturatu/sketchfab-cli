package api

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// User looks a user up by uid or, failing that, by exact username.
func (c *Client) User(ctx context.Context, name string) (Object, error) {
	if uidPattern.MatchString(name) {
		return c.Get(ctx, "/users/"+name, nil, nil)
	}
	users, err := c.List(ctx, "/search", url.Values{"type": {"users"}, "username": {name}}, maxPageSize)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if s, _ := u["username"].(string); strings.EqualFold(s, name) {
			return u, nil
		}
	}
	return nil, fmt.Errorf("user %q not found", name)
}
