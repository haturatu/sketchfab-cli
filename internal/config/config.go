// Package config loads and saves settings under the XDG base directories.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const appDir = "sf"

// Formats are the archive formats the download API can return.
var Formats = []string{"glb", "gltf", "usdz", "source"}

// Config is the content of config.json.
type Config struct {
	Version        int      `json:"version"`
	ActiveUser     string   `json:"active_user,omitempty"`
	Users          []string `json:"users,omitempty"`
	Output         string   `json:"output"`
	Prompt         bool     `json:"prompt"`
	DownloadFormat string   `json:"download_format"`
	Cache          bool     `json:"cache"`
	Upload         Upload   `json:"upload"`
	OAuth          OAuth    `json:"oauth"`
}

// Upload holds upload defaults.
type Upload struct {
	Draft bool `json:"draft"`
}

// OAuth identifies the user's registered application. The client secret is a
// credential and is stored with the tokens instead.
type OAuth struct {
	ClientID    string `json:"client_id,omitempty"`
	RedirectURI string `json:"redirect_uri"`
}

// Default returns the built-in settings.
func Default() *Config {
	return &Config{
		Version: 1, Output: "table", Prompt: true, DownloadFormat: "glb",
		Upload: Upload{Draft: true},
		OAuth:  OAuth{RedirectURI: "http://127.0.0.1:8723/callback"},
	}
}

// Dir returns the configuration directory.
func Dir() (string, error) { return xdg("XDG_CONFIG_HOME", ".config") }

// CacheDir returns the cache directory.
func CacheDir() (string, error) { return xdg("XDG_CACHE_HOME", ".cache") }

func xdg(env, fallback string) (string, error) {
	// The XDG specification says relative paths must be ignored.
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return filepath.Join(dir, appDir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback, appDir), nil
}

// Load reads config.json, returning defaults when it does not exist.
func Load() (*Config, error) {
	cfg := Default()
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Version != 1 {
		return nil, fmt.Errorf("%s: unsupported config version %d", path, cfg.Version)
	}
	return cfg, nil
}

// Save writes config.json atomically.
func (c *Config) Save() error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	return WriteJSON(filepath.Join(dir, "config.json"), c)
}

// WriteJSON atomically replaces path with a file only the user can read.
func WriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// CreateTemp creates the file with mode 0600.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(data, '\n'))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// AddUser records a logged-in account and makes it active.
func (c *Config) AddUser(name string) {
	if !slices.Contains(c.Users, name) {
		c.Users = append(c.Users, name)
	}
	c.ActiveUser = name
}

// RemoveUser forgets an account; another known account becomes active.
func (c *Config) RemoveUser(name string) {
	c.Users = slices.DeleteFunc(c.Users, func(u string) bool { return u == name })
	if c.ActiveUser == name {
		c.ActiveUser = ""
		if len(c.Users) > 0 {
			c.ActiveUser = c.Users[0]
		}
	}
}

// Keys lists the settings available to "sf config".
var Keys = []string{"output", "prompt", "download_format", "cache", "upload.draft", "oauth.client_id", "oauth.redirect_uri"}

// Get returns a setting as text.
func (c *Config) Get(key string) (string, error) {
	switch key {
	case "output":
		return c.Output, nil
	case "download_format":
		return c.DownloadFormat, nil
	case "oauth.client_id":
		return c.OAuth.ClientID, nil
	case "oauth.redirect_uri":
		return c.OAuth.RedirectURI, nil
	}
	b, err := c.boolSetting(key)
	if err != nil {
		return "", err
	}
	return strconv.FormatBool(*b), nil
}

// Set validates and assigns a setting.
func (c *Config) Set(key, value string) error {
	switch key {
	case "output":
		return setEnum(&c.Output, key, value, []string{"table", "json"})
	case "download_format":
		return setEnum(&c.DownloadFormat, key, value, Formats)
	case "oauth.client_id":
		c.OAuth.ClientID = value
		return nil
	case "oauth.redirect_uri":
		c.OAuth.RedirectURI = value
		return nil
	}
	b, err := c.boolSetting(key)
	if err != nil {
		return err
	}
	v, err := strconv.ParseBool(value)
	if err != nil {
		return fmt.Errorf("%s must be true or false", key)
	}
	*b = v
	return nil
}

func (c *Config) boolSetting(key string) (*bool, error) {
	switch key {
	case "prompt":
		return &c.Prompt, nil
	case "cache":
		return &c.Cache, nil
	case "upload.draft":
		return &c.Upload.Draft, nil
	}
	return nil, fmt.Errorf("unknown setting %q (known: %s)", key, strings.Join(Keys, ", "))
}

func setEnum(dst *string, key, value string, allowed []string) error {
	if !slices.Contains(allowed, value) {
		return fmt.Errorf("%s must be one of: %s", key, strings.Join(allowed, ", "))
	}
	*dst = value
	return nil
}
