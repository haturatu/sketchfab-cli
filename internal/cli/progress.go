package cli

import (
	"fmt"
	"io"
	"time"
)

// progress reports transferred bytes on stderr while being read through.
type progress struct {
	io.Reader
	a     *app
	label string
	total int64
	done  int64
	last  time.Time
}

// track wraps r with a progress line. It is a no-op without a terminal.
func (a *app) track(r io.Reader, label string, total int64) (io.Reader, func()) {
	if !a.errTTY {
		return r, func() {}
	}
	p := &progress{Reader: r, a: a, label: label, total: total}
	return p, func() { fmt.Fprint(a.err, "\r\x1b[K") }
}

func (p *progress) Read(b []byte) (int, error) {
	n, err := p.Reader.Read(b)
	p.done += int64(n)
	if now := time.Now(); now.Sub(p.last) > 100*time.Millisecond {
		p.last = now
		if p.total > 0 {
			fmt.Fprintf(p.a.err, "\r\x1b[K%s %3d%% %s / %s", p.label, p.done*100/p.total, humanBytes(p.done), humanBytes(p.total))
		} else {
			fmt.Fprintf(p.a.err, "\r\x1b[K%s %s", p.label, humanBytes(p.done))
		}
	}
	return n, err
}
