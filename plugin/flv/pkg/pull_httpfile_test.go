package flv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"m7s.live/v5"
	"m7s.live/v5/pkg/util"
)

func testFLVHeader() []byte {
	return []byte{'F', 'L', 'V', 1, 4, 0, 0, 0, 9, 0, 0, 0, 0}
}

func testTagHeader(kind byte, size int) []byte {
	return []byte{kind, byte(size >> 16), byte(size >> 8), byte(size), 0, 0, 0, 0, 0, 0, 0}
}

func testPuller(reader io.ReadCloser, audio bool) *Puller {
	p := &Puller{MaxTagSize: 1024}
	p.Context = context.Background()
	p.ReadCloser = reader
	p.PullJob.Publisher = &m7s.Publisher{}
	p.PullJob.Publisher.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	p.PullJob.Publisher.PubAudio = audio
	p.PullJob.Publisher.RingSize = util.Range[int]{20, 1024}
	return p
}

func TestPullerTagSizeLimit(t *testing.T) {
	for _, kind := range []byte{FLV_TAG_TYPE_AUDIO, FLV_TAG_TYPE_VIDEO, FLV_TAG_TYPE_SCRIPT, 99} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			data := append(testFLVHeader(), testTagHeader(kind, 1025)[:4]...)
			p := testPuller(io.NopCloser(bytes.NewReader(data)), false)
			if err := p.Run(); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
				t.Fatalf("oversized tag: got %v", err)
			}
		})
	}
	data := append(testFLVHeader(), testTagHeader(FLV_TAG_TYPE_AUDIO, 1024)...)
	p := testPuller(io.NopCloser(bytes.NewReader(data)), false)
	if err := p.Run(); !errors.Is(err, io.EOF) {
		t.Fatalf("tag at limit should reach body read, got %v", err)
	}
}

func TestPullerSkipsUnknownTagsAndPropagatesTruncation(t *testing.T) {
	data := append(testFLVHeader(), testTagHeader(99, 2)...)
	data = append(data, 1, 2, 0, 0, 0, 13)
	data = append(data, testTagHeader(FLV_TAG_TYPE_AUDIO, 1025)[:4]...)
	p := testPuller(io.NopCloser(bytes.NewReader(data)), false)
	if err := p.Run(); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("tag following unknown tag: got %v", err)
	}
	for _, kind := range []byte{FLV_TAG_TYPE_AUDIO, FLV_TAG_TYPE_VIDEO, 99} {
		data := append(testFLVHeader(), testTagHeader(kind, 2)...)
		data = append(data, 1)
		p := testPuller(io.NopCloser(bytes.NewReader(data)), false)
		if err := p.Run(); !errors.Is(err, io.EOF) {
			t.Fatalf("truncated tag %d: got %v", kind, err)
		}
	}
}

func TestPullerRenewsDeadlineForEachTag(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	p := testPuller(server, false)
	p.TagReadTimeout = 300 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := client.Write(testFLVHeader()); err != nil {
			return
		}
		for i := 0; i < 3; i++ {
			time.Sleep(150 * time.Millisecond)
			data := append(testTagHeader(99, 1), 1, 0, 0, 0, 12)
			if _, err := client.Write(data); err != nil {
				return
			}
		}
		_, _ = client.Write(testTagHeader(99, 1025)[:4])
	}()
	err := p.Run()
	server.Close()
	<-done
	if err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("complete tags followed by oversized tag: got %v", err)
	}
}

func TestPullerTagDeadlineIsNotExtendedByProgress(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	p := testPuller(server, true)
	p.TagReadTimeout = 150 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		data := append(testFLVHeader(), testTagHeader(FLV_TAG_TYPE_AUDIO, 1024)...)
		if _, err := client.Write(data); err != nil {
			return
		}

		for {
			if _, err := client.Write([]byte{1}); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	start := time.Now()
	err := p.Run()
	server.Close()
	<-done
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("incomplete tag: got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("deadline extended by progress: %v", elapsed)
	}
}

func TestPullerIncompleteHeaderDeadline(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	p := testPuller(server, false)
	p.TagReadTimeout = 100 * time.Millisecond
	go client.Write([]byte("FLV"))
	if err := p.Run(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("incomplete FLV header: got %v", err)
	}
}
