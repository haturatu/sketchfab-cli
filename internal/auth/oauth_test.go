package auth

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestParseRedirect(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:8723/callback", "http://localhost:80", "http://[::1]:9/x"} {
		if _, err := parseRedirect(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "http://127.0.0.1/callback", "http://127.0.0.1:0/", "https://127.0.0.1:8723/",
		"http://example.com:80/", "http://0.0.0.0:80/", "myapp://path",
	} {
		if _, err := parseRedirect(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLoginIgnoresForeignStateAndReportsDenial(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	redirect := "http://" + l.Addr().String() + "/cb"
	l.Close()
	o := OAuth{BaseURL: "http://unused.invalid", ClientID: "id", RedirectURI: redirect}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = o.Login(ctx, func(link string) {
		u, err := url.Parse(link)
		if err != nil {
			t.Error(err)
			return
		}
		for _, step := range []struct {
			query url.Values
			want  int
		}{
			{url.Values{"code": {"evil"}, "state": {"forged"}}, http.StatusBadRequest},
			{url.Values{"error": {"access_denied"}, "state": {u.Query().Get("state")}}, http.StatusOK},
		} {
			resp, err := http.Get(redirect + "?" + step.query.Encode())
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != step.want {
				t.Errorf("%v: HTTP %d, want %d", step.query, resp.StatusCode, step.want)
			}
		}
	})
	if !errors.Is(err, ErrDenied) {
		t.Errorf("err = %v", err)
	}
}
