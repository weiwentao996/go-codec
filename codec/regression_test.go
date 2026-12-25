package codec

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeNonPointerNestedStruct(t *testing.T) {
	input := benchmarkNestedFixture{
		Header: 0x01,
		Left: benchmarkNestedLeaf{
			Code: 0x1234,
			Name: "left",
		},
		Right: benchmarkNestedLeaf{
			Code: 0x5678,
			Name: "rght",
		},
		Tail: 0x01020304,
	}

	data, err := Marshal(input)
	require.NoError(t, err)

	var decoded benchmarkNestedFixture
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, input, decoded)
}

func TestEncodeAndDecodePointerSliceAndArray(t *testing.T) {
	type item struct {
		A uint16
		B uint8
	}
	type container struct {
		Arr   [2]*item
		Slice []*item `decode:"byteCount:3"`
	}

	input := container{
		Arr:   [2]*item{{A: 0x1122, B: 0x33}, {A: 0x4455, B: 0x66}},
		Slice: []*item{{A: 0x7788, B: 0x99}, {A: 0xAABB, B: 0xCC}},
	}

	data, err := Marshal(input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xAA, 0xBB, 0xCC}, data)

	var decoded container
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, input, decoded)
}

func TestMultiByteBitFieldAllByteOrderAndBitLayoutCombinations(t *testing.T) {
	type multiBitStruct struct {
		Flag     uint8  `encode:"bitCount:1" decode:"bitCount:1"`
		Mode     uint8  `encode:"bitCount:1" decode:"bitCount:1"`
		Reserved uint16 `encode:"bitCount:14" decode:"bitCount:14"`
		Wide     uint32 `encode:"bitCount:20" decode:"bitCount:20"`
		Tail     uint8  `encode:"bitCount:4" decode:"bitCount:4"`
		Scalar   uint16
	}

	input := multiBitStruct{
		Flag:     1,
		Mode:     0,
		Reserved: 0x15A3,
		Wide:     0xABCDE,
		Tail:     0x09,
		Scalar:   0x1234,
	}

	combos := []struct {
		name   string
		order  ByteOrderMode
		layout BitLayoutMode
	}{
		{"BigEndian+MSBFirst", BigEndian, MSBFirst},
		{"BigEndian+LSBFirst", BigEndian, LSBFirst},
		{"LittleEndian+MSBFirst", LittleEndian, MSBFirst},
		{"LittleEndian+LSBFirst", LittleEndian, LSBFirst},
	}

	for _, tc := range combos {
		t.Run(tc.name, func(t *testing.T) {
			data, err := Marshal(input, WithByteOrder(tc.order), WithBitLayout(tc.layout))
			require.NoError(t, err)
			assert.Len(t, data, 7) // (1+1+14+20+4)/8 = 5 bytes + 2 bytes Scalar

			var decoded multiBitStruct
			err = Unmarshal(data, &decoded, WithByteOrder(tc.order), WithBitLayout(tc.layout))
			require.NoError(t, err)
			assert.Equal(t, input, decoded)
		})
	}
}

func TestUintBitFieldRoundTrip(t *testing.T) {
	type uintBitStruct struct {
		A uint `encode:"bitCount:5" decode:"bitCount:5"`
		B uint `encode:"bitCount:3" decode:"bitCount:3"`
	}
	input := uintBitStruct{A: 21, B: 5}
	data, err := Marshal(input)
	require.NoError(t, err)

	var decoded uintBitStruct
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, input, decoded)
}

func TestDecodePreallocatedSliceWithZeroLenAndNonZeroCap(t *testing.T) {
	type sliceHolder struct {
		Values []uint16
	}
	decoded := sliceHolder{Values: make([]uint16, 0, 2)}
	err := Unmarshal([]byte{0x12, 0x34, 0x56, 0x78}, &decoded)
	require.NoError(t, err)
	assert.Equal(t, []uint16{0x1234, 0x5678}, decoded.Values)
}

func TestDecodeZeroSizedSliceReturnsErrorInsteadOfPanic(t *testing.T) {
	type empty struct{}
	type holder struct {
		Items []empty
	}
	var decoded holder
	err := Unmarshal([]byte{0x01, 0x02}, &decoded)
	assert.Error(t, err)
}

func TestDecodeSubBitCountSliceInfersBitLength(t *testing.T) {
	type holder struct {
		Flags []uint8 `encode:"subBitCount:1" decode:"subBitCount:1"`
	}
	input := holder{Flags: []uint8{1, 0, 1, 0, 1, 0, 1, 0}}
	data, err := Marshal(input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0xAA}, data)

	var decoded holder
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, input.Flags, decoded.Flags)
}

func TestPointerFieldsWithTags(t *testing.T) {
	type ptrTagged struct {
		A     *uint8    `encode:"bitCount:3" decode:"bitCount:3"`
		B     *uint8    `encode:"bitCount:5" decode:"bitCount:5"`
		Flags *[8]uint8 `encode:"subBitCount:1" decode:"subBitCount:1"`
		Name  *string   `encode:"byteCount:6" decode:"byteCount:6"`
		Path  *string   `encode:"file" decode:"file"`
	}

	a, b := uint8(5), uint8(17)
	flags := [8]uint8{1, 0, 1, 0, 1, 0, 1, 0}
	name := "hello"
	path := "input.bin"

	input := ptrTagged{A: &a, B: &b, Flags: &flags, Name: &name, Path: &path}
	data, err := Marshal(input, WithFileReader(func(p string) ([]byte, error) {
		assert.Equal(t, "input.bin", p)
		return []byte{0xDE, 0xAD}, nil
	}))
	require.NoError(t, err)

	var decoded ptrTagged
	err = Unmarshal(data, &decoded, WithFileWriter(func(typeName string, payload []byte) (string, error) {
		assert.Equal(t, "ptrTagged", typeName)
		assert.Equal(t, []byte{0xDE, 0xAD}, payload)
		return "saved.bin", nil
	}))
	require.NoError(t, err)
	require.NotNil(t, decoded.A)
	require.NotNil(t, decoded.B)
	require.NotNil(t, decoded.Flags)
	require.NotNil(t, decoded.Name)
	require.NotNil(t, decoded.Path)
	assert.Equal(t, uint8(5), *decoded.A)
	assert.Equal(t, uint8(17), *decoded.B)
	assert.Equal(t, flags, *decoded.Flags)
	assert.Equal(t, "hello", *decoded.Name)
	assert.Equal(t, "saved.bin", *decoded.Path)
}

func TestBitFieldFlushedBeforeFileField(t *testing.T) {
	type bitThenFile struct {
		A    uint8  `encode:"bitCount:3" decode:"bitCount:3"`
		Path string `encode:"file" decode:"file"`
	}
	data, err := Marshal(bitThenFile{A: 5, Path: "f"}, WithFileReader(func(string) ([]byte, error) {
		return []byte{0x11, 0x22}, nil
	}))
	require.NoError(t, err)
	assert.Equal(t, []byte{0xA0, 0x11, 0x22}, data)

	var decoded bitThenFile
	var captured []byte
	buf := bytes.NewBuffer(data)
	err = Decode(buf, &decoded, WithFileWriter(func(_ string, payload []byte) (string, error) {
		captured = payload
		return "out", nil
	}))
	require.NoError(t, err)
	// Writing into buf after Decode must not mutate captured file payload.
	buf.Write([]byte{0xFF, 0xFF})
	assert.Equal(t, uint8(5), decoded.A)
	assert.Equal(t, "out", decoded.Path)
	assert.Equal(t, []byte{0x11, 0x22}, captured)
}

func TestBitCountAndSubBitCountSymmetry(t *testing.T) {
	type bitThenSubBit struct {
		A     uint8    `encode:"bitCount:3" decode:"bitCount:3"`
		Flags [5]uint8 `encode:"subBitCount:1" decode:"subBitCount:1"`
	}
	input := bitThenSubBit{A: 5, Flags: [5]uint8{1, 0, 1, 0, 1}}
	data, err := Marshal(input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0b10110101}, data)

	var decoded bitThenSubBit
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, input, decoded)
}

func TestStringExceedingByteCountReturnsError(t *testing.T) {
	_, err := Marshal(fixedStringEncodeFixture{Name: "123456"})
	assert.Error(t, err)
}

func TestDecodePointerSliceWithoutByteCountReturnsError(t *testing.T) {
	type item struct {
		A uint16
	}
	type holder struct {
		Items []*item
	}
	var decoded holder
	err := Unmarshal([]byte{0x01, 0x02, 0x03, 0x04}, &decoded)
	assert.Error(t, err)
}

func TestNaNHandlingDefaultVsNaNToZeroOption(t *testing.T) {
	type floatFixture struct {
		F32 float32
		F64 float64
		Arr [2]float32
	}
	input := floatFixture{
		F32: float32(math.NaN()),
		F64: math.NaN(),
		Arr: [2]float32{1.5, float32(math.NaN())},
	}

	data, err := Marshal(input)
	require.NoError(t, err)

	var preserved floatFixture
	err = Unmarshal(data, &preserved)
	require.NoError(t, err)
	assert.True(t, math.IsNaN(float64(preserved.F32)))
	assert.True(t, math.IsNaN(preserved.F64))
	assert.Equal(t, float32(1.5), preserved.Arr[0])
	assert.True(t, math.IsNaN(float64(preserved.Arr[1])))

	var zeroed floatFixture
	err = Unmarshal(data, &zeroed, WithNaNToZero(true))
	require.NoError(t, err)
	assert.Equal(t, float32(0), zeroed.F32)
	assert.Equal(t, float64(0), zeroed.F64)
	assert.Equal(t, float32(1.5), zeroed.Arr[0])
	assert.Equal(t, float32(0), zeroed.Arr[1])
}

func TestUnexportedFieldsAreSkippedSafely(t *testing.T) {
	type withUnexported struct {
		Visible uint16
		hidden  uint16
		ptr     *uint8
	}
	input := withUnexported{Visible: 0x1234, hidden: 0x9999}
	data, err := Marshal(input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x12, 0x34}, data)

	var decoded withUnexported
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, uint16(0x1234), decoded.Visible)
	assert.Equal(t, uint16(0), decoded.hidden)
	assert.Nil(t, decoded.ptr)
}

func TestUnmarshalNonPointerReturnsErrorInsteadOfPanic(t *testing.T) {
	var target endianFixture
	err := Unmarshal([]byte{0x12, 0x34, 0x01, 0x02, 0x03, 0x04}, target)
	assert.Error(t, err)
}

func TestMarshalDoesNotMutateNilPointerArgument(t *testing.T) {
	var p *endianFixture
	_, err := Marshal(&p)
	assert.Error(t, err)
	assert.Nil(t, p)
}

func TestTagValidationRejectsNegativeZeroUnknownOverflowAndConflicts(t *testing.T) {
	type negTag struct {
		A uint8 `encode:"bitCount:-3"`
	}
	type zeroTag struct {
		A uint8 `encode:"bitCount:0"`
	}
	type overflowTag struct {
		A uint8 `decode:"bitCount:9"`
	}
	type unknownTag struct {
		A uint8 `encode:"bitcount:3"`
	}
	type conflictTag struct {
		A string `encode:"file,byteCount:4"`
	}
	type unsupportedField struct {
		A int
	}

	_, err := Marshal(negTag{A: 1})
	assert.Error(t, err)

	_, err = Marshal(zeroTag{A: 1})
	assert.Error(t, err)

	var o overflowTag
	err = Unmarshal([]byte{0xFF, 0xFF}, &o)
	assert.Error(t, err)

	_, err = Marshal(unknownTag{A: 1})
	assert.Error(t, err)

	_, err = Marshal(conflictTag{A: "x"})
	assert.Error(t, err)

	_, err = Marshal(unsupportedField{A: 1})
	assert.Error(t, err)
}

func TestReusableCodecInstance(t *testing.T) {
	c := New(WithByteOrder(LittleEndian), WithBitLayout(LSBFirst))
	input := mixedBitFieldEncodeFixture{Prefix: 0x12, A: 5, B: 2, C: 3, Suffix: 0x34}

	data, err := c.Marshal(input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x12, 0xD5, 0x34}, data)

	var decoded mixedBitFieldDecodeFixture
	err = c.Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, uint8(0x12), decoded.Prefix)
	assert.Equal(t, uint8(5), decoded.A)
	assert.Equal(t, uint8(2), decoded.B)
	assert.Equal(t, uint8(3), decoded.C)
	assert.Equal(t, uint8(0x34), decoded.Suffix)
}

func TestMarshalAppendReusesBufferAndPreservesPrefix(t *testing.T) {
	c := New()
	input := endianFixture{Value16: 0x1234, Value32: 0x01020304}

	dst := make([]byte, 2, 32)
	dst[0], dst[1] = 0xAA, 0xBB

	out, err := c.MarshalAppend(dst, &input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0xAA, 0xBB, 0x12, 0x34, 0x01, 0x02, 0x03, 0x04}, out)

	out2, err := MarshalAppend(out[:0], &input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x12, 0x34, 0x01, 0x02, 0x03, 0x04}, out2)
}

func TestFieldErrorIncludesNestedFieldPathAndUnwraps(t *testing.T) {
	type inner struct {
		Name string `encode:"byteCount:4" decode:"byteCount:4"`
		Code uint16
	}
	type outer struct {
		Inner inner
	}

	_, err := Marshal(outer{Inner: inner{Name: "toolong"}})
	require.Error(t, err)
	var fe *FieldError
	require.True(t, errors.As(err, &fe))
	assert.Equal(t, "Inner.Name", fe.Field)
	assert.Contains(t, err.Error(), `"Inner.Name"`)

	var decoded outer
	err = Unmarshal([]byte{'a', 'b', 'c', 'd', 0x01}, &decoded)
	require.Error(t, err)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.True(t, errors.As(err, &fe))
	assert.Equal(t, "Inner.Code", fe.Field)
}

func TestFieldLevelByteOrderAndBitLayoutOverrides(t *testing.T) {
	type mixedEndianAndBits struct {
		BigVal    uint16
		LittleVal uint16   `encode:"le" decode:"le"`
		MSBFlags  [8]uint8 `encode:"subBitCount:1" decode:"subBitCount:1"`
		LSBFlags  [8]uint8 `encode:"subBitCount:1,lsb" decode:"subBitCount:1,lsb"`
		BackToBig uint32   `encode:"be" decode:"be"`
	}

	input := mixedEndianAndBits{
		BigVal:    0x1234,
		LittleVal: 0x1234,
		MSBFlags:  [8]uint8{1, 0, 0, 0, 0, 0, 0, 0}, // 0x80 in MSBFirst
		LSBFlags:  [8]uint8{1, 0, 0, 0, 0, 0, 0, 0}, // 0x01 in LSBFirst
		BackToBig: 0x01020304,
	}

	data, err := Marshal(&input)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x12, 0x34, 0x34, 0x12, 0x80, 0x01, 0x01, 0x02, 0x03, 0x04}, data)

	var decoded mixedEndianAndBits
	err = Unmarshal(data, &decoded)
	require.NoError(t, err)
	assert.Equal(t, input, decoded)
}

func TestLenFromDynamicSliceDecoding(t *testing.T) {
	type record struct {
		ID uint16
	}
	type frame struct {
		PayloadLen uint16
		Payload    []byte    `decode:"lenFrom:PayloadLen"`
		ItemCount  uint8
		Items      []*record `decode:"lenFrom:ItemCount"`
		FlagCount  uint8
		Flags      []uint8   `encode:"subBitCount:1" decode:"subBitCount:1,lenFrom:FlagCount"`
		Tail       uint16
	}

	input := frame{
		PayloadLen: 3,
		Payload:    []byte{0xAA, 0xBB, 0xCC},
		ItemCount:  2,
		Items:      []*record{{ID: 0x1111}, {ID: 0x2222}},
		FlagCount:  5,
		Flags:      []uint8{1, 0, 1, 1, 0},
		Tail:       0x9988,
	}

	data, err := Marshal(&input)
	require.NoError(t, err)

	var decoded frame
	err = Unmarshal(data, &decoded, WithDisallowTrailingBytes(true))
	require.NoError(t, err)
	assert.Equal(t, input, decoded)
}

func TestLenFromValidationAndOversizedGuard(t *testing.T) {
	type badRef struct {
		Items []byte `decode:"lenFrom:Missing"`
	}
	var b badRef
	assert.Error(t, Unmarshal([]byte{1, 2}, &b))

	type badOrder struct {
		Items []byte `decode:"lenFrom:Count"`
		Count uint8
	}
	var bo badOrder
	assert.Error(t, Unmarshal([]byte{1, 2}, &bo))

	type hugeCount struct {
		Count uint32
		Items []uint32 `decode:"lenFrom:Count"`
	}
	var hc hugeCount
	err := Unmarshal([]byte{0x7F, 0xFF, 0xFF, 0xFF, 0x01, 0x02}, &hc)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func TestWithCStringTruncatesAtFirstNullByte(t *testing.T) {
	raw := []byte{'a', 'b', 'c', 0, 'x', 'y'}
	type s6 struct {
		Name string `decode:"byteCount:6"`
	}

	var defaultMode s6
	require.NoError(t, Unmarshal(raw, &defaultMode))
	assert.Equal(t, "abc xy", defaultMode.Name)

	var cMode s6
	require.NoError(t, Unmarshal(raw, &cMode, WithCString(true)))
	assert.Equal(t, "abc", cMode.Name)
}

func TestWithDisallowTrailingBytes(t *testing.T) {
	var decoded endianFixture
	err := Unmarshal([]byte{0x12, 0x34, 0x01, 0x02, 0x03, 0x04, 0xFF}, &decoded, WithDisallowTrailingBytes(true))
	assert.ErrorIs(t, err, ErrTrailingBytes)

	err = Unmarshal([]byte{0x12, 0x34, 0x01, 0x02, 0x03, 0x04}, &decoded, WithDisallowTrailingBytes(true))
	assert.NoError(t, err)
}

func TestConditionalFieldsEncodeAndDecode(t *testing.T) {
	type releaseCfg struct {
		A uint16
	}
	type testCfg struct {
		B uint32
	}
	type header struct {
		TestMode uint8 `encode:"bitCount:1" decode:"bitCount:1"`
		Reserved uint8 `encode:"bitCount:7" decode:"bitCount:7"`
	}
	type packet struct {
		Header   *header
		Release  *releaseCfg `encode:"if:Header.TestMode==0" decode:"if:Header.TestMode==0"`
		Test     *testCfg    `encode:"if:Header.TestMode==1" decode:"if:Header.TestMode==1"`
		HasCRC   bool
		CRC      uint16 `encode:"if:HasCRC==true,le" decode:"if:HasCRC==true,le"`
		Signed   int8
		Extra    uint8  `encode:"if:Signed==-1" decode:"if:Signed==-1"`
		PayLen   uint8
		Payload  []byte `encode:"if:PayLen!=0" decode:"lenFrom:PayLen,if:PayLen!=0"`
		Tail     uint8
	}

	// Case 1: TestMode=0, HasCRC=true, Signed=-1, PayLen=2
	p1 := packet{
		Header:  &header{TestMode: 0, Reserved: 0x15},
		Release: &releaseCfg{A: 0x1234},
		Test:    &testCfg{B: 0xDEADBEEF}, // must be skipped because TestMode==0
		HasCRC:  true,
		CRC:     0xABCD,
		Signed:  -1,
		Extra:   0x77,
		PayLen:  2,
		Payload: []byte{0x01, 0x02},
		Tail:    0xEE,
	}
	b1, err := Marshal(&p1)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x15, 0x12, 0x34, 0x01, 0xCD, 0xAB, 0xFF, 0x77, 0x02, 0x01, 0x02, 0xEE}, b1)

	var d1 packet
	require.NoError(t, Unmarshal(b1, &d1, WithDisallowTrailingBytes(true)))
	assert.Equal(t, p1.Header, d1.Header)
	assert.Equal(t, p1.Release, d1.Release)
	assert.Nil(t, d1.Test)
	assert.Equal(t, true, d1.HasCRC)
	assert.Equal(t, uint16(0xABCD), d1.CRC)
	assert.Equal(t, int8(-1), d1.Signed)
	assert.Equal(t, uint8(0x77), d1.Extra)
	assert.Equal(t, []byte{0x01, 0x02}, d1.Payload)
	assert.Equal(t, uint8(0xEE), d1.Tail)

	// Case 2: TestMode=1, HasCRC=false, Signed=0, PayLen=0
	p2 := packet{
		Header:  &header{TestMode: 1, Reserved: 0x03},
		Release: &releaseCfg{A: 0x9999}, // must be skipped
		Test:    &testCfg{B: 0x01020304},
		HasCRC:  false,
		CRC:     0xFFFF, // must be skipped
		Signed:  0,
		Extra:   0x88, // must be skipped
		PayLen:  0,
		Payload: []byte{0x99}, // must be skipped
		Tail:    0x55,
	}
	b2, err := Marshal(&p2)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x83, 0x01, 0x02, 0x03, 0x04, 0x00, 0x00, 0x00, 0x55}, b2)

	var d2 packet
	require.NoError(t, Unmarshal(b2, &d2, WithDisallowTrailingBytes(true)))
	assert.Equal(t, p2.Header, d2.Header)
	assert.Nil(t, d2.Release)
	assert.Equal(t, p2.Test, d2.Test)
	assert.Equal(t, false, d2.HasCRC)
	assert.Equal(t, uint16(0), d2.CRC)
	assert.Equal(t, uint8(0), d2.Extra)
	assert.Nil(t, d2.Payload)
	assert.Equal(t, uint8(0x55), d2.Tail)

	// Case 3: nil parent pointer in condition path safely evaluates to false
	p3 := packet{
		Header:  nil,
		Release: &releaseCfg{A: 0x1111},
		Tail:    0x42,
	}
	b3, err := Marshal(&p3)
	require.NoError(t, err)
	// Header(nil skipped), Release(cond false), Test(cond false), HasCRC(0), Signed(0), PayLen(0), Tail(0x42)
	assert.Equal(t, []byte{0x00, 0x00, 0x00, 0x42}, b3)
}

func TestConditionalFieldWithBitFieldAndHexLiteral(t *testing.T) {
	type bitCond struct {
		Kind uint8 `encode:"bitCount:4" decode:"bitCount:4"`
		Opt  uint8 `encode:"bitCount:4,if:Kind==0x0A" decode:"bitCount:4,if:Kind==0x0A"`
		Next uint8
	}

	withOpt := bitCond{Kind: 0x0A, Opt: 0x05, Next: 0x77}
	b1, err := Marshal(&withOpt)
	require.NoError(t, err)
	assert.Equal(t, []byte{0xA5, 0x77}, b1)

	var d1 bitCond
	require.NoError(t, Unmarshal(b1, &d1, WithDisallowTrailingBytes(true)))
	assert.Equal(t, withOpt, d1)

	withoutOpt := bitCond{Kind: 0x03, Opt: 0x0F, Next: 0x77}
	b2, err := Marshal(&withoutOpt)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x30, 0x77}, b2)

	var d2 bitCond
	require.NoError(t, Unmarshal(b2, &d2, WithDisallowTrailingBytes(true)))
	assert.Equal(t, bitCond{Kind: 0x03, Opt: 0, Next: 0x77}, d2)
}

func TestConditionalTagValidationErrors(t *testing.T) {
	type forwardRef struct {
		Val  uint8 `encode:"if:Mode==1"`
		Mode uint8
	}
	type badOp struct {
		Mode uint8
		Val  uint8 `encode:"if:Mode=1"`
	}
	type badBool struct {
		Flag bool
		Val  uint8 `encode:"if:Flag==1"`
	}
	type negOnUint struct {
		Mode uint8
		Val  uint8 `encode:"if:Mode==-1"`
	}
	type nonScalarRef struct {
		Name string `encode:"byteCount:4"`
		Val  uint8  `encode:"if:Name==1"`
	}
	type dupIf struct {
		Mode uint8
		Val  uint8 `encode:"if:Mode==1,if:Mode!=0"`
	}

	_, err := Marshal(forwardRef{})
	assert.Error(t, err)
	_, err = Marshal(badOp{})
	assert.Error(t, err)
	_, err = Marshal(badBool{})
	assert.Error(t, err)
	_, err = Marshal(negOnUint{})
	assert.Error(t, err)
	_, err = Marshal(nonScalarRef{})
	assert.Error(t, err)
	_, err = Marshal(dupIf{})
	assert.Error(t, err)
}
