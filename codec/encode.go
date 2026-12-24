package codec

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
)

func Marshal(v interface{}, opts ...Option) ([]byte, error) {
	cfg := defaultConfig()
	if len(opts) > 0 {
		cfg = buildConfig(opts...)
	}
	return marshalWithConfig(v, cfg)
}

func marshalWithConfig(v interface{}, cfg Config) ([]byte, error) {
	vv, err := unwrapEncodeValue(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if vv.Kind() == reflect.Struct {
		meta, err := getEncodeTypeMeta(vv.Type())
		if err != nil {
			return nil, err
		}
		if meta.minSize > 0 {
			buf.Grow(meta.minSize)
		}
		if err := encodeStructWithMeta(&buf, vv, meta, cfg); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	if err := encodeReflectValue(&buf, vv, cfg); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeReflectValue(buf *bytes.Buffer, vv reflect.Value, cfg Config) error {
	vv, err := unwrapEncodeReflectValue(vv)
	if err != nil {
		return err
	}

	if vv.Kind() == reflect.Struct {
		meta, err := getEncodeTypeMeta(vv.Type())
		if err != nil {
			return err
		}
		return encodeStructWithMeta(buf, vv, meta, cfg)
	}

	writer := makeBitEncoder(buf, cfg.BitLayout)
	if vv.Kind() == reflect.Array || vv.Kind() == reflect.Slice {
		if err := encodeSliceOrArray(&writer, vv, nil, buildCollectionMeta(vv.Type(), nil), cfg); err != nil {
			return err
		}
		return writer.flushPending()
	}

	if err := encodeValue(buf, vv, nil, cfg); err != nil {
		return err
	}
	return writer.flushPending()
}

func encodeStructWithMeta(buf *bytes.Buffer, vv reflect.Value, meta *encodeTypeMeta, cfg Config) error {
	writer := makeBitEncoder(buf, cfg.BitLayout)

	for i := range meta.fields {
		fieldMeta := &meta.fields[i]
		if fieldMeta.op == fieldOpIgnore {
			continue
		}

		fieldValue := vv.Field(fieldMeta.index)
		if fieldMeta.needsNilCheck && fieldValue.IsNil() {
			continue
		}

		switch fieldMeta.op {
		case fieldOpFile:
			if err := writer.flushPending(); err != nil {
				return err
			}
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			fileBytes, err := readFile(target.String(), cfg)
			if err != nil {
				return err
			}
			if _, err := buf.Write(fileBytes); err != nil {
				return err
			}
		case fieldOpBitCount:
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			if err := writer.writeValueBits(target, fieldMeta.tags.BitCount); err != nil {
				return err
			}
		case fieldOpRecursive:
			if err := writer.flushPending(); err != nil {
				return err
			}
			if err := encodeReflectValue(buf, fieldValue, cfg); err != nil {
				return err
			}
		case fieldOpSliceOrArray:
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			if fieldMeta.collection.op != collectionOpSubBitCount {
				if err := writer.flushPending(); err != nil {
					return err
				}
			}
			if err := encodeSliceOrArray(&writer, target, &fieldMeta.tags, fieldMeta.collection, cfg); err != nil {
				return err
			}
		default:
			if err := writer.flushPending(); err != nil {
				return err
			}
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			if err := encodeValue(buf, target, &fieldMeta.tags, cfg); err != nil {
				return err
			}
		}
	}
	return writer.flushPending()
}

func encodeSliceOrArray(writer *bitEncoder, fieldValue reflect.Value, tags *fieldTag, collection collectionMeta, cfg Config) error {
	n := fieldValue.Len()
	if n == 0 {
		return nil
	}

	switch collection.op {
	case collectionOpRecursive:
		if err := writer.flushPending(); err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			currentValue := fieldValue.Index(i)
			if (currentValue.Kind() == reflect.Ptr || currentValue.Kind() == reflect.Interface) && currentValue.IsNil() {
				continue
			}
			if err := encodeReflectValue(writer.buf, currentValue, cfg); err != nil {
				return err
			}
		}
		return nil
	case collectionOpSubBitCount:
		bitCount := tags.SubBitCount
		for i := 0; i < n; i++ {
			if err := writer.writeValueBits(fieldValue.Index(i), bitCount); err != nil {
				return err
			}
		}
		return nil
	default:
		if err := writer.flushPending(); err != nil {
			return err
		}
		return encodeScalarSliceOrArray(writer.buf, fieldValue, collection.elemKind, cfg)
	}
}

func putUint16(dst []byte, mode ByteOrderMode, v uint16) {
	if mode == LittleEndian {
		binary.LittleEndian.PutUint16(dst, v)
		return
	}
	binary.BigEndian.PutUint16(dst, v)
}

func putUint32(dst []byte, mode ByteOrderMode, v uint32) {
	if mode == LittleEndian {
		binary.LittleEndian.PutUint32(dst, v)
		return
	}
	binary.BigEndian.PutUint32(dst, v)
}

func putUint64(dst []byte, mode ByteOrderMode, v uint64) {
	if mode == LittleEndian {
		binary.LittleEndian.PutUint64(dst, v)
		return
	}
	binary.BigEndian.PutUint64(dst, v)
}

func encodeScalarSliceOrArray(buf *bytes.Buffer, v reflect.Value, elemKind reflect.Kind, cfg Config) error {
	n := v.Len()
	mode := cfg.ByteOrder
	var scratch [8]byte

	switch elemKind {
	case reflect.Uint8:
		if v.Kind() == reflect.Slice {
			_, err := buf.Write(v.Bytes())
			return err
		}
		if v.CanAddr() {
			_, err := buf.Write(v.Slice(0, n).Bytes())
			return err
		}
		buf.Grow(n)
		for i := 0; i < n; i++ {
			if err := buf.WriteByte(byte(v.Index(i).Uint())); err != nil {
				return err
			}
		}
		return nil
	case reflect.Int8:
		buf.Grow(n)
		for i := 0; i < n; i++ {
			if err := buf.WriteByte(byte(int8(v.Index(i).Int()))); err != nil {
				return err
			}
		}
		return nil
	case reflect.Bool:
		buf.Grow(n)
		for i := 0; i < n; i++ {
			var b byte
			if v.Index(i).Bool() {
				b = 1
			}
			if err := buf.WriteByte(b); err != nil {
				return err
			}
		}
		return nil
	case reflect.Uint16:
		buf.Grow(n * 2)
		for i := 0; i < n; i++ {
			putUint16(scratch[:2], mode, uint16(v.Index(i).Uint()))
			if _, err := buf.Write(scratch[:2]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Int16:
		buf.Grow(n * 2)
		for i := 0; i < n; i++ {
			putUint16(scratch[:2], mode, uint16(int16(v.Index(i).Int())))
			if _, err := buf.Write(scratch[:2]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Uint32:
		buf.Grow(n * 4)
		for i := 0; i < n; i++ {
			putUint32(scratch[:4], mode, uint32(v.Index(i).Uint()))
			if _, err := buf.Write(scratch[:4]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Int32:
		buf.Grow(n * 4)
		for i := 0; i < n; i++ {
			putUint32(scratch[:4], mode, uint32(int32(v.Index(i).Int())))
			if _, err := buf.Write(scratch[:4]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Float32:
		buf.Grow(n * 4)
		for i := 0; i < n; i++ {
			putUint32(scratch[:4], mode, math.Float32bits(float32(v.Index(i).Float())))
			if _, err := buf.Write(scratch[:4]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Uint64:
		buf.Grow(n * 8)
		for i := 0; i < n; i++ {
			putUint64(scratch[:8], mode, v.Index(i).Uint())
			if _, err := buf.Write(scratch[:8]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Int64:
		buf.Grow(n * 8)
		for i := 0; i < n; i++ {
			putUint64(scratch[:8], mode, uint64(v.Index(i).Int()))
			if _, err := buf.Write(scratch[:8]); err != nil {
				return err
			}
		}
		return nil
	case reflect.Float64:
		buf.Grow(n * 8)
		for i := 0; i < n; i++ {
			putUint64(scratch[:8], mode, math.Float64bits(v.Index(i).Float()))
			if _, err := buf.Write(scratch[:8]); err != nil {
				return err
			}
		}
		return nil
	default:
		for i := 0; i < n; i++ {
			if err := encodeValue(buf, v.Index(i), nil, cfg); err != nil {
				return err
			}
		}
		return nil
	}
}

func encodeValue(buf *bytes.Buffer, v reflect.Value, tags *fieldTag, cfg Config) error {
	mode := cfg.ByteOrder
	var scratch [8]byte
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			return buf.WriteByte(1)
		}
		return buf.WriteByte(0)
	case reflect.Int8:
		return buf.WriteByte(byte(int8(v.Int())))
	case reflect.Uint8:
		return buf.WriteByte(byte(v.Uint()))
	case reflect.Int16:
		putUint16(scratch[:2], mode, uint16(int16(v.Int())))
		_, err := buf.Write(scratch[:2])
		return err
	case reflect.Uint16:
		putUint16(scratch[:2], mode, uint16(v.Uint()))
		_, err := buf.Write(scratch[:2])
		return err
	case reflect.Int32:
		putUint32(scratch[:4], mode, uint32(int32(v.Int())))
		_, err := buf.Write(scratch[:4])
		return err
	case reflect.Uint32:
		putUint32(scratch[:4], mode, uint32(v.Uint()))
		_, err := buf.Write(scratch[:4])
		return err
	case reflect.Int64:
		putUint64(scratch[:8], mode, uint64(v.Int()))
		_, err := buf.Write(scratch[:8])
		return err
	case reflect.Uint64:
		putUint64(scratch[:8], mode, v.Uint())
		_, err := buf.Write(scratch[:8])
		return err
	case reflect.Float32:
		putUint32(scratch[:4], mode, math.Float32bits(float32(v.Float())))
		_, err := buf.Write(scratch[:4])
		return err
	case reflect.Float64:
		putUint64(scratch[:8], mode, math.Float64bits(v.Float()))
		_, err := buf.Write(scratch[:8])
		return err
	case reflect.String:
		byteCount := 0
		if tags != nil {
			byteCount = tags.ByteCount
		}
		return writeFixedString(buf, v.String(), byteCount)
	default:
		return fmt.Errorf("unsupported encode kind: %s", v.Kind())
	}
}
