# go-codec

- [中文文档](README.zh-CN.md)

A lightweight, general-purpose binary struct codec for Go.

## Features

- Reflection-based `Marshal`, `MarshalAppend` (zero-alloc buffer reuse), `Unmarshal`, and streaming `Decode`
- Reusable `Codec` instances (`codec.New(opts...)`)
- `encode` / `decode` struct tags: `-`, `bitCount:N`, `subBitCount:N`, `byteCount:N`, `lenFrom:Field`, `if:Field==Val` / `if:Field!=Val`, `be`/`le`, `msb`/`lsb`, `file`
- Global and per-field scalar byte order (`BigEndian` / `LittleEndian`) and bitfield packing (`MSBFirst` / `LSBFirst`)
- Fixed-length string encoding/decoding (default trim or C-style NUL-terminated via `WithCString`)
- Optional `NaN`-to-zero float decoding (`WithNaNToZero`) and trailing-byte rejection (`WithDisallowTrailingBytes`)
- Structured `FieldError` with nested field paths preserving `errors.Is`/`errors.As` unwrap chains
- Optional `file` tag IO hooks (`WithFileReader` / `WithFileWriter`)
- Concurrency-safe struct metadata caching

## Quick Start

```go
import "github.com/weiwentao996/go-codec/codec"

b, err := codec.Marshal(&v)
err = codec.Unmarshal(b, &v)
```

### Reusable `Codec` & Zero-Alloc `MarshalAppend`

```go
c := codec.New(
    codec.WithByteOrder(codec.LittleEndian),
    codec.WithBitLayout(codec.LSBFirst),
)

buf := make([]byte, 0, 64)
buf, err := c.MarshalAppend(buf[:0], &v)
err = c.Unmarshal(buf, &out)
```

### Streaming decode on a shared buffer

```go
buf := bytes.NewBuffer(payload)
err := codec.Decode(buf, &header)
err = codec.Decode(buf, &body)
```

`Decode` consumes bytes sequentially from `*bytes.Buffer`. On error, the buffer and destination may be partially consumed/populated.

## Options

- `WithByteOrder(BigEndian | LittleEndian)`: default scalar byte order (`BigEndian`).
- `WithBitLayout(MSBFirst | LSBFirst)`: default bitfield packing order (`MSBFirst`).
- `WithNaNToZero(bool)`: when `true`, decoded IEEE-754 `NaN` floats become `0` (default `false`).
- `WithCString(bool)`: when `true`, fixed-length string decoding truncates at the first `\x00` byte (default `false`).
- `WithDisallowTrailingBytes(bool)`: when `true`, `Unmarshal` returns `ErrTrailingBytes` if unread bytes remain (default `false`).
- `WithFileReader(func(path string) ([]byte, error))`: hook for `encode:"file"`.
- `WithFileWriter(func(typeName string, data []byte) (string, error))`: hook for `decode:"file"`.

## Struct Tags

Supported `encode` and `decode` tag options (comma-separated):

- `-`: ignore field
- `bitCount:N`: pack/unpack an unsigned integer field using `N` bits (`1 <= N <= field bit width`)
- `subBitCount:N`: pack/unpack each unsigned integer element of an array or slice using `N` bits
- `byteCount:N`:
  - on `string`: fixed byte width (encode right-pads with `\x00` and errors if `len(s) > N`)
  - on decode `slice` / `array`: element byte stride used to infer slice length from remaining bytes
- `lenFrom:Field`: (decode slice only) read element count from a preceding exported integer field in the same struct
- `if:Field==Val` / `if:Field!=Val`: conditionally encode/decode the field only when a preceding exported integer or bool field (supports dotted nested paths like `Header.Mode==1`) matches; otherwise skip it
- `be` / `le`: per-field byte order override
- `msb` / `lsb`: per-field bitfield layout override
- `file`: delegate payload read/write to `FileReader` / `FileWriter` hooks

Example:

```go
type Packet struct {
    Header  uint16
    Sensor  uint16   `encode:"le" decode:"le"`
    Flags   [8]uint8 `encode:"subBitCount:1,lsb" decode:"subBitCount:1,lsb"`
    Name    string   `encode:"byteCount:8" decode:"byteCount:8"`
    Count   uint16
    Payload []byte   `decode:"lenFrom:Count"`
}
```
