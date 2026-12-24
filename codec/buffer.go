package codec

import "io"

type byteWriter struct {
	buf []byte
}

func (w *byteWriter) grow(n int) {
	if n <= 0 || cap(w.buf)-len(w.buf) >= n {
		return
	}
	newCap := cap(w.buf) * 2
	if newCap < len(w.buf)+n {
		newCap = len(w.buf) + n
	}
	grown := make([]byte, len(w.buf), newCap)
	copy(grown, w.buf)
	w.buf = grown
}

func (w *byteWriter) writeByte(b byte) {
	w.buf = append(w.buf, b)
}

func (w *byteWriter) writeBytes(p []byte) {
	w.buf = append(w.buf, p...)
}

func (w *byteWriter) writeString(s string) {
	w.buf = append(w.buf, s...)
}

func (w *byteWriter) writeZeros(n int) {
	if n <= 0 {
		return
	}
	w.grow(n)
	start := len(w.buf)
	w.buf = w.buf[:start+n]
	for i := start; i < start+n; i++ {
		w.buf[i] = 0
	}
}

func (w *byteWriter) writeUint16(mode ByteOrderMode, v uint16) {
	if mode == LittleEndian {
		w.buf = append(w.buf, byte(v), byte(v>>8))
		return
	}
	w.buf = append(w.buf, byte(v>>8), byte(v))
}

func (w *byteWriter) writeUint32(mode ByteOrderMode, v uint32) {
	if mode == LittleEndian {
		w.buf = append(w.buf, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
		return
	}
	w.buf = append(w.buf, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

func (w *byteWriter) writeUint64(mode ByteOrderMode, v uint64) {
	if mode == LittleEndian {
		w.buf = append(w.buf,
			byte(v), byte(v>>8), byte(v>>16), byte(v>>24),
			byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56),
		)
		return
	}
	w.buf = append(w.buf,
		byte(v>>56), byte(v>>48), byte(v>>40), byte(v>>32),
		byte(v>>24), byte(v>>16), byte(v>>8), byte(v),
	)
}

type byteReader struct {
	data []byte
	pos  int
}

func (r *byteReader) remaining() int {
	return len(r.data) - r.pos
}

func (r *byteReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	b := r.data[r.pos]
	r.pos++
	return b, nil
}

func (r *byteReader) readExact(n int) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	rem := len(r.data) - r.pos
	if rem == 0 {
		return nil, io.EOF
	}
	if rem < n {
		return nil, io.ErrUnexpectedEOF
	}
	out := r.data[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *byteReader) peekRemainingCopy() []byte {
	return append([]byte(nil), r.data[r.pos:]...)
}

func (r *byteReader) consumeAll() {
	r.pos = len(r.data)
}
