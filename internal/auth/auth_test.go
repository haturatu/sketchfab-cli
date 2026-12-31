package auth

import (
	"errors"
	"os"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/haturatu/sketchfab-cli/internal/api"
)

var cred = api.Credential{Token: "secret", Scheme: "Token"}

func TestKeyring(t *testing.T) {
	keyring.MockInit()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, _, err := Load("alice"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	// Moving to the keyring must remove the plain-text copy.
	path, err := SaveFile("alice", cred)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveKeyring("alice", cred); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("auth.json still exists: %v", err)
	}
	got, source, err := Load("alice")
	if err != nil || got != cred || source != "keyring" {
		t.Errorf("Load = %+v, %q, %v", got, source, err)
	}
	if err := Delete("alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load("alice"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestFileFallback(t *testing.T) {
	keyring.MockInitWithError(errors.New("no keyring"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := SaveKeyring("alice", cred); err == nil {
		t.Fatal("SaveKeyring succeeded")
	}
	path, err := SaveFile("alice", cred)
	if err != nil {
		t.Fatal(err)
	}
	got, source, err := Load("alice")
	if err != nil || got != cred || source != path {
		t.Errorf("Load = %+v, %q, %v", got, source, err)
	}
}

func TestEnvironmentPrecedence(t *testing.T) {
	t.Setenv(EnvAPIToken, "")
	t.Setenv(EnvAccessToken, "oauth")
	if c, env := FromEnv(); c.Scheme != "Bearer" || env != EnvAccessToken {
		t.Errorf("FromEnv = %+v, %q", c, env)
	}
	t.Setenv(EnvAPIToken, "api")
	if c, env := FromEnv(); c.Scheme != "Token" || c.Token != "api" || env != EnvAPIToken {
		t.Errorf("FromEnv = %+v, %q", c, env)
	}
}
