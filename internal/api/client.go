// Package api is a small client for the Sketchfab Data API v3.
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the production API root.
const DefaultBaseURL = "https://api.sketchfab.com/v3"

const (
	requestTimeout = 60 * time.Second
	maxAttempts    = 3
	maxRetryDelay  = 60 * time.Second
	maxJSONBody    = 64 << 20
)

// Object is a decoded JSON object. Responses are kept untyped so that --json
// can expose every field the API returns.
type Object = map[string]any

// Credential is a token together with its Authorization scheme.
type Credential struct {
	Token string `json:"token"`
	// Scheme is "Token" for API tokens and "Bearer" for OAuth access tokens.
	Scheme string `json:"scheme"`

	// The remaining fields are set by the OAuth login and used to renew it.
	RefreshToken string `json:"refresh_token,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	// ExpiresAt and RenewAt are Unix times; 0 means unknown.
	ExpiresAt int64 `json:"expires_at,omitempty"`
	RenewAt   int64 `json:"renew_at,omitempty"`
}

// Client talks to the Sketchfab API.
type Client struct {
	BaseURL    string
	HTTP       *http.Client
	Credential Credential
	UserAgent  string
	Debugf     func(format string, args ...any)
	// ModelsPath is the models endpoint: that of the user or an organization.
	ModelsPath string
	// RetryDelay is the base of the exponential backoff.
	RetryDelay time.Duration
}

// New returns a client for the production API.
func New(cred Credential, userAgent string) *Client {
	return &Client{
		BaseURL:    DefaultBaseURL,
		HTTP:       &http.Client{},
		Credential: cred,
		UserAgent:  userAgent,
		ModelsPath: "/models",
		RetryDelay: time.Second,
	}
}

func (c *Client) debugf(format string, args ...any) {
	if c.Debugf != nil {
		c.Debugf(format, args...)
	}
}

// RequireAuth fails early when no credential is configured.
func (c *Client) RequireAuth() error {
	if c.Credential.Token == "" {
		return ErrNoCredentials
	}
	return nil
}

// ResolveURL turns an API path such as "/me" or "v3/me" into an absolute URL.
// Absolute URLs are accepted only when they point at the API itself.
func (c *Client) ResolveURL(path string, query url.Values) (*url.URL, error) {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, err
	}
	var u *url.URL
	if strings.Contains(path, "://") {
		if u, err = url.Parse(path); err != nil {
			return nil, err
		}
		if !c.sameOrigin(u) {
			return nil, fmt.Errorf("refusing to send an API request to %s", u.Host)
		}
	} else {
		path = strings.TrimPrefix(strings.TrimPrefix(path, "/"), "v3/")
		if u, err = url.Parse(strings.TrimSuffix(c.BaseURL, "/") + "/" + path); err != nil {
			return nil, err
		}
		if u.Host != base.Host {
			return nil, fmt.Errorf("invalid API path %q", path)
		}
	}
	if len(query) > 0 {
		q := u.Query()
		for k, vs := range query {
			q[k] = vs
		}
		u.RawQuery = q.Encode()
	}
	return u, nil
}

func (c *Client) sameOrigin(u *url.URL) bool {
	base, err := url.Parse(c.BaseURL)
	return err == nil && u.Scheme == base.Scheme && u.Host == base.Host
}

func (c *Client) newRequest(ctx context.Context, method string, u *url.URL, body io.Reader, header http.Header) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	for k, vs := range header {
		req.Header[http.CanonicalHeaderKey(k)] = vs
	}
	req.Header.Set("User-Agent", c.UserAgent)
	// The token must never reach the storage hosts that serve archives.
	if c.Credential.Token != "" && c.sameOrigin(u) {
		scheme := c.Credential.Scheme
		if scheme == "" {
			scheme = "Token"
		}
		req.Header.Set("Authorization", scheme+" "+c.Credential.Token)
	}
	return req, nil
}

// Response is a fully read API response.
type Response struct {
	StatusCode int
	Proto      string
	Header     http.Header
	Body       []byte
}

// Request performs an API call. Only GET is retried: repeating a write whose
// response was lost could apply it twice.
func (c *Client) Request(ctx context.Context, method, path string, query url.Values, body []byte, header http.Header) (*Response, error) {
	u, err := c.ResolveURL(path, query)
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		res, err := c.attempt(ctx, method, u, body, header)
		if err == nil {
			return res, nil
		}
		retryable, wait := c.retryDelay(err, res, attempt)
		if method != http.MethodGet || attempt == maxAttempts || !retryable || ctx.Err() != nil {
			return res, err
		}
		c.debugf("retrying in %s: %v", wait, err)
		if err := Sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func (c *Client) attempt(ctx context.Context, method string, u *url.URL, body []byte, header http.Header) (*Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := c.newRequest(ctx, method, u, reader, header)
	if err != nil {
		return nil, err
	}
	return c.send(req)
}

func (c *Client) send(req *http.Request) (*Response, error) {
	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	c.debugf("%s %s: %s in %s", req.Method, req.URL.Path, resp.Status, time.Since(start).Round(time.Millisecond))
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBody))
	if err != nil {
		return nil, err
	}
	res := &Response{StatusCode: resp.StatusCode, Proto: resp.Proto, Header: resp.Header, Body: data}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return res, newError(req, resp.StatusCode, data)
	}
	return res, nil
}

func (c *Client) retryDelay(err error, res *Response, attempt int) (bool, time.Duration) {
	wait := c.RetryDelay << (attempt - 1)
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return true, wait
	}
	switch apiErr.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	default:
		return false, 0
	}
	if res != nil {
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s >= 0 {
			wait = time.Duration(s) * time.Second
			// Do not hold a terminal hostage for a long throttle window.
			if wait > maxRetryDelay {
				return false, 0
			}
		}
	}
	return true, wait
}

// Sleep waits for d or until ctx is done.
func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Get fetches a single JSON object.
func (c *Client) Get(ctx context.Context, path string, query url.Values, header http.Header) (Object, error) {
	res, err := c.Request(ctx, http.MethodGet, path, query, nil, header)
	if err != nil {
		return nil, err
	}
	return decodeObject(res.Body)
}

func decodeObject(data []byte) (Object, error) {
	var obj Object
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("decode API response: %w", err)
	}
	return obj, nil
}

// passwordHeader carries the password of a protected model.
func passwordHeader(password string) http.Header {
	if password == "" {
		return nil
	}
	return http.Header{"X-Skfb-Model-Pwd": {base64.StdEncoding.EncodeToString([]byte(password))}}
}
