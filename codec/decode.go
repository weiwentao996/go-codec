package codec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
)

func Unmarshal(data []byte, v interface{}, opts ...Option) error {
	return Decode(bytes.NewBuffer(data), v, opts...)
}

func Decode(buf *bytes.Buffer, v interface{}, opts ...Option) error {
	cfg := defaultConfig()
	if len(opts) > 0 {
		cfg = buildConfig(opts...)
	}
	return decodeWithConfig(buf, v, cfg)
}

func decodeWithConfig(buf *bytes.Buffer, v interface{}, cfg Config) error {
	if buf == nil {
		return errors.New("decode buffer is nil")
	}
	vv, err := unwrapDecodeValue(v)
	if err != nil {
		return err
	}
	if !vv.CanSet() {
		return errors.New("decode target must be a settable pointer")
	}
	return decodeReflectValue(buf, vv, cfg)
}

func decodeReflectValue(buf *bytes.Buffer, vv reflect.Value, cfg Config) error {
	vv, err := unwrapDecodeReflectValue(vv)
	if err != nil {
		return err
	}
	if !vv.CanSet() {
		return errors.New("decode target must be a settable pointer")
	}

	if vv.Kind() == reflect.Struct {
		meta, err := getDecodeTypeMeta(vv.Type())
		if err != nil {
			return err
		}
		return decodeStructWithMeta(buf, vv, meta, cfg)
	}

	reader := makeBitDecoder(buf, cfg.BitLayout)
	if vv.Kind() == reflect.Array || vv.Kind() == reflect.Slice {
		l, err := calLen(buf, vv, nil, int(reader.avail))
		if err != nil {
			return err
		}
		return decodeSliceOrArray(buf, &reader, l, vv, nil, buildCollectionMeta(vv.Type(), nil), cfg)
	}

	return decodeValue(buf, vv, nil, cfg)
}

func decodeStructWithMeta(buf *bytes.Buffer, vv reflect.Value, meta *decodeTypeMeta, cfg Config) error {
	reader := makeBitDecoder(buf, cfg.BitLayout)

	for i := range meta.fields {
		fieldMeta := &meta.fields[i]
		if fieldMeta.op == fieldOpIgnore {
			continue
		}

		fieldValue := vv.Field(fieldMeta.index)
		switch fieldMeta.op {
		case fieldOpFile:
			reader.alignToByte()
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return err
			}
			// Copy remaining bytes before resetting buf so async FileWriter hooks
			// cannot race with future reuse of buf.
			raw := append([]byte(nil), buf.Bytes()...)
			filePath, err := writeFile(vv.Type().Name(), raw, cfg)
			if err != nil {
				return err
			}
			target.SetString(filePath)
			buf.Reset()
		case fieldOpBitCount:
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return err
			}
			result, err := reader.readBits(fieldMeta.tags.BitCount)
			if err != nil {
				return err
			}
			target.SetUint(result)
		case fieldOpRecursive:
			reader.alignToByte()
			if err := decodeReflectValue(buf, fieldValue, cfg); err != nil {
				return err
			}
		case fieldOpSliceOrArray:
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return err
			}
			if fieldMeta.collection.op != collectionOpSubBitCount {
				reader.alignToByte()
			}
			l, err := calLen(buf, target, &fieldMeta.tags, int(reader.avail))
			if err != nil {
				return err
			}
			if err := decodeSliceOrArray(buf, &reader, l, target, &fieldMeta.tags, fieldMeta.collection, cfg); err != nil {
				return err
			}
		default:
			reader.alignToByte()
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return err
			}
			if err := decodeValue(buf, target, &fieldMeta.tags, cfg); err != nil {
				return err
			}
		}
	}
	return nil
}

func calLen(buf *bytes.Buffer, fieldValue reflect.Value, tags *fieldTag, pendingBits int) (int, error) {
	switch fieldValue.Kind() {
	case reflect.Slice:
		if fieldValue.Len() > 0 {
			return fieldValue.Len(), nil
		}
		if fieldValue.Cap() > 0 {
			l := fieldValue.Cap()
			fieldValue.SetLen(l)
			return l, nil
		}
		var l int
		switch {
		case tags != nil && tags.SubBitCount > 0:
			l = (pendingBits + buf.Len()*8) / tags.SubBitCount
		case tags != nil && tags.ByteCount > 0:
			l = buf.Len() / tags.ByteCount
		default:
			elemType := fieldValue.Type().Elem()
			if elemType.Kind() == reflect.Ptr || elemType.Kind() == reflect.Interface {
				return 0, errors.New("cannot infer slice length for pointer or interface elements without byteCount tag")
			}
			elemSize := int(elemType.Size())
			if elemSize == 0 {
				return 0, errors.New("cannot infer slice length for zero-sized element type")
			}
			l = buf.Len() / elemSize
		}
		fieldValue.Set(reflect.MakeSlice(fieldValue.Type(), l, l))
		return l, nil
	case reflect.Array:
		return fieldValue.Len(), nil
	default:
		return 0, nil
	}
}

func decodeSliceOrArray(buf *bytes.Buffer, reader *bitDecoder, l int, fieldValue reflect.Value, tags *fieldTag, collection collectionMeta, cfg Config) error {
	if l == 0 {
		return nil
	}

	switch collection.op {
	case collectionOpRecursive:
		reader.alignToByte()
		for j := 0; j < l; j++ {
			if err := decodeReflectValue(buf, fieldValue.Index(j), cfg); err != nil {
				return err
			}
		}
		return nil
	case collectionOpSubBitCount:
		bitCount := tags.SubBitCount
		for j := 0; j < l; j++ {
			result, err := reader.readBits(bitCount)
			if err != nil {
				return err
			}
			fieldValue.Index(j).SetUint(result)
		}
		return nil
	default:
		reader.alignToByte()
		return decodeScalarSliceOrArray(buf, l, fieldValue, collection.elemKind, cfg)
	}
}

func getUint16(src []byte, mode ByteOrderMode) uint16 {
	if mode == LittleEndian {
		return binary.LittleEndian.Uint16(src)
	}
	return binary.BigEndian.Uint16(src)
}

func getUint32(src []byte, mode ByteOrderMode) uint32 {
	if mode == LittleEndian {
		return binary.LittleEndian.Uint32(src)
	}
	return binary.BigEndian.Uint32(src)
}

func getUint64(src []byte, mode ByteOrderMode) uint64 {
	if mode == LittleEndian {
		return binary.LittleEndian.Uint64(src)
	}
	return binary.BigEndian.Uint64(src)
}

func decodeScalarSliceOrArray(buf *bytes.Buffer, l int, v reflect.Value, elemKind reflect.Kind, cfg Config) error {
	mode := cfg.ByteOrder

	switch elemKind {
	case reflect.Uint8:
		raw, err := readExactBytes(buf, l)
		if err != nil {
			return err
		}
		if v.Kind() == reflect.Slice {
			copy(v.Bytes(), raw)
			return nil
		}
		if v.CanAddr() {
			copy(v.Slice(0, l).Bytes(), raw)
			return nil
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(uint64(raw[j]))
		}
		return nil
	case reflect.Int8:
		raw, err := readExactBytes(buf, l)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(int8(raw[j])))
		}
		return nil
	case reflect.Bool:
		raw, err := readExactBytes(buf, l)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetBool(raw[j] != 0)
		}
		return nil
	case reflect.Uint16:
		raw, err := readExactBytes(buf, l*2)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(uint64(getUint16(raw[j*2:], mode)))
		}
		return nil
	case reflect.Int16:
		raw, err := readExactBytes(buf, l*2)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(int16(getUint16(raw[j*2:], mode))))
		}
		return nil
	case reflect.Uint32:
		raw, err := readExactBytes(buf, l*4)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(uint64(getUint32(raw[j*4:], mode)))
		}
		return nil
	case reflect.Int32:
		raw, err := readExactBytes(buf, l*4)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(int32(getUint32(raw[j*4:], mode))))
		}
		return nil
	case reflect.Float32:
		raw, err := readExactBytes(buf, l*4)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			f := math.Float32frombits(getUint32(raw[j*4:], mode))
			if cfg.NaNToZero && math.IsNaN(float64(f)) {
				f = 0
			}
			v.Index(j).SetFloat(float64(f))
		}
		return nil
	case reflect.Uint64:
		raw, err := readExactBytes(buf, l*8)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(getUint64(raw[j*8:], mode))
		}
		return nil
	case reflect.Int64:
		raw, err := readExactBytes(buf, l*8)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(getUint64(raw[j*8:], mode)))
		}
		return nil
	case reflect.Float64:
		raw, err := readExactBytes(buf, l*8)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			f := math.Float64frombits(getUint64(raw[j*8:], mode))
			if cfg.NaNToZero && math.IsNaN(f) {
				f = 0
			}
			v.Index(j).SetFloat(f)
		}
		return nil
	default:
		for j := 0; j < l; j++ {
			if err := decodeValue(buf, v.Index(j), nil, cfg); err != nil {
				return err
			}
		}
		return nil
	}
}

func decodeValue(buf *bytes.Buffer, v reflect.Value, tag *fieldTag, cfg Config) error {
	mode := cfg.ByteOrder
	switch v.Kind() {
	case reflect.Bool:
		b, err := buf.ReadByte()
		if err != nil {
			return err
		}
		v.SetBool(b != 0)
	case reflect.Int8:
		b, err := buf.ReadByte()
		if err != nil {
			return err
		}
		v.SetInt(int64(int8(b)))
	case reflect.Uint8:
		b, err := buf.ReadByte()
		if err != nil {
			return err
		}
		v.SetUint(uint64(b))
	case reflect.Int16:
		raw, err := readExactBytes(buf, 2)
		if err != nil {
			return err
		}
		v.SetInt(int64(int16(getUint16(raw, mode))))
	case reflect.Uint16:
		raw, err := readExactBytes(buf, 2)
		if err != nil {
			return err
		}
		v.SetUint(uint64(getUint16(raw, mode)))
	case reflect.Int32:
		raw, err := readExactBytes(buf, 4)
		if err != nil {
			return err
		}
		v.SetInt(int64(int32(getUint32(raw, mode))))
	case reflect.Uint32:
		raw, err := readExactBytes(buf, 4)
		if err != nil {
			return err
		}
		v.SetUint(uint64(getUint32(raw, mode)))
	case reflect.Int64:
		raw, err := readExactBytes(buf, 8)
		if err != nil {
			return err
		}
		v.SetInt(int64(getUint64(raw, mode)))
	case reflect.Uint64:
		raw, err := readExactBytes(buf, 8)
		if err != nil {
			return err
		}
		v.SetUint(getUint64(raw, mode))
	case reflect.Float32:
		raw, err := readExactBytes(buf, 4)
		if err != nil {
			return err
		}
		f := math.Float32frombits(getUint32(raw, mode))
		if cfg.NaNToZero && math.IsNaN(float64(f)) {
			f = 0
		}
		v.SetFloat(float64(f))
	case reflect.Float64:
		raw, err := readExactBytes(buf, 8)
		if err != nil {
			return err
		}
		f := math.Float64frombits(getUint64(raw, mode))
		if cfg.NaNToZero && math.IsNaN(f) {
			f = 0
		}
		v.SetFloat(f)
	case reflect.String:
		byteCount := 0
		if tag != nil {
			byteCount = tag.ByteCount
		}
		raw, err := readExactBytes(buf, byteCount)
		if err != nil {
			return err
		}
		v.SetString(decodeFixedString(raw))
	default:
		return fmt.Errorf("unsupported decode kind: %s", v.Kind())
	}
	return nil
}

func readExactBytes(buf *bytes.Buffer, n int) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	if buf.Len() == 0 {
		return nil, io.EOF
	}
	if buf.Len() < n {
		return nil, io.ErrUnexpectedEOF
	}
	return buf.Next(n), nil
}
