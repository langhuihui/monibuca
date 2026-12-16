package h3

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	"testing"

	"github.com/quic-go/quic-go/quicvarint"
)

func appendFrame(typ, length uint64, payload []byte) []byte {
	buf := quicvarint.Append(nil, typ)
	buf = quicvarint.Append(buf, length)
	return append(buf, payload...)
}

func TestFrameReadRejectsOversizedPayload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		typ     uint64
		length  uint64
		maxSize uint64
	}{
		{"max varint SETTINGS", FRAME_SETTINGS, math.MaxUint64 >> 2, 8 << 10},
		{"oversized SETTINGS", FRAME_SETTINGS, 8<<10 + 1, 8 << 10},
		{"oversized HEADERS", FRAME_HEADERS, http.DefaultMaxHeaderBytes + 1, http.DefaultMaxHeaderBytes},
		{"oversized DATA", FRAME_DATA, http.DefaultMaxHeaderBytes + 1, http.DefaultMaxHeaderBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Read panicked on frame declaring %d bytes: %v", tc.length, r)
				}
			}()
			// Supply a small prefix of the declared payload so the stream has
			// not reached EOF and a single Read would report success.
			input := appendFrame(tc.typ, tc.length, []byte("partial"))
			var f Frame
			err := f.Read(bytes.NewReader(input))
			if err == nil {
				t.Fatalf("Read accepted frame declaring %d bytes, limit is %d bytes", tc.length, tc.maxSize)
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("Read tried to consume %d bytes instead of rejecting the declared length: %v", tc.length, err)
			}
			if len(f.Data) != 0 {
				t.Fatalf("rejected frame allocated %d payload bytes", len(f.Data))
			}
		})
	}
}

func TestFrameReadRejectsTruncatedPayload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{"empty payload", nil},
		{"partial payload", []byte("short")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const length = 64
			input := appendFrame(FRAME_HEADERS, length, tc.payload)
			var f Frame
			err := f.Read(bytes.NewReader(input))
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("truncated %d-byte frame: got %v, want EOF or unexpected EOF", length, err)
			}
		})
	}
}

func TestFrameReadPayloadWithinLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		typ     uint64
		payload []byte
	}{
		{"headers", FRAME_HEADERS, []byte("request headers")},
		{"max SETTINGS", FRAME_SETTINGS, make([]byte, 8<<10)},
		{"max other frame", FRAME_DATA, make([]byte, http.DefaultMaxHeaderBytes)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := appendFrame(tc.typ, uint64(len(tc.payload)), tc.payload)
			var f Frame
			if err := f.Read(bytes.NewReader(input)); err != nil {
				t.Fatal(err)
			}
			if f.Type != tc.typ || f.Length != uint64(len(tc.payload)) || !bytes.Equal(f.Data, tc.payload) {
				t.Fatalf("got type %d length %d payload %d bytes", f.Type, f.Length, len(f.Data))
			}
		})
	}
}
