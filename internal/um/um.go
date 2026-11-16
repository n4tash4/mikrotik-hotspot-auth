package um

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	base string
	user string
	pass string
	http *http.Client
}

func New(base, user, pass string) *Client {
	return &Client{
		base: strings.TrimRight(base, "/"),
		user: user,
		pass: pass,
		http: &http.Client{Timeout: 10 * time.Second},
	}
}

type User struct {
	ID       string
	Name     string
	Disabled bool
}

func (c *Client) Find(ctx context.Context, name string) (*User, error) {
	var rows []map[string]any
	q := url.Values{"name": {name}}
	if err := c.do(ctx, http.MethodGet, "/rest/user-manager/user?"+q.Encode(), nil, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		if str(r["name"]) == name {
			return &User{ID: str(r[".id"]), Name: name, Disabled: str(r["disabled"]) == "true"}, nil
		}
	}
	return nil, nil
}

func (c *Client) Create(ctx context.Context, name, group string, sharedUsers int, comment string) (*User, error) {
	pw, err := RandomPassword()
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"name":         name,
		"password":     pw,
		"group":        group,
		"shared-users": fmt.Sprint(sharedUsers),
		"disabled":     "true",
		"comment":      comment,
	}
	var out map[string]any
	if err := c.do(ctx, http.MethodPut, "/rest/user-manager/user", body, &out); err != nil {
		return nil, err
	}
	return &User{ID: str(out[".id"]), Name: name, Disabled: true}, nil
}

func (c *Client) EnsureProfile(ctx context.Context, name, profile string) error {
	var rows []map[string]any
	q := url.Values{"user": {name}}
	if err := c.do(ctx, http.MethodGet, "/rest/user-manager/user-profile?"+q.Encode(), nil, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		if str(r["user"]) == name {
			return nil
		}
	}
	body := map[string]any{"user": name, "profile": profile}
	return c.do(ctx, http.MethodPut, "/rest/user-manager/user-profile", body, nil)
}

func (c *Client) SetPassword(ctx context.Context, id, password string) error {
	return c.do(ctx, http.MethodPatch, "/rest/user-manager/user/"+url.PathEscape(id),
		map[string]any{"password": password}, nil)
}

func RandomPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var rdr io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.user, c.pass)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("routeros %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("routeros %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(body)))
	}
	if out == nil || len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return errors.New("routeros: unexpected response: " + err.Error())
	}
	return nil
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
