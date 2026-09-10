package messaging

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// These tests use a silent TCP peer, not a NATS/JetStream server.
func TestConnectCancellationClosesHandshakeSocket(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cfg := messagingTestConfig()
	cfg.URLs = []string{"nats://" + listener.Addr().String()}
	cfg.ConnectTimeout = 3 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		c, err := Connect(ctx, &cfg)
		if c != nil {
			_ = c.Close()
		}
		result <- err
	}()
	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation lost: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("NATS handshake ignored cancellation")
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("canceled handshake socket was not closed: %v", err)
	}
}

func TestStartupCancellationIsDetachedFromReconnect(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := newStartupDialer(ctx, time.Second)
	defer d.detach()
	conn, err := d.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	d.detach()
	cancel()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatalf("startup cancellation closed the established socket: %v", err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := io.ReadFull(peer, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	reconnected, err := d.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("reconnect inherited canceled startup context: %v", err)
	}
	defer reconnected.Close()
	nextPeer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer nextPeer.Close()
}
