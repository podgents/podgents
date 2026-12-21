package metrics

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"sync"
)

const maxPooledBufBytes = 256 << 10

var protoBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

var snappyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

func getPooledBytes(pool *sync.Pool, hint int) *[]byte {
	bp := pool.Get().(*[]byte)
	if cap(*bp) < hint {
		*bp = make([]byte, 0, hint)
	} else {
		*bp = (*bp)[:0]
	}
	return bp
}

func putPooledBytes(pool *sync.Pool, bp *[]byte) {
	if bp == nil || cap(*bp) > maxPooledBufBytes {
		return
	}
	*bp = (*bp)[:0]
	pool.Put(bp)
}

// Label is a Prometheus RemoteWrite v0.1.0 label pair.
type Label struct {
	Name  string
	Value string
}

// Sample is a Prometheus RemoteWrite v0.1.0 floating-point sample.
type Sample struct {
	Value     float64
	Timestamp int64
}

// TimeSeries is a Prometheus RemoteWrite v0.1.0 time series.
type TimeSeries struct {
	Labels  []Label
	Samples []Sample
}

// WriteRequest is a Prometheus RemoteWrite v0.1.0 protobuf request payload.
type WriteRequest struct {
	Timeseries []TimeSeries
}

// Size returns the exact encoded protobuf wire size in bytes.
func (w *WriteRequest) Size() int {
	total := 0
	for i := range w.Timeseries {
		n := sizeTimeSeries(&w.Timeseries[i])
		total += 1 + sizeVarint(uint64(n)) + n
	}
	return total
}

// AppendTo appends the protobuf wire encoding of WriteRequest to dst.
func (w *WriteRequest) AppendTo(dst []byte) []byte {
	for i := range w.Timeseries {
		ts := &w.Timeseries[i]
		n := sizeTimeSeries(ts)
		dst = append(dst, 0x0a)
		dst = binary.AppendUvarint(dst, uint64(n))
		dst = appendTimeSeries(dst, ts)
	}
	return dst
}

// Marshal encodes WriteRequest into Prometheus RemoteWrite v0.1.0 wire bytes.
func (w *WriteRequest) Marshal() ([]byte, error) {
	out := make([]byte, 0, w.Size())
	return w.AppendTo(out), nil
}

// Unmarshal decodes Prometheus RemoteWrite v0.1.0 wire bytes into WriteRequest.
func (w *WriteRequest) Unmarshal(data []byte) error {
	w.Timeseries = w.Timeseries[:0]
	pos := 0
	for pos < len(data) {
		tag, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return errors.New("invalid protobuf tag")
		}
		pos += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		if fieldNum == 1 && wireType == 2 {
			msg, next, err := readBytesField(data, pos)
			if err != nil {
				return err
			}
			pos = next
			var ts TimeSeries
			if err := unmarshalTimeSeries(msg, &ts); err != nil {
				return err
			}
			w.Timeseries = append(w.Timeseries, ts)
			continue
		}
		next, err := skipField(data, pos, wireType)
		if err != nil {
			return err
		}
		pos = next
	}
	return nil
}

func sizeVarint(v uint64) int {
	if v == 0 {
		return 1
	}
	return (bits.Len64(v) + 6) / 7
}

func sizeLabel(l *Label) int {
	n := 0
	if len(l.Name) > 0 {
		n += 1 + sizeVarint(uint64(len(l.Name))) + len(l.Name)
	}
	if len(l.Value) > 0 {
		n += 1 + sizeVarint(uint64(len(l.Value))) + len(l.Value)
	}
	return n
}

func sizeSample(s *Sample) int {
	n := 0
	if math.Float64bits(s.Value) != 0 {
		n += 1 + 8
	}
	if s.Timestamp != 0 {
		n += 1 + sizeVarint(uint64(s.Timestamp))
	}
	return n
}

func sizeTimeSeries(ts *TimeSeries) int {
	n := 0
	for i := range ts.Labels {
		ln := sizeLabel(&ts.Labels[i])
		n += 1 + sizeVarint(uint64(ln)) + ln
	}
	for i := range ts.Samples {
		sn := sizeSample(&ts.Samples[i])
		n += 1 + sizeVarint(uint64(sn)) + sn
	}
	return n
}

func appendTimeSeries(dst []byte, ts *TimeSeries) []byte {
	for i := range ts.Labels {
		l := &ts.Labels[i]
		ln := sizeLabel(l)
		dst = append(dst, 0x0a)
		dst = binary.AppendUvarint(dst, uint64(ln))
		if len(l.Name) > 0 {
			dst = append(dst, 0x0a)
			dst = binary.AppendUvarint(dst, uint64(len(l.Name)))
			dst = append(dst, l.Name...)
		}
		if len(l.Value) > 0 {
			dst = append(dst, 0x12)
			dst = binary.AppendUvarint(dst, uint64(len(l.Value)))
			dst = append(dst, l.Value...)
		}
	}
	for i := range ts.Samples {
		s := &ts.Samples[i]
		sn := sizeSample(s)
		dst = append(dst, 0x12)
		dst = binary.AppendUvarint(dst, uint64(sn))
		if bits := math.Float64bits(s.Value); bits != 0 {
			dst = append(dst, 0x09)
			dst = binary.LittleEndian.AppendUint64(dst, bits)
		}
		if s.Timestamp != 0 {
			dst = append(dst, 0x10)
			dst = binary.AppendUvarint(dst, uint64(s.Timestamp))
		}
	}
	return dst
}

func unmarshalTimeSeries(data []byte, ts *TimeSeries) error {
	pos := 0
	for pos < len(data) {
		tag, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return errors.New("invalid timeseries tag")
		}
		pos += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch {
		case fieldNum == 1 && wireType == 2:
			msg, next, err := readBytesField(data, pos)
			if err != nil {
				return err
			}
			pos = next
			var l Label
			if err := unmarshalLabel(msg, &l); err != nil {
				return err
			}
			ts.Labels = append(ts.Labels, l)
		case fieldNum == 2 && wireType == 2:
			msg, next, err := readBytesField(data, pos)
			if err != nil {
				return err
			}
			pos = next
			var s Sample
			if err := unmarshalSample(msg, &s); err != nil {
				return err
			}
			ts.Samples = append(ts.Samples, s)
		default:
			next, err := skipField(data, pos, wireType)
			if err != nil {
				return err
			}
			pos = next
		}
	}
	return nil
}

func unmarshalLabel(data []byte, l *Label) error {
	pos := 0
	for pos < len(data) {
		tag, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return errors.New("invalid label tag")
		}
		pos += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch {
		case fieldNum == 1 && wireType == 2:
			b, next, err := readBytesField(data, pos)
			if err != nil {
				return err
			}
			l.Name = string(b)
			pos = next
		case fieldNum == 2 && wireType == 2:
			b, next, err := readBytesField(data, pos)
			if err != nil {
				return err
			}
			l.Value = string(b)
			pos = next
		default:
			next, err := skipField(data, pos, wireType)
			if err != nil {
				return err
			}
			pos = next
		}
	}
	return nil
}

func unmarshalSample(data []byte, s *Sample) error {
	pos := 0
	for pos < len(data) {
		tag, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return errors.New("invalid sample tag")
		}
		pos += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch {
		case fieldNum == 1 && wireType == 1:
			if pos+8 > len(data) {
				return errors.New("truncated sample value")
			}
			s.Value = math.Float64frombits(binary.LittleEndian.Uint64(data[pos : pos+8]))
			pos += 8
		case fieldNum == 2 && wireType == 0:
			v, m := binary.Uvarint(data[pos:])
			if m <= 0 {
				return errors.New("invalid sample timestamp")
			}
			s.Timestamp = int64(v)
			pos += m
		default:
			next, err := skipField(data, pos, wireType)
			if err != nil {
				return err
			}
			pos = next
		}
	}
	return nil
}

func readBytesField(data []byte, pos int) ([]byte, int, error) {
	length, n := binary.Uvarint(data[pos:])
	if n <= 0 {
		return nil, 0, errors.New("invalid length-delimited field")
	}
	pos += n
	if length > uint64(len(data)-pos) {
		return nil, 0, errors.New("truncated length-delimited field")
	}
	end := pos + int(length)
	return data[pos:end], end, nil
}

func skipField(data []byte, pos int, wireType uint64) (int, error) {
	switch wireType {
	case 0:
		_, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return 0, errors.New("invalid varint field")
		}
		return pos + n, nil
	case 1:
		if pos+8 > len(data) {
			return 0, errors.New("truncated 64-bit field")
		}
		return pos + 8, nil
	case 2:
		_, next, err := readBytesField(data, pos)
		return next, err
	case 5:
		if pos+4 > len(data) {
			return 0, errors.New("truncated 32-bit field")
		}
		return pos + 4, nil
	default:
		return 0, errors.New("unsupported protobuf wire type")
	}
}
