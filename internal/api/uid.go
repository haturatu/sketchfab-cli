package api

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	uidPattern     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	orgNamePattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]*$`)
	uidSlugPattern = regexp.MustCompile(`(?:^|-)([0-9a-f]{32})$`)
	// Models from 2012 and earlier have case-sensitive uids.
	oldUIDPattern = regexp.MustCompile(`(?:^|-)([0-9A-Za-z]{27})$`)
)

// ParseModelUID accepts a model uid or a Sketchfab model URL.
func ParseModelUID(arg string) (string, error) {
	if m := oldUIDPattern.FindStringSubmatch(arg); m != nil && m[1] == arg {
		return arg, nil
	}
	uid, err := parseUID(arg, "model", "3d-models", "models")
	if err == nil {
		return uid, nil
	}
	if u, urlErr := url.Parse(arg); urlErr == nil && (u.Host == "sketchfab.com" || u.Host == "www.sketchfab.com") {
		parent, last := path.Split(strings.TrimSuffix(u.Path, "/"))
		if m := oldUIDPattern.FindStringSubmatch(last); m != nil && (path.Base(parent) == "3d-models" || path.Base(parent) == "models") {
			return m[1], nil
		}
	}
	return "", err
}

// ParseCollectionUID accepts a collection uid or a Sketchfab collection URL.
func ParseCollectionUID(arg string) (string, error) {
	return parseUID(arg, "collection", "collections", "playlists")
}

func parseUID(arg, kind string, parents ...string) (string, error) {
	if s := strings.ToLower(arg); uidPattern.MatchString(s) {
		return s, nil
	}
	fail := fmt.Errorf("%q is not a %s UID or Sketchfab URL", arg, kind)
	raw := arg
	if strings.HasPrefix(raw, "sketchfab.com/") || strings.HasPrefix(raw, "www.sketchfab.com/") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fail
	}
	switch u.Host {
	case "sketchfab.com", "www.sketchfab.com", "api.sketchfab.com":
	default:
		return "", fail
	}
	// Collection embeds carry the uid in the query string.
	if s := strings.ToLower(u.Query().Get(kind)); uidPattern.MatchString(s) {
		return s, nil
	}
	parts := strings.Split(strings.ToLower(u.Path), "/")
	for i := 1; i < len(parts); i++ {
		for _, parent := range parents {
			if parts[i-1] != parent {
				continue
			}
			if m := uidSlugPattern.FindStringSubmatch(parts[i]); m != nil {
				return m[1], nil
			}
		}
	}
	return "", fail
}

// ParseUser accepts a username, a user uid or a profile URL.
func ParseUser(arg string) (string, error) {
	name := arg
	if u, err := url.Parse(arg); err == nil && (u.Host == "sketchfab.com" || u.Host == "www.sketchfab.com") {
		name, _, _ = strings.Cut(strings.Trim(u.Path, "/"), "/")
	}
	name = strings.TrimPrefix(name, "@")
	if name == "" || strings.ContainsAny(name, "/?#") {
		return "", fmt.Errorf("%q is not a username or Sketchfab profile URL", arg)
	}
	return name, nil
}

// OrgPath returns the endpoint of an organization given by name, uid or URL.
func OrgPath(arg string) (string, error) {
	name := arg
	if u, err := url.Parse(arg); err == nil && (u.Host == "sketchfab.com" || u.Host == "www.sketchfab.com") {
		name = strings.TrimPrefix(strings.Trim(u.Path, "/"), "orgs/")
		name, _, _ = strings.Cut(name, "/")
	}
	name = strings.TrimPrefix(name, "@")
	switch {
	case uidPattern.MatchString(name):
		return "/orgs/" + name, nil
	case orgNamePattern.MatchString(name):
		return "/orgs/@" + name, nil
	}
	return "", fmt.Errorf("%q is not an organization name, UID or URL", arg)
}
