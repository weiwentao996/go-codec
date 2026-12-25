package codec

import (
	"fmt"
	"math"
	"reflect"
)

func Marshal(v interface{}, opts ...Option) ([]byte, error) {
	cfg := defaultConfig()
	if len(opts) > 0 {
		cfg = buildConfig(opts...)
	}
	return marshalAppendWithConfig(nil, v, cfg)
}

// MarshalAppend encodes v and appends the resulting bytes to dst, allowing
// callers to reuse a backing slice to eliminate heap allocations.
func MarshalAppend(dst []byte, v interface{}, opts ...Option) ([]byte, error) {
	cfg := defaultConfig()
	if len(opts) > 0 {
		cfg = buildConfig(opts...)
	}
	return marshalAppendWithConfig(dst, v, cfg)
}

func marshalAppendWithConfig(dst []byte, v interface{}, cfg Config) ([]byte, error) {
	vv, err := unwrapEncodeValue(v)
	if err != nil {
		return nil, err
	}

	w := byteWriter{buf: dst}
	if vv.Kind() == reflect.Struct {
		meta, err := getEncodeTypeMeta(vv.Type())
		if err != nil {
			return nil, err
		}
		if meta.minSize > 0 {
			w.grow(meta.minSize)
		}
		if err := encodeStructWithMeta(&w, vv, meta, cfg); err != nil {
			return nil, err
		}
		if w.buf == nil {
			return []byte{}, nil
		}
		return w.buf, nil
	}

	if err := encodeReflectValue(&w, vv, cfg); err != nil {
		return nil, err
	}
	if w.buf == nil {
		return []byte{}, nil
	}
	return w.buf, nil
}

func encodeReflectValue(w *byteWriter, vv reflect.Value, cfg Config) error {
	vv, err := unwrapEncodeReflectValue(vv)
	if err != nil {
		return err
	}

	if vv.Kind() == reflect.Struct {
		meta, err := getEncodeTypeMeta(vv.Type())
		if err != nil {
			return err
		}
		return encodeStructWithMeta(w, vv, meta, cfg)
	}

	writer := makeBitEncoder(w, cfg.BitLayout)
	if vv.Kind() == reflect.Array || vv.Kind() == reflect.Slice {
		if err := encodeSliceOrArray(&writer, vv, nil, buildCollectionMeta(vv.Type(), nil), cfg); err != nil {
			return err
		}
		writer.flushPending()
		return nil
	}

	if err := encodeValue(w, vv, nil, cfg.ByteOrder); err != nil {
		return err
	}
	writer.flushPending()
	return nil
}

func encodeStructWithMeta(w *byteWriter, vv reflect.Value, meta *encodeTypeMeta, cfg Config) error {
	writer := makeBitEncoder(w, cfg.BitLayout)

	for i := range meta.fields {
		fieldMeta := &meta.fields[i]
		if fieldMeta.op == fieldOpIgnore {
			continue
		}
		if fieldMeta.cond != nil && !fieldMeta.cond.eval(vv) {
			continue
		}

		fieldValue := vv.Field(fieldMeta.index)
		if fieldMeta.needsNilCheck && fieldValue.IsNil() {
			continue
		}

		switch fieldMeta.op {
		case fieldOpFile:
			writer.flushPending()
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			fileBytes, err := readFile(target.String(), cfg)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			w.writeBytes(fileBytes)
		case fieldOpBitCount:
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			if fieldMeta.tags.BitLayout != bitLayoutInherit {
				writer.setLayout(fieldMeta.tags.resolveBitLayout(cfg.BitLayout))
			} else if writer.layout != cfg.BitLayout {
				writer.setLayout(cfg.BitLayout)
			}
			if err := writer.writeValueBits(target, fieldMeta.tags.BitCount); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		case fieldOpRecursive:
			writer.flushPending()
			fieldCfg := cfg
			if fieldMeta.tags.ByteOrder != byteOrderInherit {
				fieldCfg.ByteOrder = fieldMeta.tags.resolveByteOrder(cfg.ByteOrder)
			}
			if fieldMeta.tags.BitLayout != bitLayoutInherit {
				fieldCfg.BitLayout = fieldMeta.tags.resolveBitLayout(cfg.BitLayout)
			}
			if err := encodeReflectValue(w, fieldValue, fieldCfg); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		case fieldOpSliceOrArray:
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			fieldCfg := cfg
			if fieldMeta.tags.ByteOrder != byteOrderInherit {
				fieldCfg.ByteOrder = fieldMeta.tags.resolveByteOrder(cfg.ByteOrder)
			}
			if fieldMeta.tags.BitLayout != bitLayoutInherit {
				fieldCfg.BitLayout = fieldMeta.tags.resolveBitLayout(cfg.BitLayout)
			}
			if fieldMeta.collection.op == collectionOpSubBitCount {
				writer.setLayout(fieldCfg.BitLayout)
			} else {
				writer.flushPending()
			}
			if err := encodeSliceOrArray(&writer, target, &fieldMeta.tags, fieldMeta.collection, fieldCfg); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		default:
			writer.flushPending()
			target, isNil := derefFieldForEncode(fieldValue, fieldMeta.ptrDepth)
			if isNil {
				continue
			}
			mode := cfg.ByteOrder
			if fieldMeta.tags.ByteOrder != byteOrderInherit {
				mode = fieldMeta.tags.resolveByteOrder(mode)
			}
			if err := encodeValue(w, target, &fieldMeta.tags, mode); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		}
	}
	writer.flushPending()
	return nil
}

func encodeSliceOrArray(writer *bitEncoder, fieldValue reflect.Value, tags *fieldTag, collection collectionMeta, cfg Config) error {
	n := fieldValue.Len()
	if n == 0 {
		return nil
	}

	switch collection.op {
	case collectionOpRecursive:
		writer.flushPending()
		for i := 0; i < n; i++ {
			currentValue := fieldValue.Index(i)
			if (currentValue.Kind() == reflect.Ptr || currentValue.Kind() == reflect.Interface) && currentValue.IsNil() {
				continue
			}
			if err := encodeReflectValue(writer.w, currentValue, cfg); err != nil {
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
		writer.flushPending()
		return encodeScalarSliceOrArray(writer.w, fieldValue, collection.elemKind, cfg.ByteOrder)
	}
}

func encodeScalarSliceOrArray(w *byteWriter, v reflect.Value, elemKind reflect.Kind, mode ByteOrderMode) error {
	n := v.Len()

	switch elemKind {
	case reflect.Uint8:
		if v.Kind() == reflect.Slice {
			w.writeBytes(v.Bytes())
			return nil
		}
		if v.CanAddr() {
			w.writeBytes(v.Slice(0, n).Bytes())
			return nil
		}
		w.grow(n)
		for i := 0; i < n; i++ {
			w.writeByte(byte(v.Index(i).Uint()))
		}
		return nil
	case reflect.Int8:
		w.grow(n)
		for i := 0; i < n; i++ {
			w.writeByte(byte(int8(v.Index(i).Int())))
		}
		return nil
	case reflect.Bool:
		w.grow(n)
		for i := 0; i < n; i++ {
			var b byte
			if v.Index(i).Bool() {
				b = 1
			}
			w.writeByte(b)
		}
		return nil
	case reflect.Uint16:
		w.grow(n * 2)
		for i := 0; i < n; i++ {
			w.writeUint16(mode, uint16(v.Index(i).Uint()))
		}
		return nil
	case reflect.Int16:
		w.grow(n * 2)
		for i := 0; i < n; i++ {
			w.writeUint16(mode, uint16(int16(v.Index(i).Int())))
		}
		return nil
	case reflect.Uint32:
		w.grow(n * 4)
		for i := 0; i < n; i++ {
			w.writeUint32(mode, uint32(v.Index(i).Uint()))
		}
		return nil
	case reflect.Int32:
		w.grow(n * 4)
		for i := 0; i < n; i++ {
			w.writeUint32(mode, uint32(int32(v.Index(i).Int())))
		}
		return nil
	case reflect.Float32:
		w.grow(n * 4)
		for i := 0; i < n; i++ {
			w.writeUint32(mode, math.Float32bits(float32(v.Index(i).Float())))
		}
		return nil
	case reflect.Uint64:
		w.grow(n * 8)
		for i := 0; i < n; i++ {
			w.writeUint64(mode, v.Index(i).Uint())
		}
		return nil
	case reflect.Int64:
		w.grow(n * 8)
		for i := 0; i < n; i++ {
			w.writeUint64(mode, uint64(v.Index(i).Int()))
		}
		return nil
	case reflect.Float64:
		w.grow(n * 8)
		for i := 0; i < n; i++ {
			w.writeUint64(mode, math.Float64bits(v.Index(i).Float()))
		}
		return nil
	default:
		for i := 0; i < n; i++ {
			if err := encodeValue(w, v.Index(i), nil, mode); err != nil {
				return err
			}
		}
		return nil
	}
}

func encodeValue(w *byteWriter, v reflect.Value, tags *fieldTag, mode ByteOrderMode) error {
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			w.writeByte(1)
		} else {
			w.writeByte(0)
		}
		return nil
	case reflect.Int8:
		w.writeByte(byte(int8(v.Int())))
		return nil
	case reflect.Uint8:
		w.writeByte(byte(v.Uint()))
		return nil
	case reflect.Int16:
		w.writeUint16(mode, uint16(int16(v.Int())))
		return nil
	case reflect.Uint16:
		w.writeUint16(mode, uint16(v.Uint()))
		return nil
	case reflect.Int32:
		w.writeUint32(mode, uint32(int32(v.Int())))
		return nil
	case reflect.Uint32:
		w.writeUint32(mode, uint32(v.Uint()))
		return nil
	case reflect.Int64:
		w.writeUint64(mode, uint64(v.Int()))
		return nil
	case reflect.Uint64:
		w.writeUint64(mode, v.Uint())
		return nil
	case reflect.Float32:
		w.writeUint32(mode, math.Float32bits(float32(v.Float())))
		return nil
	case reflect.Float64:
		w.writeUint64(mode, math.Float64bits(v.Float()))
		return nil
	case reflect.String:
		byteCount := 0
		if tags != nil {
			byteCount = tags.ByteCount
		}
		return writeFixedString(w, v.String(), byteCount)
	default:
		return fmt.Errorf("unsupported encode kind: %s", v.Kind())
	}
}
