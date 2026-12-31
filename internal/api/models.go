package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Source identifies uploads made by this tool, as Sketchfab asks exporters to do.
const Source = "sf-cli"

// Processing states reported in a model's status.processing field.
const (
	Pending    = "PENDING"
	Processing = "PROCESSING"
	Succeeded  = "SUCCEEDED"
	Failed     = "FAILED"
)

// Me returns the authenticated user.
func (c *Client) Me(ctx context.Context) (Object, error) {
	if err := c.RequireAuth(); err != nil {
		return nil, err
	}
	return c.Get(ctx, "/me", nil, nil)
}

// Model returns the details of a model.
func (c *Client) Model(ctx context.Context, uid, password string) (Object, error) {
	model, err := c.Get(ctx, c.ModelsPath+"/"+uid, nil, passwordHeader(password))
	return single(model), err
}

// single unwraps a detail response. Those of organizations are documented as
// a list with one entry.
func single(obj Object) Object {
	if results, ok := obj["results"].([]any); ok && len(results) == 1 && obj["uid"] == nil {
		if inner, ok := results[0].(Object); ok {
			return inner
		}
	}
	return obj
}

// Org returns an organization. path is its endpoint from OrgPath.
func (c *Client) Org(ctx context.Context, path string) (Object, error) {
	if err := c.RequireAuth(); err != nil {
		return nil, err
	}
	org, err := c.Get(ctx, path, nil, nil)
	return single(org), err
}

// Archive is one downloadable format of a model.
type Archive struct {
	URL  string
	Size int64
}

// Downloads returns the short-lived archive URLs of a model, keyed by format.
func (c *Client) Downloads(ctx context.Context, uid, password string) (map[string]Archive, error) {
	if err := c.RequireAuth(); err != nil {
		return nil, err
	}
	obj, err := c.Get(ctx, c.ModelsPath+"/"+uid+"/download", nil, passwordHeader(password))
	if err != nil {
		return nil, err
	}
	archives := map[string]Archive{}
	for format, v := range obj {
		entry, _ := v.(Object)
		link, _ := entry["url"].(string)
		if link == "" {
			continue
		}
		size, _ := entry["size"].(float64)
		archives[format] = Archive{URL: link, Size: int64(size)}
	}
	return archives, nil
}

// Open starts downloading an archive. The caller closes the reader.
func (c *Client) Open(ctx context.Context, rawURL string) (io.ReadCloser, int64, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, 0, err
	}
	req, err := c.newRequest(ctx, http.MethodGet, u, nil, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, 0, fmt.Errorf("download from %s: HTTP %s", u.Host, resp.Status)
	}
	return resp.Body, resp.ContentLength, nil
}

// Upload creates a model and returns the response, which always has a uid.
func (c *Client) Upload(ctx context.Context, form Form, fileName string, file io.Reader, size int64) (Object, error) {
	form.Add("source", Source)
	res, err := c.SendFile(ctx, http.MethodPost, c.ModelsPath, form, "modelFile", fileName, file, size)
	if err != nil {
		return nil, err
	}
	obj, err := decodeObject(res.Body)
	if err != nil {
		return nil, err
	}
	obj = single(obj)
	if uid, _ := obj["uid"].(string); uid == "" {
		return nil, fmt.Errorf("the upload response has no uid")
	}
	return obj, nil
}

// ProcessingState extracts the processing state and failure reason of a model.
func ProcessingState(model Object) (state, reason string) {
	status, _ := model["status"].(Object)
	state, _ = status["processing"].(string)
	reason, _ = status["error"].(string)
	if state == "" {
		// Organization models carry the state at the top level.
		state, _ = model["processingStatus"].(string)
	}
	return strings.ToUpper(state), reason
}

// WaitProcessed polls until processing ends. onState is called on each change.
func (c *Client) WaitProcessed(ctx context.Context, uid string, interval time.Duration, onState func(string)) (Object, error) {
	last := ""
	for {
		model, err := c.Model(ctx, uid, "")
		if err != nil {
			return nil, err
		}
		state, reason := ProcessingState(model)
		if state != last && onState != nil {
			onState(state)
		}
		last = state
		switch state {
		case Succeeded:
			return model, nil
		case Failed:
			if reason == "" {
				reason = "no reason given"
			}
			return model, fmt.Errorf("processing of model %s failed: %s", uid, reason)
		case Pending, Processing:
		default:
			return model, fmt.Errorf("model %s has unknown processing state %q", uid, state)
		}
		if err := Sleep(ctx, interval); err != nil {
			return nil, err
		}
		if interval = interval * 3 / 2; interval > 15*time.Second {
			interval = 15 * time.Second
		}
	}
}
