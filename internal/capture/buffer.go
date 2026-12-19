// Package capture keeps bounded process output while continuing to drain it.
package capture

import "bytes"

type Buffer struct {
	Limit     int
	Truncated bool
	buf       bytes.Buffer
}

func (b *Buffer) Bytes() []byte { return b.buf.Bytes() }

func (b *Buffer) Write(p []byte) (int, error) {
	room := b.Limit - b.buf.Len()
	if len(p) > room {
		b.Truncated = true
	}
	if room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
