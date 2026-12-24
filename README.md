# go-codec

- [中文文档](README.zh-CN.md)

A lightweight, general-purpose binary struct codec for Go.

## Features

- Reflection-based `Marshal` / `Unmarshal` and buffer-consuming streaming `Decode`
- Reusable `Codec` instances (`codec.New(opts...)`)
- `encode` / `decode` struct tags (`-`, `bitCount:N`, `subBitCount:N`, `byteCount:N`, `file`)
- Configurable scalar byte order (`BigEndian` / `LittleEndian`)
- Configurable bitfield packing order (`MSBFirst` / `LSBFirst`)
- Fixed-length string encoding/decoding with overflow checking
- Optional `NaN`-to-zero float decoding (`WithNaNToZero`)
- Optional `file` tag IO hooks (`WithFileReader` / `WithFileWriter`)
- Concurrency-safe struct metadata caching

## Quick Start

```go
import "github.com/weiwentao996/go-codec/codec"

b, err := codec.Marshal(v)
err = codec.Unmarshal(b, &v)
```

### Reusable `Codec`

```go
c := codec.New(
    codec.WithByteOrder(codec.LittleEndian),
    codec.WithBitLayout(codec.LSBFirst),
)
b, err := c.Marshal(&v)
err = c.Unmarshal(b, &out)
```

### Streaming decode on a shared buffer

```go
buf := bytes.NewBuffer(payload)
err := codec.Decode(buf, &header)
err = codec.Decode(buf, &body)
```

`Decode` consumes bytes sequentially from `*bytes.Buffer`. On error, the buffer and destination may be partially consumed/populated.

## Options

- `WithByteOrder(BigEndian | LittleEndian)`: scalar byte order for multi-byte numeric types (`int16`/`uint16`/`int32`/`uint32`/`int64`/`uint64`/`float32`/`float64`). Default: `BigEndian`.
- `WithBitLayout(MSBFirst | LSBFirst)`: bitfield packing order. Default: `MSBFirst`.
  - `MSBFirst`: packs bits from most-significant bit to least-significant bit within each byte.
  - `LSBFirst`: packs bits from least-significant bit to most-significant bit within each byte.
- `WithNaNToZero(bool)`: when `true`, decoded IEEE-754 `NaN` floats are converted to `0` (useful before `encoding/json.Marshal`). Default: `false` (preserves `NaN`).
- `WithFileReader(func(path string) ([]byte, error))`: hook used when encoding `encode:"file"` fields.
- `WithFileWriter(func(typeName string, data []byte) (string, error))`: hook used when decoding `decode:"file"` fields.

## Struct Tags

Supported `encode` and `decode` tag options:

- `-`: ignore field
- `bitCount:N`: pack/unpack an unsigned integer field using `N` bits (`1 <= N <= field bit width`)
- `subBitCount:N`: pack/unpack each unsigned integer element of an array or slice using `N` bits
- `byteCount:N`:
  - on `string`: fixed byte width (encode right-pads with `\x00` and returns an error if `len(s) > N`; decode converts `\x00` to space and trims whitespace)
  - on decode `slice` / `array`: element byte stride used to infer slice length from remaining buffer bytes
- `file`: delegate payload read/write to `FileReader` / `FileWriter` hooks (returns `ErrFileReaderNotConfigured` / `ErrFileWriterNotConfigured` if unset)

Example:

```go
type Packet struct {
    Flags [8]uint8 `encode:"subBitCount:1" decode:"subBitCount:1"`
    Name  string   `encode:"byteCount:8" decode:"byteCount:8"`
    A     uint8    `encode:"bitCount:3" decode:"bitCount:3"`
    B     uint8    `encode:"bitCount:5" decode:"bitCount:5"`
}
```
