package nfsmount

import (
	"encoding/binary"
	"errors"
)

var errShort = errors.New("the request is cut off")

// decoder reads the values of a request. After the first one that is missing,
// every further one is zero and err is set.
type decoder struct {
	data []byte
	err  error
	// again is true if the service ended while it worked on this request before.
	again bool
}

func (d *decoder) take(n int) []byte {
	if d.err != nil || n < 0 || n > len(d.data) {
		d.err = errShort
		return nil
	}
	value := d.data[:n]
	d.data = d.data[n:]
	return value
}

func (d *decoder) uint32() uint32 {
	if value := d.take(4); value != nil {
		return binary.BigEndian.Uint32(value)
	}
	return 0
}

func (d *decoder) uint64() uint64 {
	if value := d.take(8); value != nil {
		return binary.BigEndian.Uint64(value)
	}
	return 0
}

func (d *decoder) bool() bool { return d.uint32() != 0 }

// opaque returns bytes with their length in front. They belong to the request.
func (d *decoder) opaque(limit uint32) []byte {
	n := d.uint32()
	if n > limit {
		d.err = errShort
		return nil
	}
	value := d.take(int(n))
	d.take(int(-n & 3))
	return value
}

type encoder struct {
	data []byte
	// busy is true if something else has the file, which usually takes a moment.
	busy bool
}

func (e *encoder) uint32(value uint32) { e.data = binary.BigEndian.AppendUint32(e.data, value) }
func (e *encoder) uint64(value uint64) { e.data = binary.BigEndian.AppendUint64(e.data, value) }

func (e *encoder) bool(value bool) {
	if value {
		e.uint32(1)
	} else {
		e.uint32(0)
	}
}

func (e *encoder) opaque(value []byte) {
	e.uint32(uint32(len(value)))
	e.data = append(e.data, value...)
	e.data = append(e.data, make([]byte, -len(value)&3)...)
}
