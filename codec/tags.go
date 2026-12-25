package codec

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

type byteOrderOverride uint8

const (
	byteOrderInherit byteOrderOverride = iota
	byteOrderBig
	byteOrderLittle
)

type bitLayoutOverride uint8

const (
	bitLayoutInherit bitLayoutOverride = iota
	bitLayoutMSB
	bitLayoutLSB
)

type fieldTag struct {
	Ignore      bool
	BitCount    int
	SubBitCount int
	ByteCount   int
	File        bool
	ByteOrder   byteOrderOverride
	BitLayout   bitLayoutOverride
	LenFrom     string
	IfExpr      string
}

func (t fieldTag) resolveByteOrder(base ByteOrderMode) ByteOrderMode {
	switch t.ByteOrder {
	case byteOrderBig:
		return BigEndian
	case byteOrderLittle:
		return LittleEndian
	default:
		return base
	}
}

func (t fieldTag) resolveBitLayout(base BitLayoutMode) BitLayoutMode {
	switch t.BitLayout {
	case bitLayoutMSB:
		return MSBFirst
	case bitLayoutLSB:
		return LSBFirst
	default:
		return base
	}
}

func parseEncodeTag(tag reflect.StructTag) (*fieldTag, error) {
	return parseTag(tag, "encode")
}

func parseDecodeTag(tag reflect.StructTag) (*fieldTag, error) {
	return parseTag(tag, "decode")
}

func parseTag(tag reflect.StructTag, tagName string) (*fieldTag, error) {
	raw := tag.Get(tagName)
	if raw == "" {
		return &fieldTag{}, nil
	}

	result := fieldTag{}
	for _, item := range strings.Split(raw, ",") {
		value := strings.TrimSpace(item)
		if value == "" {
			continue
		}
		switch {
		case value == "-":
			result.Ignore = true
		case value == "file":
			result.File = true
		case value == "be":
			if result.ByteOrder == byteOrderLittle {
				return nil, errors.New("conflicting byte order tags on field")
			}
			result.ByteOrder = byteOrderBig
		case value == "le":
			if result.ByteOrder == byteOrderBig {
				return nil, errors.New("conflicting byte order tags on field")
			}
			result.ByteOrder = byteOrderLittle
		case value == "msb":
			if result.BitLayout == bitLayoutLSB {
				return nil, errors.New("conflicting bit layout tags on field")
			}
			result.BitLayout = bitLayoutMSB
		case value == "lsb":
			if result.BitLayout == bitLayoutMSB {
				return nil, errors.New("conflicting bit layout tags on field")
			}
			result.BitLayout = bitLayoutLSB
		case strings.HasPrefix(value, "bitCount:"):
			bitCount, err := parsePositiveTagInt(strings.TrimPrefix(value, "bitCount:"))
			if err != nil {
				return nil, err
			}
			result.BitCount = bitCount
		case strings.HasPrefix(value, "subBitCount:"):
			subBitCount, err := parsePositiveTagInt(strings.TrimPrefix(value, "subBitCount:"))
			if err != nil {
				return nil, err
			}
			result.SubBitCount = subBitCount
		case strings.HasPrefix(value, "byteCount:"):
			byteCount, err := parsePositiveTagInt(strings.TrimPrefix(value, "byteCount:"))
			if err != nil {
				return nil, err
			}
			result.ByteCount = byteCount
		case strings.HasPrefix(value, "lenFrom:"):
			ref := strings.TrimSpace(strings.TrimPrefix(value, "lenFrom:"))
			if ref == "" {
				return nil, errors.New("parse tag fail")
			}
			result.LenFrom = ref
		case strings.HasPrefix(value, "if:"):
			expr := strings.TrimSpace(strings.TrimPrefix(value, "if:"))
			if expr == "" {
				return nil, errors.New("parse tag fail")
			}
			if result.IfExpr != "" {
				return nil, errors.New("duplicate if tag on field")
			}
			result.IfExpr = expr
		default:
			return nil, fmt.Errorf("unknown %s tag option %q", tagName, value)
		}
	}
	return &result, nil
}

func parsePositiveTagInt(raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, errors.New("parse tag fail")
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil || value <= 0 {
		return 0, errors.New("parse tag fail")
	}
	return value, nil
}

func unwrapPointerType(t reflect.Type) (base reflect.Type, ptrDepth int) {
	base = t
	for base.Kind() == reflect.Ptr {
		base = base.Elem()
		ptrDepth++
	}
	return base, ptrDepth
}

func validateCommonFieldTag(tags *fieldTag, fieldType reflect.Type) (baseType reflect.Type, kind reflect.Kind, err error) {
	if tags == nil || tags.Ignore {
		return fieldType, fieldType.Kind(), nil
	}

	tagCount := 0
	if tags.File {
		tagCount++
	}
	if tags.BitCount != 0 {
		tagCount++
	}
	if tags.SubBitCount != 0 {
		tagCount++
	}
	if tags.ByteCount != 0 {
		tagCount++
	}
	if tagCount > 1 {
		return fieldType, fieldType.Kind(), errors.New("conflicting codec tags on field")
	}

	baseType, _ = unwrapPointerType(fieldType)
	kind = baseType.Kind()

	if tags.File && kind != reflect.String {
		return baseType, kind, fmt.Errorf("file tag requires string field, got %s", fieldType.Kind())
	}
	if tags.BitCount != 0 {
		if !isUnsignedIntegerKind(kind) {
			return baseType, kind, fmt.Errorf("bitCount tag requires unsigned integer field, got %s", fieldType.Kind())
		}
		if tags.BitCount > baseType.Bits() {
			return baseType, kind, fmt.Errorf("bitCount %d exceeds %s bit width %d", tags.BitCount, kind, baseType.Bits())
		}
	}
	if tags.SubBitCount != 0 {
		if kind != reflect.Array && kind != reflect.Slice {
			return baseType, kind, fmt.Errorf("subBitCount tag requires array or slice field, got %s", fieldType.Kind())
		}
		elemType := baseType.Elem()
		elemKind := elemType.Kind()
		if !isUnsignedIntegerKind(elemKind) {
			return baseType, kind, fmt.Errorf("subBitCount tag requires unsigned integer elements, got %s", elemKind)
		}
		if tags.SubBitCount > elemType.Bits() {
			return baseType, kind, fmt.Errorf("subBitCount %d exceeds %s bit width %d", tags.SubBitCount, elemKind, elemType.Bits())
		}
	}
	return baseType, kind, nil
}

func validateEncodeFieldTag(tags *fieldTag, fieldType reflect.Type) error {
	_, kind, err := validateCommonFieldTag(tags, fieldType)
	if err != nil {
		return err
	}
	if tags != nil && tags.LenFrom != "" {
		return errors.New("lenFrom tag is only supported on decode")
	}
	if tags != nil && tags.ByteCount != 0 && kind != reflect.String {
		return fmt.Errorf("byteCount tag requires string field, got %s", fieldType.Kind())
	}
	return nil
}

func validateDecodeFieldTag(tags *fieldTag, fieldType reflect.Type) error {
	_, kind, err := validateCommonFieldTag(tags, fieldType)
	if err != nil {
		return err
	}
	if tags != nil && tags.LenFrom != "" {
		if kind != reflect.Slice {
			return fmt.Errorf("lenFrom tag requires slice field, got %s", fieldType.Kind())
		}
		if tags.ByteCount != 0 {
			return errors.New("lenFrom tag cannot be combined with byteCount tag")
		}
	}
	if tags != nil && tags.ByteCount != 0 && kind != reflect.String && kind != reflect.Array && kind != reflect.Slice {
		return fmt.Errorf("byteCount tag requires string, array, or slice field, got %s", fieldType.Kind())
	}
	return nil
}

func isUnsignedIntegerKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return true
	default:
		return false
	}
}

func isIntegerKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return false
	}
}
