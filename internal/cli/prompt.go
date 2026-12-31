package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

func (a *app) canPrompt() bool { return a.inTTY && a.errTTY && a.cfg.Prompt }

// confirm asks a yes/no question. yes skips it.
func (a *app) confirm(ctx context.Context, yes bool, question string) error {
	if yes {
		return nil
	}
	if !a.canPrompt() {
		return errors.New("confirmation required; pass --yes to continue without a prompt")
	}
	fmt.Fprintf(a.err, "%s [y/N] ", question)
	answer, err := interruptible(ctx, func() (string, error) {
		line, err := bufio.NewReader(a.in).ReadString('\n')
		if errors.Is(err, io.EOF) {
			err = nil
		}
		return line, err
	})
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	}
	return errCancelled
}

// promptSecret reads a line from the terminal without echoing it.
func (a *app) promptSecret(ctx context.Context, label string) (string, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	fmt.Fprint(a.err, label)
	secret, err := interruptible(ctx, func() (string, error) {
		b, err := term.ReadPassword(fd)
		return string(b), err
	})
	if err != nil {
		// An interrupted read leaves echo disabled.
		_ = term.Restore(fd, state)
	}
	fmt.Fprintln(a.err)
	return strings.TrimSpace(secret), err
}

// interruptible runs a blocking read but returns as soon as ctx is done.
func interruptible(ctx context.Context, read func() (string, error)) (string, error) {
	type result struct {
		text string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		s, err := read()
		ch <- result{s, err}
	}()
	select {
	case r := <-ch:
		return r.text, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// readTextFile reads a file, or stdin when path is "-".
func (a *app) readTextFile(path string) (string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(a.in)
	} else {
		data, err = os.ReadFile(path)
	}
	return string(data), err
}

// readPassword reads a model password from a file, dropping the final newline.
func (a *app) readPassword(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	s, err := a.readTextFile(path)
	if err != nil {
		return "", err
	}
	if s = strings.TrimRight(s, "\r\n"); s == "" {
		return "", errors.New("the password file is empty")
	}
	return s, nil
}
