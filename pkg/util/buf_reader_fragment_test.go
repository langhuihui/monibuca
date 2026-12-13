package util

import (
	"bytes"
	"io"
	"testing"
)

type fragmentedReader struct {
	data     []byte
	reader   *BufReader
	maxParts int
}

func (r *fragmentedReader) Read(p []byte) (int, error) {
	r.maxParts = max(r.maxParts, len(r.reader.buf.Buffers))
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	p[0] = r.data[0]
	r.data = r.data[1:]
	return 1, nil
}

func TestBufReaderRecyclesFragmentedCopyAndSkip(t *testing.T) {
	input := bytes.Repeat([]byte{42}, 4096)
	source := &fragmentedReader{data: input}
	reader := NewBufReader(source)
	source.reader = reader
	defer reader.Recycle()

	copied := make([]byte, len(input)/2)
	if _, err := reader.Read(copied); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(copied, input[:len(copied)]) {
		t.Fatal("copied data differs from input")
	}
	if err := reader.Skip(len(input) - len(copied)); err != nil {
		t.Fatal(err)
	}
	if source.maxParts > 1 {
		t.Fatalf("retained %d consumed chunks", source.maxParts)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
}
