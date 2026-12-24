package codec

import (
	"bytes"
	"fmt"
	"reflect"
)

type bitEncoder struct {
	buf    *bytes.Buffer
	layout BitLayoutMode
	cur    byte
	nbits  uint8
}

func makeBitEncoder(buf *bytes.Buffer, layout BitLayoutMode) bitEncoder {
	return bitEncoder{buf: buf, layout: layout}
}

func (e *bitEncoder) writeValueBits(v reflect.Value, bitCount int) error {
	if !isUnsignedIntegerKind(v.Kind()) {
		return fmt.Errorf("bitCount tag requires unsigned integer field, got %s", v.Kind())
	}
	if bitCount <= 0 || bitCount > v.Type().Bits() {
		return fmt.Errorf("encode bitCount %d exceeds field size %d", bitCount, v.Type().Bits())
	}
	return e.writeUintBits(v.Uint(), bitCount)
}

func (e *bitEncoder) writeUintBits(val uint64, bitCount int) error {
	if e.layout == LSBFirst {
		for rem := bitCount; rem > 0; {
			space := 8 - int(e.nbits)
			take := rem
			if take > space {
				take = space
			}
			mask := byte((uint16(1) << uint(take)) - 1)
			chunk := byte(val) & mask
			e.cur |= chunk << e.nbits
			val >>= uint(take)
			e.nbits += uint8(take)
			rem -= take
			if e.nbits == 8 {
				if err := e.buf.WriteByte(e.cur); err != nil {
					return err
				}
				e.cur = 0
				e.nbits = 0
			}
		}
		return nil
	}

	for rem := bitCount; rem > 0; {
		space := 8 - int(e.nbits)
		take := rem
		if take > space {
			take = space
		}
		shift := rem - take
		mask := byte((uint16(1) << uint(take)) - 1)
		chunk := byte(val>>uint(shift)) & mask
		e.cur |= chunk << uint(space-take)
		e.nbits += uint8(take)
		rem -= take
		if e.nbits == 8 {
			if err := e.buf.WriteByte(e.cur); err != nil {
				return err
			}
			e.cur = 0
			e.nbits = 0
		}
	}
	return nil
}

func (e *bitEncoder) flushPending() error {
	if e.nbits == 0 {
		return nil
	}
	err := e.buf.WriteByte(e.cur)
	e.cur = 0
	e.nbits = 0
	return err
}

type bitDecoder struct {
	buf    *bytes.Buffer
	layout BitLayoutMode
	cur    byte
	avail  uint8
}

func makeBitDecoder(buf *bytes.Buffer, layout BitLayoutMode) bitDecoder {
	return bitDecoder{buf: buf, layout: layout}
}

func (d *bitDecoder) readBits(bitCount int) (uint64, error) {
	if bitCount <= 0 || bitCount > 64 {
		return 0, fmt.Errorf("invalid bitCount %d", bitCount)
	}

	var result uint64
	if d.layout == LSBFirst {
		outShift := 0
		for rem := bitCount; rem > 0; {
			if d.avail == 0 {
				b, err := d.buf.ReadByte()
				if err != nil {
					return 0, err
				}
				d.cur = b
				d.avail = 8
			}
			take := rem
			if take > int(d.avail) {
				take = int(d.avail)
			}
			mask := byte((uint16(1) << uint(take)) - 1)
			chunk := d.cur & mask
			result |= uint64(chunk) << uint(outShift)
			d.cur >>= uint(take)
			d.avail -= uint8(take)
			outShift += take
			rem -= take
		}
		return result, nil
	}

	for rem := bitCount; rem > 0; {
		if d.avail == 0 {
			b, err := d.buf.ReadByte()
			if err != nil {
				return 0, err
			}
			d.cur = b
			d.avail = 8
		}
		take := rem
		if take > int(d.avail) {
			take = int(d.avail)
		}
		chunk := d.cur >> uint(8-take)
		result = (result << uint(take)) | uint64(chunk)
		d.cur <<= uint(take)
		d.avail -= uint8(take)
		rem -= take
	}
	return result, nil
}

func (d *bitDecoder) alignToByte() {
	d.cur = 0
	d.avail = 0
}
