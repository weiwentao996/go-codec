package codec

import (
	"bytes"
	"errors"
	"fmt"
)

type ByteOrderMode int

type BitLayoutMode int

type Option func(*Config)

type Config struct {
	ByteOrder             ByteOrderMode
	BitLayout             BitLayoutMode
	NaNToZero             bool
	CString               bool
	DisallowTrailingBytes bool
	FileReader            func(path string) ([]byte, error)
	FileWriter            func(typeName string, data []byte) (string, error)
}

const (
	BigEndian ByteOrderMode = iota
	LittleEndian
)

const (
	MSBFirst BitLayoutMode = iota
	LSBFirst
)

var (
	ErrFileReaderNotConfigured = errors.New("codec file reader is not configured")
	ErrFileWriterNotConfigured = errors.New("codec file writer is not configured")
	ErrTrailingBytes           = errors.New("codec trailing unread bytes remain")
)

// FieldError wraps a runtime encode/decode error with the struct field path.
type FieldError struct {
	Field string
	Err   error
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("codec field %q: %v", e.Field, e.Err)
}

func (e *FieldError) Unwrap() error {
	return e.Err
}

func wrapFieldError(fieldName string, err error) error {
	if err == nil {
		return nil
	}
	var fe *FieldError
	if errors.As(err, &fe) {
		return &FieldError{Field: fieldName + "." + fe.Field, Err: fe.Err}
	}
	return &FieldError{Field: fieldName, Err: err}
}

// Codec holds a pre-built Config so callers can reuse it without reallocating
// Option slices and closures on every Marshal/Unmarshal/Decode call.
type Codec struct {
	cfg Config
}

func New(opts ...Option) *Codec {
	return &Codec{cfg: buildConfig(opts...)}
}

func (c *Codec) Marshal(v interface{}) ([]byte, error) {
	return marshalAppendWithConfig(nil, v, c.cfg)
}

func (c *Codec) MarshalAppend(dst []byte, v interface{}) ([]byte, error) {
	return marshalAppendWithConfig(dst, v, c.cfg)
}

func (c *Codec) Unmarshal(data []byte, v interface{}) error {
	return unmarshalWithConfig(data, v, c.cfg)
}

func (c *Codec) Decode(buf *bytes.Buffer, v interface{}) error {
	return decodeBufferWithConfig(buf, v, c.cfg)
}

func defaultConfig() Config {
	return Config{
		ByteOrder: BigEndian,
		BitLayout: MSBFirst,
	}
}

func WithByteOrder(order ByteOrderMode) Option {
	return func(cfg *Config) {
		cfg.ByteOrder = order
	}
}

func WithBitLayout(layout BitLayoutMode) Option {
	return func(cfg *Config) {
		cfg.BitLayout = layout
	}
}

func WithNaNToZero(enabled bool) Option {
	return func(cfg *Config) {
		cfg.NaNToZero = enabled
	}
}

// WithCString configures fixed-length string decoding to terminate at the first
// NUL (0x00) byte instead of replacing NUL bytes with spaces and trimming.
func WithCString(enabled bool) Option {
	return func(cfg *Config) {
		cfg.CString = enabled
	}
}

// WithDisallowTrailingBytes causes Unmarshal to return ErrTrailingBytes if the
// input slice contains unread bytes after decoding finishes.
func WithDisallowTrailingBytes(enabled bool) Option {
	return func(cfg *Config) {
		cfg.DisallowTrailingBytes = enabled
	}
}

func WithFileReader(reader func(path string) ([]byte, error)) Option {
	return func(cfg *Config) {
		cfg.FileReader = reader
	}
}

func WithFileWriter(writer func(typeName string, data []byte) (string, error)) Option {
	return func(cfg *Config) {
		cfg.FileWriter = writer
	}
}

func buildConfig(opts ...Option) Config {
	cfg := defaultConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}
