package codec

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
)

type fieldOp int

type collectionOp int

const (
	fieldOpIgnore fieldOp = iota
	fieldOpFile
	fieldOpBitCount
	fieldOpRecursive
	fieldOpSliceOrArray
	fieldOpScalar
)

const (
	collectionOpNone collectionOp = iota
	collectionOpRecursive
	collectionOpSubBitCount
	collectionOpScalar
)

type collectionMeta struct {
	op       collectionOp
	elemKind reflect.Kind
}

type encodeTypeMeta struct {
	typ     reflect.Type
	fields  []encodeFieldMeta
	minSize int
}

type decodeTypeMeta struct {
	typ    reflect.Type
	fields []decodeFieldMeta
}

type encodeFieldMeta struct {
	index         int
	name          string
	tags          fieldTag
	op            fieldOp
	needsNilCheck bool
	ptrDepth      int
	collection    collectionMeta
}

type decodeFieldMeta struct {
	index        int
	name         string
	tags         fieldTag
	op           fieldOp
	ptrDepth     int
	lenFromIndex int // -1 when unused
	lenFromPtr   int // pointer depth of lenFrom field
	collection   collectionMeta
}

var encodeTypeMetaCache sync.Map
var decodeTypeMetaCache sync.Map

func normalizeMetaType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}

func getEncodeTypeMeta(t reflect.Type) (*encodeTypeMeta, error) {
	t = normalizeMetaType(t)
	if cached, ok := encodeTypeMetaCache.Load(t); ok {
		return cached.(*encodeTypeMeta), nil
	}

	meta, err := buildEncodeTypeMeta(t)
	if err != nil {
		return nil, err
	}
	actual, _ := encodeTypeMetaCache.LoadOrStore(t, meta)
	return actual.(*encodeTypeMeta), nil
}

func getDecodeTypeMeta(t reflect.Type) (*decodeTypeMeta, error) {
	t = normalizeMetaType(t)
	if cached, ok := decodeTypeMetaCache.Load(t); ok {
		return cached.(*decodeTypeMeta), nil
	}

	meta, err := buildDecodeTypeMeta(t)
	if err != nil {
		return nil, err
	}
	actual, _ := decodeTypeMetaCache.LoadOrStore(t, meta)
	return actual.(*decodeTypeMeta), nil
}

func buildEncodeTypeMeta(t reflect.Type) (*encodeTypeMeta, error) {
	if t == nil || t.Kind() != reflect.Struct {
		return nil, errors.New("encode metadata requires struct type")
	}

	fields := make([]encodeFieldMeta, 0, t.NumField())
	minSize := 0
	pendingBits := 0
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if sf.PkgPath != "" {
			continue
		}
		fieldMeta, err := buildEncodeFieldMeta(sf, i)
		if err != nil {
			return nil, err
		}
		fields = append(fields, fieldMeta)
		minSize, pendingBits = accumulateMinEncodeSize(minSize, pendingBits, sf.Type, &fieldMeta)
	}
	if pendingBits > 0 {
		minSize += (pendingBits + 7) / 8
	}
	return &encodeTypeMeta{typ: t, fields: fields, minSize: minSize}, nil
}

func buildDecodeTypeMeta(t reflect.Type) (*decodeTypeMeta, error) {
	if t == nil || t.Kind() != reflect.Struct {
		return nil, errors.New("decode metadata requires struct type")
	}

	fields := make([]decodeFieldMeta, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if sf.PkgPath != "" {
			continue
		}
		fieldMeta, err := buildDecodeFieldMeta(t, sf, i)
		if err != nil {
			return nil, err
		}
		fields = append(fields, fieldMeta)
	}
	return &decodeTypeMeta{typ: t, fields: fields}, nil
}

func buildEncodeFieldMeta(field reflect.StructField, index int) (encodeFieldMeta, error) {
	tags, err := parseEncodeTag(field.Tag)
	if err != nil {
		return encodeFieldMeta{}, err
	}
	if tags.Ignore {
		return encodeFieldMeta{index: index, name: field.Name, tags: *tags, op: fieldOpIgnore}, nil
	}
	if err := validateEncodeFieldTag(tags, field.Type); err != nil {
		return encodeFieldMeta{}, err
	}

	baseType, ptrDepth := unwrapPointerType(field.Type)
	return encodeFieldMeta{
		index:         index,
		name:          field.Name,
		tags:          *tags,
		op:            classifyFieldOp(field.Type.Kind(), baseType.Kind(), tags),
		needsNilCheck: needsEncodeNilCheck(field.Type.Kind()),
		ptrDepth:      ptrDepth,
		collection:    buildCollectionMeta(baseType, tags),
	}, nil
}

func buildDecodeFieldMeta(structType reflect.Type, field reflect.StructField, index int) (decodeFieldMeta, error) {
	tags, err := parseDecodeTag(field.Tag)
	if err != nil {
		return decodeFieldMeta{}, err
	}
	if tags.Ignore {
		return decodeFieldMeta{index: index, name: field.Name, tags: *tags, op: fieldOpIgnore, lenFromIndex: -1}, nil
	}
	if err := validateDecodeFieldTag(tags, field.Type); err != nil {
		return decodeFieldMeta{}, err
	}

	lenFromIndex := -1
	lenFromPtr := 0
	if tags.LenFrom != "" {
		var err error
		lenFromIndex, lenFromPtr, err = resolveLenFromField(structType, index, tags.LenFrom)
		if err != nil {
			return decodeFieldMeta{}, err
		}
	}

	baseType, ptrDepth := unwrapPointerType(field.Type)
	return decodeFieldMeta{
		index:        index,
		name:         field.Name,
		tags:         *tags,
		op:           classifyFieldOp(field.Type.Kind(), baseType.Kind(), tags),
		ptrDepth:     ptrDepth,
		lenFromIndex: lenFromIndex,
		lenFromPtr:   lenFromPtr,
		collection:   buildCollectionMeta(baseType, tags),
	}, nil
}

func resolveLenFromField(structType reflect.Type, currentIndex int, refName string) (int, int, error) {
	for i := 0; i < currentIndex; i++ {
		sf := structType.Field(i)
		if sf.PkgPath != "" || sf.Name != refName {
			continue
		}
		baseType, ptrDepth := unwrapPointerType(sf.Type)
		if !isIntegerKind(baseType.Kind()) {
			return -1, 0, fmt.Errorf("lenFrom field %q must be integer, got %s", refName, sf.Type.Kind())
		}
		return i, ptrDepth, nil
	}
	return -1, 0, fmt.Errorf("lenFrom field %q must reference a preceding exported field", refName)
}

func classifyFieldOp(fieldKind, baseKind reflect.Kind, tags *fieldTag) fieldOp {
	switch {
	case tags.Ignore:
		return fieldOpIgnore
	case tags.File:
		return fieldOpFile
	case tags.BitCount != 0:
		return fieldOpBitCount
	case tags.SubBitCount != 0:
		return fieldOpSliceOrArray
	case tags.ByteCount != 0 && baseKind == reflect.String:
		return fieldOpScalar
	case baseKind == reflect.Array || baseKind == reflect.Slice:
		return fieldOpSliceOrArray
	case fieldKind == reflect.Struct || fieldKind == reflect.Ptr || fieldKind == reflect.Interface:
		return fieldOpRecursive
	default:
		return fieldOpScalar
	}
}

func buildCollectionMeta(fieldType reflect.Type, tags *fieldTag) collectionMeta {
	if fieldType.Kind() != reflect.Array && fieldType.Kind() != reflect.Slice {
		return collectionMeta{}
	}

	elemKind := fieldType.Elem().Kind()
	switch {
	case elemKind == reflect.Ptr || elemKind == reflect.Interface || elemKind == reflect.Struct || elemKind == reflect.Array || elemKind == reflect.Slice:
		return collectionMeta{op: collectionOpRecursive, elemKind: elemKind}
	case tags != nil && tags.SubBitCount != 0:
		return collectionMeta{op: collectionOpSubBitCount, elemKind: elemKind}
	default:
		return collectionMeta{op: collectionOpScalar, elemKind: elemKind}
	}
}

func needsEncodeNilCheck(kind reflect.Kind) bool {
	switch kind {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Ptr, reflect.UnsafePointer, reflect.Interface, reflect.Slice:
		return true
	default:
		return false
	}
}

func scalarWireSize(kind reflect.Kind) int {
	switch kind {
	case reflect.Bool, reflect.Int8, reflect.Uint8:
		return 1
	case reflect.Int16, reflect.Uint16:
		return 2
	case reflect.Int32, reflect.Uint32, reflect.Float32:
		return 4
	case reflect.Int64, reflect.Uint64, reflect.Float64:
		return 8
	default:
		return 0
	}
}

func accumulateMinEncodeSize(minSize, pendingBits int, fieldType reflect.Type, meta *encodeFieldMeta) (int, int) {
	if meta.op == fieldOpIgnore || meta.needsNilCheck {
		return minSize, pendingBits
	}
	switch meta.op {
	case fieldOpBitCount:
		pendingBits += meta.tags.BitCount
		return minSize, pendingBits
	case fieldOpSliceOrArray:
		if fieldType.Kind() == reflect.Array {
			if meta.collection.op == collectionOpSubBitCount {
				pendingBits += fieldType.Len() * meta.tags.SubBitCount
				return minSize, pendingBits
			}
			if pendingBits > 0 {
				minSize += (pendingBits + 7) / 8
				pendingBits = 0
			}
			if meta.collection.op == collectionOpScalar {
				minSize += fieldType.Len() * scalarWireSize(meta.collection.elemKind)
			}
		} else if pendingBits > 0 && meta.collection.op != collectionOpSubBitCount {
			minSize += (pendingBits + 7) / 8
			pendingBits = 0
		}
		return minSize, pendingBits
	default:
		if pendingBits > 0 {
			minSize += (pendingBits + 7) / 8
			pendingBits = 0
		}
		if meta.op == fieldOpScalar {
			if fieldType.Kind() == reflect.String {
				minSize += meta.tags.ByteCount
			} else {
				minSize += scalarWireSize(fieldType.Kind())
			}
		} else if meta.op == fieldOpRecursive && fieldType.Kind() == reflect.Struct {
			if nested, err := getEncodeTypeMeta(fieldType); err == nil {
				minSize += nested.minSize
			}
		}
		return minSize, pendingBits
	}
}
