// Package auth stores credentials in the OS keyring, or in a private file when
// the user explicitly allows it.
package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/haturatu/sketchfab-cli/internal/api"
	"github.com/haturatu/sketchfab-cli/internal/config"
)

const (
	// EnvAPIToken holds an API token and overrides stored credentials.
	EnvAPIToken = "SKETCHFAB_API_TOKEN"
	// EnvAccessToken holds an OAuth 2.0 access token.
	EnvAccessToken = "SKETCHFAB_ACCESS_TOKEN"

	service       = "sketchfab-cli"
	sourceKeyring = "keyring"
	// keyringTimeout leaves time to unlock the keyring but avoids hanging
	// forever on a headless machine.
	keyringTimeout = 30 * time.Second
)

// ErrNotFound means no credential is stored for the user.
var ErrNotFound = errors.New("no stored credential")

// FromEnv returns the credential from the environment and the variable used.
func FromEnv() (api.Credential, string) {
	if t := os.Getenv(EnvAPIToken); t != "" {
		return api.Credential{Token: t, Scheme: "Token"}, EnvAPIToken
	}
	if t := os.Getenv(EnvAccessToken); t != "" {
		return api.Credential{Token: t, Scheme: "Bearer"}, EnvAccessToken
	}
	return api.Credential{}, ""
}

// Load returns the credential of user and where it was found.
func Load(user string) (api.Credential, string, error) {
	var cred api.Credential
	secret, keyringErr := withTimeout(func() (string, error) { return keyring.Get(service, user) })
	if keyringErr == nil {
		if err := json.Unmarshal([]byte(secret), &cred); err != nil {
			return cred, "", fmt.Errorf("decode keyring entry: %w", err)
		}
		return cred, sourceKeyring, nil
	}
	creds, path, err := readFile()
	if err != nil {
		return cred, "", err
	}
	if cred, ok := creds[user]; ok {
		return cred, path, nil
	}
	if errors.Is(keyringErr, keyring.ErrNotFound) {
		return cred, "", ErrNotFound
	}
	return cred, "", fmt.Errorf("%w (keyring: %v)", ErrNotFound, keyringErr)
}

// SaveKeyring stores a credential in the OS keyring.
func SaveKeyring(user string, cred api.Credential) error {
	data, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	_, err = withTimeout(func() (string, error) { return "", keyring.Set(service, user, string(data)) })
	if err != nil {
		return err
	}
	// Do not leave an older plain-text copy behind.
	return deleteFromFile(user)
}

// SaveFile stores a credential in auth.json with mode 0600 and returns its path.
func SaveFile(user string, cred api.Credential) (string, error) {
	creds, path, err := readFile()
	if err != nil {
		return "", err
	}
	creds[user] = cred
	if err := config.WriteJSON(path, creds); err != nil {
		return "", err
	}
	// The keyring is read first, so a stale entry would shadow the file.
	_, _ = withTimeout(func() (string, error) { return "", keyring.Delete(service, user) })
	return path, nil
}

// Delete removes a credential from every store.
func Delete(user string) error {
	_, err := withTimeout(func() (string, error) { return "", keyring.Delete(service, user) })
	fileErr := deleteFromFile(user)
	if fileErr != nil {
		return fileErr
	}
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("keyring: %w", err)
	}
	return nil
}

// Update replaces a stored credential in the store it was loaded from.
func Update(user string, cred api.Credential, source string) error {
	if source == sourceKeyring {
		return SaveKeyring(user, cred)
	}
	_, err := SaveFile(user, cred)
	return err
}

func deleteFromFile(user string) error {
	creds, path, err := readFile()
	if err != nil {
		return err
	}
	if _, ok := creds[user]; !ok {
		return nil
	}
	delete(creds, user)
	if len(creds) == 0 {
		return os.Remove(path)
	}
	return config.WriteJSON(path, creds)
}

func readFile() (map[string]api.Credential, string, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, "", err
	}
	path := filepath.Join(dir, "auth.json")
	creds := map[string]api.Credential{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return creds, path, nil
	}
	if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, "", fmt.Errorf("parse %s: %w", path, err)
	}
	return creds, path, nil
}

func withTimeout(f func() (string, error)) (string, error) {
	type result struct {
		value string
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := f()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.value, r.err
	case <-time.After(keyringTimeout):
		return "", errors.New("timed out waiting for the keyring")
	}
}
