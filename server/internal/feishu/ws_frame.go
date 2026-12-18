package feishu

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	frameMethodControl int32 = 0
	frameMethodData    int32 = 1

	headerType      = "type"
	headerMessageID = "message_id"
	headerSum       = "sum"
	headerSeq       = "seq"
	headerBizRT     = "biz_rt"

	messageTypeEvent = "event"
	messageTypeCard  = "card"
	messageTypePing  = "ping"
	messageTypePong  = "pong"
)

// FrameHeader is one key/value metadata entry inside a pbbp2 Frame.
type FrameHeader struct {
	Key   string
	Value string
}

// Frame models the Feishu pbbp2 binary WebSocket protobuf envelope.
type Frame struct {
	SeqID           uint64
	LogID           uint64
	Service         int32
	Method          int32
	Headers         []FrameHeader
	PayloadEncoding string
	PayloadType     string
	Payload         []byte
	LogIDNew        string
}

// Header returns the first header value matching key.
func (f Frame) Header(key string) string {
	for _, h := range f.Headers {
		if h.Key == key {
			return h.Value
		}
	}
	return ""
}

// MarshalFrame serializes a Frame into pbbp2 protobuf wire format.
func MarshalFrame(f Frame) []byte {
	out := make([]byte, 0, 64+len(f.Payload)+len(f.Headers)*24)
	if f.SeqID != 0 {
		out = appendVarintField(out, 1, f.SeqID)
	}
	if f.LogID != 0 {
		out = appendVarintField(out, 2, f.LogID)
	}
	if f.Service != 0 {
		out = appendVarintField(out, 3, uint64(uint32(f.Service)))
	}
	if f.Method != 0 {
		out = appendVarintField(out, 4, uint64(uint32(f.Method)))
	}
	for _, h := range f.Headers {
		hb := make([]byte, 0, len(h.Key)+len(h.Value)+8)
		if h.Key != "" {
			hb = appendBytesField(hb, 1, []byte(h.Key))
		}
		if h.Value != "" {
			hb = appendBytesField(hb, 2, []byte(h.Value))
		}
		out = appendBytesField(out, 5, hb)
	}
	if f.PayloadEncoding != "" {
		out = appendBytesField(out, 6, []byte(f.PayloadEncoding))
	}
	if f.PayloadType != "" {
		out = appendBytesField(out, 7, []byte(f.PayloadType))
	}
	if len(f.Payload) > 0 {
		out = appendBytesField(out, 8, f.Payload)
	}
	if f.LogIDNew != "" {
		out = appendBytesField(out, 9, []byte(f.LogIDNew))
	}
	return out
}

// UnmarshalFrame decodes a pbbp2 protobuf binary frame.
func UnmarshalFrame(raw []byte) (Frame, error) {
	var f Frame
	i := 0
	for i < len(raw) {
		tag, n := binary.Uvarint(raw[i:])
		if n <= 0 {
			return Frame{}, errors.New("invalid protobuf field tag")
		}
		i += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch wireType {
		case 0:
			val, vn := binary.Uvarint(raw[i:])
			if vn <= 0 {
				return Frame{}, errors.New("invalid protobuf varint")
			}
			i += vn
			switch fieldNum {
			case 1:
				f.SeqID = val
			case 2:
				f.LogID = val
			case 3:
				f.Service = int32(val)
			case 4:
				f.Method = int32(val)
			}
		case 2:
			length, ln := binary.Uvarint(raw[i:])
			if ln <= 0 || int(length) < 0 || i+ln+int(length) > len(raw) {
				return Frame{}, errors.New("invalid protobuf length-delimited field")
			}
			i += ln
			slice := raw[i : i+int(length)]
			i += int(length)
			switch fieldNum {
			case 5:
				h, err := unmarshalFrameHeader(slice)
				if err != nil {
					return Frame{}, err
				}
				f.Headers = append(f.Headers, h)
			case 6:
				f.PayloadEncoding = string(slice)
			case 7:
				f.PayloadType = string(slice)
			case 8:
				cp := make([]byte, len(slice))
				copy(cp, slice)
				f.Payload = cp
			case 9:
				f.LogIDNew = string(slice)
			}
		case 1:
			if i+8 > len(raw) {
				return Frame{}, errors.New("truncated 64-bit field")
			}
			i += 8
		case 5:
			if i+4 > len(raw) {
				return Frame{}, errors.New("truncated 32-bit field")
			}
			i += 4
		default:
			return Frame{}, fmt.Errorf("unsupported protobuf wire type %d", wireType)
		}
	}
	return f, nil
}

func unmarshalFrameHeader(raw []byte) (FrameHeader, error) {
	var h FrameHeader
	i := 0
	for i < len(raw) {
		tag, n := binary.Uvarint(raw[i:])
		if n <= 0 {
			return FrameHeader{}, errors.New("invalid header tag")
		}
		i += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch wireType {
		case 2:
			length, ln := binary.Uvarint(raw[i:])
			if ln <= 0 || i+ln+int(length) > len(raw) {
				return FrameHeader{}, errors.New("invalid header string")
			}
			i += ln
			val := string(raw[i : i+int(length)])
			i += int(length)
			switch fieldNum {
			case 1:
				h.Key = val
			case 2:
				h.Value = val
			}
		case 0:
			_, vn := binary.Uvarint(raw[i:])
			if vn <= 0 {
				return FrameHeader{}, errors.New("invalid header varint")
			}
			i += vn
		default:
			return FrameHeader{}, fmt.Errorf("unsupported header wire type %d", wireType)
		}
	}
	return h, nil
}

func appendVarintField(dst []byte, fieldNum uint64, val uint64) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|0)
	return binary.AppendUvarint(dst, val)
}

func appendBytesField(dst []byte, fieldNum uint64, data []byte) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|2)
	dst = binary.AppendUvarint(dst, uint64(len(data)))
	return append(dst, data...)
}
