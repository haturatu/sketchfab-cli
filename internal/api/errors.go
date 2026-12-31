package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// ErrNoCredentials is returned when an operation needs a token and none is set.
var ErrNoCredentials = errors.New("not logged in; run 'sf auth login' or set SKETCHFAB_API_TOKEN")

// Error is a non-2xx response from the API.
type Error struct {
	Method     string
	Path       string
	StatusCode int
	Detail     string
	Body       []byte
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s %s: HTTP %d %s", e.Method, e.Path, e.StatusCode, http.StatusText(e.StatusCode))
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

// IsAuth reports whether err was caused by missing or rejected credentials.
func IsAuth(err error) bool {
	var e *Error
	return errors.Is(err, ErrNoCredentials) ||
		errors.As(err, &e) && e.StatusCode == http.StatusUnauthorized
}

func newError(req *http.Request, status int, body []byte) *Error {
	return &Error{
		Method:     req.Method,
		Path:       req.URL.Path,
		StatusCode: status,
		Detail:     errorDetail(body),
		Body:       body,
	}
}

// errorDetail flattens the two JSON shapes the API uses, {"detail": "..."} and
// {"field": ["..."]}. HTML error pages yield an empty string.
func errorDetail(body []byte) string {
	var fields map[string]any
	if json.Unmarshal(body, &fields) != nil {
		return ""
	}
	if s, ok := fields["detail"].(string); ok {
		return s
	}
	parts := make([]string, 0, len(fields))
	for name, value := range fields {
		var text string
		switch v := value.(type) {
		case string:
			text = v
		case []any:
			items := make([]string, len(v))
			for i, item := range v {
				items[i] = fmt.Sprint(item)
			}
			text = strings.Join(items, ", ")
		default:
			raw, _ := json.Marshal(v)
			text = string(raw)
		}
		parts = append(parts, name+": "+text)
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}
