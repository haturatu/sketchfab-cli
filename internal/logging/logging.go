// Package logging writes diagnostics: DEBUG and INFO go to stdout, WARN and
// ERROR go to stderr.
package logging

import (
	"fmt"
	"io"
)

// Logger is a minimal leveled logger.
type Logger struct {
	Out   io.Writer
	Err   io.Writer
	Debug bool
	// Color highlights the level of messages written to Err.
	Color bool
}

// Debugf logs request-level detail when debugging is enabled.
func (l *Logger) Debugf(format string, args ...any) {
	if l.Debug {
		fmt.Fprintf(l.Out, "debug: "+format+"\n", args...)
	}
}

// Infof logs the outcome of a command that has no data to print.
func (l *Logger) Infof(format string, args ...any) {
	fmt.Fprintf(l.Out, format+"\n", args...)
}

// Warnf logs a recoverable problem.
func (l *Logger) Warnf(format string, args ...any) {
	fmt.Fprintf(l.Err, l.level("warning", "33")+format+"\n", args...)
}

// Errorf logs a failure.
func (l *Logger) Errorf(format string, args ...any) {
	fmt.Fprintf(l.Err, l.level("error", "31")+format+"\n", args...)
}

func (l *Logger) level(name, color string) string {
	if l.Color {
		return "\x1b[" + color + "m" + name + ":\x1b[0m "
	}
	return name + ": "
}
