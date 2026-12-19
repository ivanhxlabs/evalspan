package capture

import "bytes"

type Buffer struct {
	Limit      int
	Truncated  bool
	OnTruncate func()
	buf        bytes.Buffer
}

func (b *Buffer) Bytes() []byte { return b.buf.Bytes() }

func (b *Buffer) Write(p []byte) (int, error) {
	room := b.Limit - b.buf.Len()
	if len(p) > room && !b.Truncated {
		b.Truncated = true
		if b.OnTruncate != nil {
			b.OnTruncate()
		}
	}
	if room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
