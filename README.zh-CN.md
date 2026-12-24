# go-codec

- [English](README.md)

轻量级通用 Go 二进制结构体编解码库。

## 特性

- 基于反射的 `Marshal` / `Unmarshal` 以及消费共享 `*bytes.Buffer` 的流式 `Decode`
- 可复用的 `Codec` 实例（`codec.New(opts...)`）
- `encode` / `decode` 结构体标签（`-`、`bitCount:N`、`subBitCount:N`、`byteCount:N`、`file`）
- 可配置多字节标量字节序（`BigEndian` / `LittleEndian`）
- 可配置位域打包顺序（`MSBFirst` / `LSBFirst`）
- 定长字符串编解码与超长校验
- 可选浮点 `NaN` 转 `0`（`WithNaNToZero`）
- 可选 `file` 标签 IO 钩子（`WithFileReader` / `WithFileWriter`）
- 并发安全的结构体元数据缓存

## 快速开始

```go
import "github.com/weiwentao996/go-codec/codec"

b, err := codec.Marshal(v)
err = codec.Unmarshal(b, &v)
```

### 复用 `Codec` 实例

```go
c := codec.New(
    codec.WithByteOrder(codec.LittleEndian),
    codec.WithBitLayout(codec.LSBFirst),
)
b, err := c.Marshal(&v)
err = c.Unmarshal(b, &out)
```

### 共享 Buffer 流式解码

```go
buf := bytes.NewBuffer(payload)
err := codec.Decode(buf, &header)
err = codec.Decode(buf, &body)
```

`Decode` 会按顺序消费 `*bytes.Buffer` 中的字节；若解码失败，buffer 和目标对象可能已被部分消费或填充。

## 配置选项

- `WithByteOrder(BigEndian | LittleEndian)`：多字节数值标量字节序（`int16`/`uint16`/`int32`/`uint32`/`int64`/`uint64`/`float32`/`float64`），默认 `BigEndian`。
- `WithBitLayout(MSBFirst | LSBFirst)`：位域打包顺序，默认 `MSBFirst`。
  - `MSBFirst`：每字节从高位到低位依次填充。
  - `LSBFirst`：每字节从低位到高位依次填充。
- `WithNaNToZero(bool)`：为 `true` 时，解码出的 `NaN` 浮点数会被转为 `0`（便于后续直接 `json.Marshal`），默认 `false`（原样保留 `NaN`）。
- `WithFileReader(func(path string) ([]byte, error))`：编码 `encode:"file"` 字段时调用的文件读取钩子。
- `WithFileWriter(func(typeName string, data []byte) (string, error))`：解码 `decode:"file"` 字段时调用的文件写入钩子。

## 结构体标签

支持的 `encode` / `decode` 标签项：

- `-`：忽略该字段
- `bitCount:N`：按 `N` 位打包/解包无符号整数字段（`1 <= N <= 字段位宽`）
- `subBitCount:N`：按每个元素 `N` 位打包/解包无符号整数数组或切片
- `byteCount:N`：
  - 用于 `string`：固定字节长度（编码右侧补 `\x00`，超出 `N` 字节返回错误；解码将 `\x00` 转空格并裁剪首尾空白）
  - 用于解码 `slice` / `array`：按每元素 `N` 字节从剩余缓冲长度推断切片长度
- `file`：通过 `FileReader` / `FileWriter` 钩子读写文件内容（未配置时分别返回 `ErrFileReaderNotConfigured` / `ErrFileWriterNotConfigured`）

示例：

```go
type Packet struct {
    Flags [8]uint8 `encode:"subBitCount:1" decode:"subBitCount:1"`
    Name  string   `encode:"byteCount:8" decode:"byteCount:8"`
    A     uint8    `encode:"bitCount:3" decode:"bitCount:3"`
    B     uint8    `encode:"bitCount:5" decode:"bitCount:5"`
}
```
