package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

const (
	// EnvClientID and EnvClientSecret identify a registered OAuth application.
	EnvClientID     = "SKETCHFAB_CLIENT_ID"
	EnvClientSecret = "SKETCHFAB_CLIENT_SECRET"

	// DefaultOAuthURL is the root of the OAuth 2.0 endpoints.
	DefaultOAuthURL = "https://sketchfab.com/oauth2"

	tokenTimeout = 60 * time.Second
)

// ErrDenied means the user refused the authorization request.
var ErrDenied = errors.New("authorization was denied")

// OAuth runs the authorization code grant for one registered application.
type OAuth struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// Login waits for the browser to come back to the loopback redirect URI and
// exchanges the code for a token. open receives the authorization URL.
func (o *OAuth) Login(ctx context.Context, open func(string)) (api.Credential, error) {
	redirect, err := parseRedirect(o.RedirectURI)
	if err != nil {
		return api.Credential{}, err
	}
	// Listen first, so that the browser cannot arrive too early.
	listener, err := net.Listen("tcp", redirect.Host)
	if err != nil {
		return api.Credential{}, fmt.Errorf("listen for the OAuth redirect: %w", err)
	}
	state := rand.Text()
	type result struct {
		code string
		err  error
	}
	results := make(chan result, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != redirect.Path {
				http.NotFound(w, r)
				return
			}
			code, err := callbackCode(r.URL.Query(), state)
			if errors.Is(err, errBadState) {
				// Not an answer to our request; keep waiting for the real one.
				http.Error(w, "Unexpected state parameter.", http.StatusBadRequest)
				return
			}
			message := "Logged in. You can close this window and return to the terminal."
			if err != nil {
				message = "Login failed. Return to the terminal for details."
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, message)
			select {
			case results <- result{code, err}:
			default:
			}
		}),
	}
	go srv.Serve(listener)
	defer func() {
		// Let the browser receive the final page.
		stop, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if srv.Shutdown(stop) != nil {
			srv.Close()
		}
	}()

	open(strings.TrimSuffix(o.BaseURL, "/") + "/authorize/?" + url.Values{
		"response_type": {"code"},
		"client_id":     {o.ClientID},
		"redirect_uri":  {o.RedirectURI},
		"state":         {state},
	}.Encode())

	select {
	case <-ctx.Done():
		return api.Credential{}, ctx.Err()
	case r := <-results:
		if r.err != nil {
			return api.Credential{}, r.err
		}
		return o.token(ctx, url.Values{
			"grant_type":   {"authorization_code"},
			"code":         {r.code},
			"redirect_uri": {o.RedirectURI},
		})
	}
}

var errBadState = errors.New("unexpected OAuth state")

func callbackCode(q url.Values, state string) (string, error) {
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
		return "", errBadState
	}
	switch e := q.Get("error"); {
	case e == "access_denied":
		return "", ErrDenied
	case e != "":
		return "", oauthError(e, q.Get("error_description"))
	case q.Get("code") == "":
		return "", errors.New("the OAuth redirect has no authorization code")
	}
	return q.Get("code"), nil
}

// parseRedirect accepts only loopback URIs, since sf has to receive the code.
func parseRedirect(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid redirect URI: %w", err)
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme != "http" || u.Port() == "" || u.Port() == "0" || (host != "localhost" && (ip == nil || !ip.IsLoopback())) {
		return nil, fmt.Errorf("redirect URI %q must look like http://127.0.0.1:PORT/PATH", raw)
	}
	if u.Path == "" {
		// Browsers request "/" for an empty path.
		u.Path = "/"
	}
	return u, nil
}

// Refresh exchanges the refresh token of cred for a new credential.
func Refresh(ctx context.Context, baseURL string, cred api.Credential) (api.Credential, error) {
	if cred.RefreshToken == "" {
		return cred, errors.New("this login has no refresh token; use 'sf auth login --web'")
	}
	o := OAuth{BaseURL: baseURL, ClientID: cred.ClientID, ClientSecret: cred.ClientSecret}
	fresh, err := o.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {cred.RefreshToken},
	})
	if err != nil {
		return cred, err
	}
	if fresh.RefreshToken == "" {
		// The server may keep the old refresh token valid.
		fresh.RefreshToken = cred.RefreshToken
	}
	return fresh, nil
}

func (o *OAuth) token(ctx context.Context, form url.Values) (api.Credential, error) {
	var cred api.Credential
	form.Set("client_id", o.ClientID)
	form.Set("client_secret", o.ClientSecret)
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(o.BaseURL, "/")+"/token/", strings.NewReader(form.Encode()))
	if err != nil {
		return cred, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// Never forward the client secret to wherever a redirect points.
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return cred, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return cred, err
	}
	var t tokenResponse
	decodeErr := json.Unmarshal(data, &t)
	if t.Error != "" {
		return cred, oauthError(t.Error, t.Description)
	}
	if resp.StatusCode != http.StatusOK || decodeErr != nil || t.AccessToken == "" {
		return cred, fmt.Errorf("unexpected OAuth token response: HTTP %s", resp.Status)
	}
	cred = api.Credential{
		Token: t.AccessToken, Scheme: "Bearer", RefreshToken: t.RefreshToken,
		ClientID: o.ClientID, ClientSecret: o.ClientSecret,
	}
	if t.ExpiresIn > 0 {
		now := time.Now().Unix()
		cred.ExpiresAt = now + t.ExpiresIn
		// Expired sessions cannot be renewed, so renew well before the end.
		cred.RenewAt = now + t.ExpiresIn*3/4
	}
	return cred, nil
}

func oauthError(code, description string) error {
	if description != "" {
		code += ": " + description
	}
	return fmt.Errorf("OAuth error: %s", code)
}
