package codec

import (
	"bytes"
	"errors"
)

type ByteOrderMode int

type BitLayoutMode int

type Option func(*Config)

type Config struct {
	ByteOrder  ByteOrderMode
	BitLayout  BitLayoutMode
	NaNToZero  bool
	FileReader func(path string) ([]byte, error)
	FileWriter func(typeName string, data []byte) (string, error)
}

const (
	BigEndian ByteOrderMode = iota
	LittleEndian
)

const (
	MSBFirst BitLayoutMode = iota
	LSBFirst
)

var ErrFileReaderNotConfigured = errors.New("codec file reader is not configured")
var ErrFileWriterNotConfigured = errors.New("codec file writer is not configured")

// Codec holds a pre-built Config so callers can reuse it without reallocating
// Option slices and closures on every Marshal/Unmarshal/Decode call.
type Codec struct {
	cfg Config
}

func New(opts ...Option) *Codec {
	return &Codec{cfg: buildConfig(opts...)}
}

func (c *Codec) Marshal(v interface{}) ([]byte, error) {
	return marshalWithConfig(v, c.cfg)
}

func (c *Codec) Unmarshal(data []byte, v interface{}) error {
	return decodeWithConfig(bytes.NewBuffer(data), v, c.cfg)
}

func (c *Codec) Decode(buf *bytes.Buffer, v interface{}) error {
	return decodeWithConfig(buf, v, c.cfg)
}

func defaultConfig() Config {
	return Config{
		ByteOrder: BigEndian,
		BitLayout: MSBFirst,
		NaNToZero: false,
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
