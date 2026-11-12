package network

import (
	"bufio"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestGetListenHost(t *testing.T) {
	if got := GetListenHost("127.0.0.1"); got != "127.0.0.1" {
		t.Fatalf("GetListenHost(explicit) = %q", got)
	}
	if got := GetListenHost(""); got != "::" && got != "0.0.0.0" {
		t.Fatalf("GetListenHost(empty) = %q", got)
	}
}

func TestServerEchoAndShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := NewServer(ServerConfig{
		MaxClients:      2,
		NoDelay:         true,
		KeepAlive:       true,
		ShutdownTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx, ln, func(_ context.Context, conn *net.TCPConn) error {
			_, err := io.Copy(conn, conn)
			return err
		})
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	reader := bufio.NewReader(conn)
	if _, err := conn.Write([]byte("hello\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if line != "hello\n" {
		t.Fatalf("echo = %q", line)
	}
	_ = conn.Close()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
}
