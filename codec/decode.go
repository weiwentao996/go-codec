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
	cfg := defaultConfig()
	if len(opts) > 0 {
		cfg = buildConfig(opts...)
	}
	return unmarshalWithConfig(data, v, cfg)
}

func Decode(buf *bytes.Buffer, v interface{}, opts ...Option) error {
	cfg := defaultConfig()
	if len(opts) > 0 {
		cfg = buildConfig(opts...)
	}
	return decodeBufferWithConfig(buf, v, cfg)
}

func unmarshalWithConfig(data []byte, v interface{}, cfg Config) error {
	r := byteReader{data: data}
	if err := decodeReaderWithConfig(&r, v, cfg); err != nil {
		return err
	}
	if cfg.DisallowTrailingBytes && r.remaining() > 0 {
		return fmt.Errorf("%w: %d byte(s) unread", ErrTrailingBytes, r.remaining())
	}
	return nil
}

func decodeBufferWithConfig(buf *bytes.Buffer, v interface{}, cfg Config) error {
	if buf == nil {
		return errors.New("decode buffer is nil")
	}
	r := byteReader{data: buf.Bytes()}
	err := decodeReaderWithConfig(&r, v, cfg)
	if r.pos > 0 {
		buf.Next(r.pos)
	}
	return err
}

func decodeReaderWithConfig(r *byteReader, v interface{}, cfg Config) error {
	vv, err := unwrapDecodeValue(v)
	if err != nil {
		return err
	}
	if !vv.CanSet() {
		return errors.New("decode target must be a settable pointer")
	}
	return decodeReflectValue(r, vv, cfg)
}

func decodeReflectValue(r *byteReader, vv reflect.Value, cfg Config) error {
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
		return decodeStructWithMeta(r, vv, meta, cfg)
	}

	reader := makeBitDecoder(r, cfg.BitLayout)
	if vv.Kind() == reflect.Array || vv.Kind() == reflect.Slice {
		l, err := calLen(r, vv, nil, int(reader.avail))
		if err != nil {
			return err
		}
		return decodeSliceOrArray(r, &reader, l, vv, nil, buildCollectionMeta(vv.Type(), nil), cfg)
	}

	return decodeValue(r, vv, nil, cfg)
}

func decodeStructWithMeta(r *byteReader, vv reflect.Value, meta *decodeTypeMeta, cfg Config) error {
	reader := makeBitDecoder(r, cfg.BitLayout)

	for i := range meta.fields {
		fieldMeta := &meta.fields[i]
		if fieldMeta.op == fieldOpIgnore {
			continue
		}
		if fieldMeta.cond != nil && !fieldMeta.cond.eval(vv) {
			continue
		}

		fieldValue := vv.Field(fieldMeta.index)
		switch fieldMeta.op {
		case fieldOpFile:
			reader.alignToByte()
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			// Copy remaining bytes before consuming so async FileWriter hooks
			// cannot race with future reuse of the caller's buffer.
			raw := r.peekRemainingCopy()
			filePath, err := writeFile(vv.Type().Name(), raw, cfg)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			target.SetString(filePath)
			r.consumeAll()
		case fieldOpBitCount:
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			if fieldMeta.tags.BitLayout != bitLayoutInherit {
				reader.setLayout(fieldMeta.tags.resolveBitLayout(cfg.BitLayout))
			} else if reader.layout != cfg.BitLayout {
				reader.setLayout(cfg.BitLayout)
			}
			result, err := reader.readBits(fieldMeta.tags.BitCount)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			target.SetUint(result)
		case fieldOpRecursive:
			reader.alignToByte()
			fieldCfg := cfg
			if fieldMeta.tags.ByteOrder != byteOrderInherit {
				fieldCfg.ByteOrder = fieldMeta.tags.resolveByteOrder(cfg.ByteOrder)
			}
			if fieldMeta.tags.BitLayout != bitLayoutInherit {
				fieldCfg.BitLayout = fieldMeta.tags.resolveBitLayout(cfg.BitLayout)
			}
			if err := decodeReflectValue(r, fieldValue, fieldCfg); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		case fieldOpSliceOrArray:
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			fieldCfg := cfg
			if fieldMeta.tags.ByteOrder != byteOrderInherit {
				fieldCfg.ByteOrder = fieldMeta.tags.resolveByteOrder(cfg.ByteOrder)
			}
			if fieldMeta.tags.BitLayout != bitLayoutInherit {
				fieldCfg.BitLayout = fieldMeta.tags.resolveBitLayout(cfg.BitLayout)
			}
			if fieldMeta.collection.op == collectionOpSubBitCount {
				reader.setLayout(fieldCfg.BitLayout)
			} else {
				reader.alignToByte()
			}
			var l int
			if fieldMeta.lenFromIndex >= 0 {
				l, err = resolveSliceLenFromField(r, vv, target, fieldMeta, int(reader.avail))
			} else {
				l, err = calLen(r, target, &fieldMeta.tags, int(reader.avail))
			}
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			if err := decodeSliceOrArray(r, &reader, l, target, &fieldMeta.tags, fieldMeta.collection, fieldCfg); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		default:
			reader.alignToByte()
			target, err := initAndDerefFieldForDecode(fieldValue, fieldMeta.ptrDepth)
			if err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
			fieldCfg := cfg
			if fieldMeta.tags.ByteOrder != byteOrderInherit {
				fieldCfg.ByteOrder = fieldMeta.tags.resolveByteOrder(cfg.ByteOrder)
			}
			if err := decodeValue(r, target, &fieldMeta.tags, fieldCfg); err != nil {
				return wrapFieldError(fieldMeta.name, err)
			}
		}
	}
	return nil
}

func resolveSliceLenFromField(r *byteReader, structVal, sliceVal reflect.Value, fieldMeta *decodeFieldMeta, pendingBits int) (int, error) {
	refVal, isNil := derefFieldForEncode(structVal.Field(fieldMeta.lenFromIndex), fieldMeta.lenFromPtr)
	if isNil {
		return 0, errors.New("lenFrom reference field is nil")
	}

	var n int
	switch refVal.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v := refVal.Int()
		if v < 0 {
			return 0, fmt.Errorf("lenFrom length %d is negative", v)
		}
		if uint64(v) > uint64(math.MaxInt32) {
			return 0, fmt.Errorf("lenFrom length %d exceeds limit", v)
		}
		n = int(v)
	default:
		v := refVal.Uint()
		if v > uint64(math.MaxInt32) {
			return 0, fmt.Errorf("lenFrom length %d exceeds limit", v)
		}
		n = int(v)
	}

	// Guard against oversized allocations from corrupted length fields.
	switch fieldMeta.collection.op {
	case collectionOpSubBitCount:
		maxElems := (pendingBits + r.remaining()*8) / fieldMeta.tags.SubBitCount
		if n > maxElems {
			return 0, io.ErrUnexpectedEOF
		}
	case collectionOpScalar:
		if elemWire := scalarWireSize(fieldMeta.collection.elemKind); elemWire > 0 && n > r.remaining()/elemWire {
			return 0, io.ErrUnexpectedEOF
		}
	}

	if sliceVal.Cap() >= n {
		sliceVal.SetLen(n)
	} else {
		sliceVal.Set(reflect.MakeSlice(sliceVal.Type(), n, n))
	}
	return n, nil
}

func calLen(r *byteReader, fieldValue reflect.Value, tags *fieldTag, pendingBits int) (int, error) {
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
			l = (pendingBits + r.remaining()*8) / tags.SubBitCount
		case tags != nil && tags.ByteCount > 0:
			l = r.remaining() / tags.ByteCount
		default:
			elemType := fieldValue.Type().Elem()
			if elemType.Kind() == reflect.Ptr || elemType.Kind() == reflect.Interface {
				return 0, errors.New("cannot infer slice length for pointer or interface elements without byteCount tag")
			}
			elemSize := int(elemType.Size())
			if elemSize == 0 {
				return 0, errors.New("cannot infer slice length for zero-sized element type")
			}
			l = r.remaining() / elemSize
		}
		fieldValue.Set(reflect.MakeSlice(fieldValue.Type(), l, l))
		return l, nil
	case reflect.Array:
		return fieldValue.Len(), nil
	default:
		return 0, nil
	}
}

func decodeSliceOrArray(r *byteReader, reader *bitDecoder, l int, fieldValue reflect.Value, tags *fieldTag, collection collectionMeta, cfg Config) error {
	if l == 0 {
		return nil
	}

	switch collection.op {
	case collectionOpRecursive:
		reader.alignToByte()
		for j := 0; j < l; j++ {
			if err := decodeReflectValue(r, fieldValue.Index(j), cfg); err != nil {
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
		return decodeScalarSliceOrArray(r, l, fieldValue, collection.elemKind, cfg)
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

func decodeScalarSliceOrArray(r *byteReader, l int, v reflect.Value, elemKind reflect.Kind, cfg Config) error {
	mode := cfg.ByteOrder

	switch elemKind {
	case reflect.Uint8:
		raw, err := r.readExact(l)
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
		raw, err := r.readExact(l)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(int8(raw[j])))
		}
		return nil
	case reflect.Bool:
		raw, err := r.readExact(l)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetBool(raw[j] != 0)
		}
		return nil
	case reflect.Uint16:
		raw, err := r.readExact(l * 2)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(uint64(getUint16(raw[j*2:], mode)))
		}
		return nil
	case reflect.Int16:
		raw, err := r.readExact(l * 2)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(int16(getUint16(raw[j*2:], mode))))
		}
		return nil
	case reflect.Uint32:
		raw, err := r.readExact(l * 4)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(uint64(getUint32(raw[j*4:], mode)))
		}
		return nil
	case reflect.Int32:
		raw, err := r.readExact(l * 4)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(int32(getUint32(raw[j*4:], mode))))
		}
		return nil
	case reflect.Float32:
		raw, err := r.readExact(l * 4)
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
		raw, err := r.readExact(l * 8)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetUint(getUint64(raw[j*8:], mode))
		}
		return nil
	case reflect.Int64:
		raw, err := r.readExact(l * 8)
		if err != nil {
			return err
		}
		for j := 0; j < l; j++ {
			v.Index(j).SetInt(int64(getUint64(raw[j*8:], mode)))
		}
		return nil
	case reflect.Float64:
		raw, err := r.readExact(l * 8)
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
			if err := decodeValue(r, v.Index(j), nil, cfg); err != nil {
				return err
			}
		}
		return nil
	}
}

func decodeValue(r *byteReader, v reflect.Value, tag *fieldTag, cfg Config) error {
	mode := cfg.ByteOrder
	switch v.Kind() {
	case reflect.Bool:
		b, err := r.readByte()
		if err != nil {
			return err
		}
		v.SetBool(b != 0)
	case reflect.Int8:
		b, err := r.readByte()
		if err != nil {
			return err
		}
		v.SetInt(int64(int8(b)))
	case reflect.Uint8:
		b, err := r.readByte()
		if err != nil {
			return err
		}
		v.SetUint(uint64(b))
	case reflect.Int16:
		raw, err := r.readExact(2)
		if err != nil {
			return err
		}
		v.SetInt(int64(int16(getUint16(raw, mode))))
	case reflect.Uint16:
		raw, err := r.readExact(2)
		if err != nil {
			return err
		}
		v.SetUint(uint64(getUint16(raw, mode)))
	case reflect.Int32:
		raw, err := r.readExact(4)
		if err != nil {
			return err
		}
		v.SetInt(int64(int32(getUint32(raw, mode))))
	case reflect.Uint32:
		raw, err := r.readExact(4)
		if err != nil {
			return err
		}
		v.SetUint(uint64(getUint32(raw, mode)))
	case reflect.Int64:
		raw, err := r.readExact(8)
		if err != nil {
			return err
		}
		v.SetInt(int64(getUint64(raw, mode)))
	case reflect.Uint64:
		raw, err := r.readExact(8)
		if err != nil {
			return err
		}
		v.SetUint(getUint64(raw, mode))
	case reflect.Float32:
		raw, err := r.readExact(4)
		if err != nil {
			return err
		}
		f := math.Float32frombits(getUint32(raw, mode))
		if cfg.NaNToZero && math.IsNaN(float64(f)) {
			f = 0
		}
		v.SetFloat(float64(f))
	case reflect.Float64:
		raw, err := r.readExact(8)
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
		raw, err := r.readExact(byteCount)
		if err != nil {
			return err
		}
		v.SetString(decodeFixedString(raw, cfg.CString))
	default:
		return fmt.Errorf("unsupported decode kind: %s", v.Kind())
	}
	return nil
}
