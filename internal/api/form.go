package api

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// Form is an ordered list of multipart fields. Repeated names form arrays.
type Form []Field

// Field is one form entry.
type Field struct{ Name, Value string }

// Add appends one entry for each value.
func (f *Form) Add(name string, values ...string) {
	for _, v := range values {
		*f = append(*f, Field{name, v})
	}
}

func (f Form) write(w *multipart.Writer) error {
	for _, field := range f {
		if err := w.WriteField(field.Name, field.Value); err != nil {
			return err
		}
	}
	return nil
}

// Encode returns the multipart body and its content type.
func (f Form) Encode() ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := f.write(w); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// Send submits a form and returns the decoded response, or nil when it is empty.
func (c *Client) Send(ctx context.Context, method, path string, form Form) (Object, error) {
	if err := c.RequireAuth(); err != nil {
		return nil, err
	}
	body, contentType, err := form.Encode()
	if err != nil {
		return nil, err
	}
	res, err := c.Request(ctx, method, path, nil, body, http.Header{"Content-Type": {contentType}})
	if err != nil || len(bytes.TrimSpace(res.Body)) == 0 {
		return nil, err
	}
	return decodeObject(res.Body)
}

// Delete issues a DELETE request.
func (c *Client) Delete(ctx context.Context, path string, query url.Values) error {
	if err := c.RequireAuth(); err != nil {
		return err
	}
	_, err := c.Request(ctx, http.MethodDelete, path, query, nil, nil)
	return err
}

// SendFile streams one file as multipart/form-data. The length is computed up
// front so the request is not chunked and the file is never held in memory.
func (c *Client) SendFile(ctx context.Context, method, path string, form Form, fieldName, fileName string, file io.Reader, size int64) (*Response, error) {
	if err := c.RequireAuth(); err != nil {
		return nil, err
	}
	u, err := c.ResolveURL(path, nil)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := form.write(w); err != nil {
		return nil, err
	}
	if _, err := w.CreateFormFile(fieldName, fileName); err != nil {
		return nil, err
	}
	headLen := buf.Len()
	if err := w.Close(); err != nil {
		return nil, err
	}
	head, tail := buf.Bytes()[:headLen], buf.Bytes()[headLen:]
	body := io.MultiReader(bytes.NewReader(head), file, bytes.NewReader(tail))
	req, err := c.newRequest(ctx, method, u, body, http.Header{"Content-Type": {w.FormDataContentType()}})
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(buf.Len()) + size
	return c.send(req)
}
