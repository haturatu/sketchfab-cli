package api

import (
	"context"
	"fmt"
	"net/url"
)

// UserUID returns the uid of a user given by uid or username.
func (c *Client) UserUID(ctx context.Context, name string) (string, error) {
	if uidPattern.MatchString(name) {
		return name, nil
	}
	user, err := c.User(ctx, name)
	if err != nil {
		return "", err
	}
	uid, _ := user["uid"].(string)
	if uid == "" {
		return "", fmt.Errorf("the API did not report the uid of %q", name)
	}
	return uid, nil
}

// User returns a user given by uid or username.
func (c *Client) User(ctx context.Context, name string) (Object, error) {
	if !uidPattern.MatchString(name) {
		// Undocumented for users, but the documented username search is fuzzy
		// and often leaves out the exact match.
		name = "@" + url.PathEscape(name)
	}
	return c.Get(ctx, "/users/"+name, nil, nil)
}
