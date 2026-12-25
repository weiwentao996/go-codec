# go-codec

- [English](README.md)

轻量级通用 Go 二进制结构体编解码库。

## 特性

- 基于反射的 `Marshal`、`MarshalAppend`（复用缓冲 0 分配）、`Unmarshal` 及流式 `Decode`
- 可复用的 `Codec` 实例（`codec.New(opts...)`）
- `encode` / `decode` 结构体标签：`-`、`bitCount:N`、`subBitCount:N`、`byteCount:N`、`lenFrom:Field`、`if:Field==Val` / `if:Field!=Val`、`be`/`le`、`msb`/`lsb`、`file`
- 全局与字段级标量字节序（`BigEndian` / `LittleEndian`）及位域方向（`MSBFirst` / `LSBFirst`）
- 定长字符串编解码（支持默认空白裁剪与 `WithCString` C 风格 `\x00` 截断）
- 可选浮点 `NaN` 转 `0`（`WithNaNToZero`）与多余尾字节校验（`WithDisallowTrailingBytes`）
- 带嵌套字段路径的 `FieldError`（保留 `errors.Is` / `errors.As` 错误链）
- 可选 `file` 标签 IO 钩子（`WithFileReader` / `WithFileWriter`）
- 并发安全的结构体元数据缓存

## 快速开始

```go
import "github.com/weiwentao996/go-codec/codec"

b, err := codec.Marshal(&v)
err = codec.Unmarshal(b, &v)
```

### 复用 `Codec` 与零分配 `MarshalAppend`

```go
c := codec.New(
    codec.WithByteOrder(codec.LittleEndian),
    codec.WithBitLayout(codec.LSBFirst),
)

buf := make([]byte, 0, 64)
buf, err := c.MarshalAppend(buf[:0], &v)
err = c.Unmarshal(buf, &out)
```

### 共享 Buffer 流式解码

```go
buf := bytes.NewBuffer(payload)
err := codec.Decode(buf, &header)
err = codec.Decode(buf, &body)
```

`Decode` 会按顺序消费 `*bytes.Buffer` 中的字节；若解码失败，buffer 和目标对象可能已被部分消费或填充。

## 配置选项

- `WithByteOrder(BigEndian | LittleEndian)`：全局标量字节序，默认 `BigEndian`。
- `WithBitLayout(MSBFirst | LSBFirst)`：全局位域打包方向，默认 `MSBFirst`。
- `WithNaNToZero(bool)`：为 `true` 时将解码出的 `NaN` 转为 `0`（默认 `false`）。
- `WithCString(bool)`：为 `true` 时定长字符串解码遇到第一个 `\x00` 即截断（默认 `false`）。
- `WithDisallowTrailingBytes(bool)`：为 `true` 时，若 `Unmarshal` 结束后仍有未读字节则返回 `ErrTrailingBytes`（默认 `false`）。
- `WithFileReader(func(path string) ([]byte, error))`：`encode:"file"` 文件读取钩子。
- `WithFileWriter(func(typeName string, data []byte) (string, error))`：`decode:"file"` 文件写入钩子。

## 结构体标签

支持的 `encode` / `decode` 标签项（支持逗号组合）：

- `-`：忽略该字段
- `bitCount:N`：按 `N` 位打包/解包无符号整数字段（`1 <= N <= 字段位宽`）
- `subBitCount:N`：按每个元素 `N` 位打包/解包无符号整数数组或切片
- `byteCount:N`：
  - 用于 `string`：固定字节宽度（编码右侧补 `\x00`，超出 `N` 字节返回错误）
  - 用于解码 `slice` / `array`：按每元素 `N` 字节从剩余缓冲推断切片长度
- `lenFrom:Field`：（仅解码切片）从同一结构体中前置的已导出整数字段读取切片元素个数
- `if:Field==Val` / `if:Field!=Val`：仅当前置已导出整数或布尔字段满足条件时编解码该字段（支持嵌套路径如 `Header.Mode==1`），不满足则跳过
- `be` / `le`：字段级大端/小端字节序覆盖
- `msb` / `lsb`：字段级高位优先/低位优先位域方向覆盖
- `file`：通过 `FileReader` / `FileWriter` 钩子读写文件内容

示例：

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
