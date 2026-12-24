package codec

import (
	"bytes"
	"fmt"
	"strings"
)

var zeroPadding [64]byte

func writeFixedString(buf *bytes.Buffer, s string, byteCount int) error {
	if byteCount > 0 && len(s) > byteCount {
		return fmt.Errorf("string length %d exceeds byteCount %d", len(s), byteCount)
	}
	if _, err := buf.WriteString(s); err != nil {
		return err
	}
	pad := byteCount - len(s)
	for pad > 0 {
		n := pad
		if n > len(zeroPadding) {
			n = len(zeroPadding)
		}
		if _, err := buf.Write(zeroPadding[:n]); err != nil {
			return err
		}
		pad -= n
	}
	return nil
}

func isTrimSpaceOrZeroASCII(b byte) bool {
	return b == 0 || b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r'
}

func decodeFixedString(strBytes []byte) string {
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
