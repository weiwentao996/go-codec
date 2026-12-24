package codec

import (
	"bytes"
	"fmt"
	"strings"
)

func writeFixedString(w *byteWriter, s string, byteCount int) error {
	if byteCount > 0 && len(s) > byteCount {
		return fmt.Errorf("string length %d exceeds byteCount %d", len(s), byteCount)
	}
	w.writeString(s)
	if pad := byteCount - len(s); pad > 0 {
		w.writeZeros(pad)
	}
	return nil
}

func isTrimSpaceOrZeroASCII(b byte) bool {
	return b == 0 || b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r'
}

func decodeFixedString(strBytes []byte, cString bool) string {
	if cString {
		if idx := bytes.IndexByte(strBytes, 0); idx >= 0 {
			return string(strBytes[:idx])
		}
		return string(strBytes)
	}

	start := 0
	end := len(strBytes)
	for start < end && isTrimSpaceOrZeroASCII(strBytes[start]) {
		start++
	}
	for end > start && isTrimSpaceOrZeroASCII(strBytes[end-1]) {
		end--
	}
	trimmed := strBytes[start:end]
	if len(trimmed) == 0 {
		return ""
	}
	if bytes.IndexByte(trimmed, 0) < 0 {
		return strings.TrimSpace(string(trimmed))
	}
	buf := make([]byte, len(trimmed))
	for i, b := range trimmed {
		if b == 0 {
			buf[i] = ' '
		} else {
			buf[i] = b
		}
	}
	return strings.TrimSpace(string(buf))
}
