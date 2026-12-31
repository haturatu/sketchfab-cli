package api

import (
	"context"
	"net/url"
	"strconv"
)

// maxPageSize is the API's cap; larger values fall back to the default.
const maxPageSize = 24

// List collects up to limit results across pages. A limit of 0 means all.
func (c *Client) List(ctx context.Context, path string, query url.Values, limit int) ([]Object, error) {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	if q.Get("count") == "" {
		count := maxPageSize
		if limit > 0 && limit < count {
			count = limit
		}
		q.Set("count", strconv.Itoa(count))
	}
	items := []Object{}
	seen := map[string]bool{}
	for {
		page, err := c.Get(ctx, path, q, nil)
		if err != nil {
			return nil, err
		}
		results, isList := page["results"].([]any)
		if !isList && page["uid"] != nil {
			// Some lists are documented as a single object.
			return []Object{page}, nil
		}
		for _, r := range results {
			if obj, ok := r.(Object); ok {
				items = append(items, obj)
			}
			if limit > 0 && len(items) == limit {
				return items, nil
			}
		}
		next, _ := page["next"].(string)
		if next == "" || seen[next] || len(results) == 0 {
			return items, nil
		}
		seen[next] = true
		// "next" already carries every query parameter.
		path, q = next, nil
	}
}
