package webtransport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/quic-go/qpack"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/quicvarint"
	h3 "m7s.live/v5/plugin/webtransport/internal"
)

func testSession(t *testing.T) (*Session, *quic.Conn, *quic.Stream) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		NextProtos:   []string{"test-webtransport"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := quic.DialAddr(ctx, listener.Addr().String(), &tls.Config{
		RootCAs: roots, ServerName: "localhost", NextProtos: []string{"test-webtransport"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.CloseWithError(0, "") })
	server, err := listener.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.CloseWithError(0, "") })
	request, err := client.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = request.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	serverRequest, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	t.Cleanup(sessionCancel)
	return &Session{
		Stream: serverRequest, Session: server, context: sessionCtx, cancel: sessionCancel,
		responseWriter: h3.NewResponseWriter(serverRequest),
	}, client, request
}

func TestAcceptStream(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"valid", append(quicvarint.Append(nil, 0x41), 0, 'F'), true},
		{"wrong type", append(quicvarint.Append(nil, 0), 0), false},
		{"wrong session", append(quicvarint.Append(nil, 0x41), 4), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, client, _ := testSession(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			stream, err := client.OpenStreamSync(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = stream.Write(tc.data); err != nil {
				t.Fatal(err)
			}
			accepted, err := session.acceptStream(ctx)
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && err == nil {
				t.Fatal("invalid stream accepted")
			}
			if accepted != nil {
				var payload [1]byte
				if _, err := io.ReadFull(accepted, payload[:]); err != nil || payload[0] != 'F' {
					t.Fatalf("stream payload = %q, err = %v", payload, err)
				}
				accepted.CancelRead(0)
				accepted.Close()
			}
		})
	}
}

func TestAcceptStreamIncompleteHeaderDeadline(t *testing.T) {
	session, client, _ := testSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	stream, err := client.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Write(quicvarint.Append(nil, 0x41)); err != nil {
		t.Fatal(err)
	}
	if _, err = session.acceptStream(ctx); !errors.Is(err, os.ErrDeadlineExceeded) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("incomplete stream header: got %v", err)
	}
}

func TestAcceptStreamCanceledSession(t *testing.T) {
	session, client, _ := testSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := client.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Write(quicvarint.Append(nil, 0x41)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := session.acceptStream(ctx)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled session: got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled session left stream read blocked")
	}
}

func TestPushRejectsWhenBudgetIsExhausted(t *testing.T) {
	session, _, request := testSession(t)
	for range cap(pushSlots) {
		pushSlots <- struct{}{}
	}
	defer func() {
		for range cap(pushSlots) {
			<-pushSlots
		}
	}()
	req := httptest.NewRequest("CONNECT", "https://localhost/webtransport/push/test", nil)
	req.Body = session
	(&WebTransportPlugin{}).handlePush(httptest.NewRecorder(), req)
	request.SetReadDeadline(time.Now().Add(time.Second))
	reader := quicvarint.NewReader(request)
	frameType, err := quicvarint.Read(reader)
	if err != nil {
		t.Fatal(err)
	}
	length, err := quicvarint.Read(reader)
	if err != nil || frameType != h3.FRAME_HEADERS || length > 1024 {
		t.Fatalf("invalid response frame: type %d length %d error %v", frameType, length, err)
	}
	data := make([]byte, int(length))
	if _, err := io.ReadFull(reader, data); err != nil {
		t.Fatal(err)
	}
	fields, err := qpack.NewDecoder(nil).DecodeFull(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range fields {
		if field.Name == ":status" && field.Value == "503" {
			return
		}
	}
	t.Fatalf("expected 503, got %v", fields)
}
