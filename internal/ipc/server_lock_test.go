package ipc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func socketInode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat sys type = %T, want *syscall.Stat_t", info.Sys())
	}
	return st.Ino
}

// TestServerListenConcurrentContention proves simultaneous launches on the same
// socket path serialize through flock: exactly one server wins, every contender
// receives ErrServerAlreadyRunning without unlinking the winner's live socket,
// and clean shutdown removes the socket and releases the lock for the next run.
func TestServerListenConcurrentContention(t *testing.T) {
	socketPath := tempSocketPath(t)

	const contenders = 16
	start := make(chan struct{})

	var winners atomic.Int32
	var alreadyRunning atomic.Int32
	var otherErrs atomic.Int32

	var winnerMu sync.Mutex
	var winnerCancel context.CancelFunc
	var winnerServeErr chan error

	var wg sync.WaitGroup
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithCancel(context.Background())
			srv := NewServer(socketPath, func(ctx context.Context, req Request) Response {
				return Response{
					Version:     ProtocolVersion,
					RequestID:   req.RequestID,
					OK:          true,
					Translation: "winner-ok",
				}
			})

			<-start
			err := srv.Listen(ctx)
			if err == nil {
				winners.Add(1)
				serveErr := make(chan error, 1)
				go func() { serveErr <- srv.Serve(ctx) }()
				winnerMu.Lock()
				winnerCancel = cancel
				winnerServeErr = serveErr
				winnerMu.Unlock()
				return
			}
			cancel()
			if errors.Is(err, ErrServerAlreadyRunning) {
				alreadyRunning.Add(1)
				return
			}
			otherErrs.Add(1)
			t.Errorf("unexpected Listen error: %v", err)
		}()
	}

	close(start)
	wg.Wait()

	if got := winners.Load(); got != 1 {
		t.Fatalf("winners = %d, want exactly 1", got)
	}
	if got := alreadyRunning.Load(); got != contenders-1 {
		t.Fatalf("ErrServerAlreadyRunning count = %d, want %d", got, contenders-1)
	}
	if got := otherErrs.Load(); got != 0 {
		t.Fatalf("unexpected error count = %d, want 0", got)
	}

	inoBefore := socketInode(t, socketPath)

	// Another contender trying while the winner is live must fail with
	// ErrServerAlreadyRunning and leave the live socket inode untouched.
	lateSrv := NewServer(socketPath, func(ctx context.Context, req Request) Response {
		return Response{Version: ProtocolVersion, OK: true}
	})
	if err := lateSrv.Listen(context.Background()); !errors.Is(err, ErrServerAlreadyRunning) {
		t.Fatalf("late Listen error = %v, want ErrServerAlreadyRunning", err)
	}
	if inoAfter := socketInode(t, socketPath); inoAfter != inoBefore {
		t.Fatalf("socket inode changed from %d to %d after contender failed", inoBefore, inoAfter)
	}

	// The winner's socket must still serve requests cleanly.
	resp, err := SendRequest(socketPath, Request{
		Version:   ProtocolVersion,
		Type:      TypeStatus,
		RequestID: "live-check",
	})
	if err != nil {
		t.Fatalf("SendRequest to winner: %v", err)
	}
	if !resp.OK || resp.Translation != "winner-ok" {
		t.Fatalf("unexpected response from winner: %+v", resp)
	}

	// Clean shutdown must return nil, remove the socket, and release the lock.
	winnerCancel()
	select {
	case err := <-winnerServeErr:
		if err != nil {
			t.Errorf("winner Serve returned error on graceful shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("winner Serve did not return after context cancellation")
	}

	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("socket file still exists after graceful shutdown: %v", err)
	}
}

// TestOldServerCloseCannotUnlinkNewServerSocket proves an exiting server's
// cleanup is idempotent and bound to its own ownership: once server 1 shuts
// down and server 2 binds the path, extra Close calls on server 1 must never
// remove server 2's socket.
func TestOldServerCloseCannotUnlinkNewServerSocket(t *testing.T) {
	socketPath := tempSocketPath(t)

	ctx1, cancel1 := context.WithCancel(context.Background())
	srv1 := NewServer(socketPath, func(ctx context.Context, req Request) Response {
		return Response{Version: ProtocolVersion, RequestID: req.RequestID, OK: true, Translation: "srv1"}
	})
	if err := srv1.Listen(ctx1); err != nil {
		t.Fatalf("srv1.Listen: %v", err)
	}
	serveErr1 := make(chan error, 1)
	go func() { serveErr1 <- srv1.Serve(ctx1) }()

	cancel1()
	select {
	case err := <-serveErr1:
		if err != nil {
			t.Fatalf("srv1.Serve shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("srv1.Serve did not exit")
	}

	// Start server 2 on the same socket path.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	srv2 := NewServer(socketPath, func(ctx context.Context, req Request) Response {
		return Response{Version: ProtocolVersion, RequestID: req.RequestID, OK: true, Translation: "srv2"}
	})
	if err := srv2.Listen(ctx2); err != nil {
		t.Fatalf("srv2.Listen after srv1 shutdown: %v", err)
	}
	serveErr2 := make(chan error, 1)
	go func() { serveErr2 <- srv2.Serve(ctx2) }()

	ino2 := socketInode(t, socketPath)

	// Extra Close/cleanup calls on the already-exited server 1 must be no-ops.
	if err := srv1.Close(); err != nil {
		t.Errorf("extra srv1.Close: %v", err)
	}
	if err := srv1.cleanup(); err != nil {
		t.Errorf("extra srv1.cleanup: %v", err)
	}

	if got := socketInode(t, socketPath); got != ino2 {
		t.Fatalf("srv2 socket inode changed from %d to %d after srv1.Close", ino2, got)
	}

	resp, err := SendRequest(socketPath, Request{
		Version:   ProtocolVersion,
		Type:      TypeStatus,
		RequestID: "srv2-check",
	})
	if err != nil {
		t.Fatalf("SendRequest to srv2: %v", err)
	}
	if !resp.OK || resp.Translation != "srv2" {
		t.Fatalf("unexpected response from srv2: %+v", resp)
	}

	cancel2()
	select {
	case err := <-serveErr2:
		if err != nil {
			t.Errorf("srv2.Serve shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("srv2.Serve did not exit")
	}
}

// TestServerListenRemovesStaleSocketWhenUnlocked proves a leftover dead socket
// file (e.g. after SIGKILL) is cleaned up once the flock is acquired.
func TestServerListenRemovesStaleSocketWhenUnlocked(t *testing.T) {
	socketPath := tempSocketPath(t)
	if err := os.WriteFile(socketPath, []byte("stale"), 0600); err != nil {
		t.Fatalf("seed stale socket: %v", err)
	}

	cancel, serveErr := startTestServer(t, socketPath, func(ctx context.Context, req Request) Response {
		return Response{Version: ProtocolVersion, RequestID: req.RequestID, OK: true}
	}, 0)

	resp, err := SendRequest(socketPath, Request{
		Version:   ProtocolVersion,
		Type:      TypeStatus,
		RequestID: "stale-recover",
	})
	if err != nil {
		t.Fatalf("SendRequest after stale recovery: %v", err)
	}
	if !resp.OK {
		t.Errorf("expected OK=true, got error=%q", resp.Error)
	}

	cancel()
	select {
	case err := <-serveErr:
		if err != nil {
			t.Errorf("Serve shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not exit")
	}
}

// TestServerListenFailureReleasesLock proves that when net.Listen fails after
// acquiring flock, the lock is released immediately so subsequent attempts do
// not get stuck with ErrServerAlreadyRunning.
func TestServerListenFailureReleasesLock(t *testing.T) {
	occupied := filepath.Join(t.TempDir(), "occupied")
	if err := os.Mkdir(occupied, 0o700); err != nil {
		t.Fatal(err)
	}
	keepFile := filepath.Join(occupied, "keep")
	if err := os.WriteFile(keepFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv1 := NewServer(occupied, func(ctx context.Context, req Request) Response {
		return Response{Version: ProtocolVersion, OK: true}
	})
	err := srv1.Listen(context.Background())
	if err == nil {
		t.Fatal("expected Listen to fail on non-empty directory")
	}
	if errors.Is(err, ErrServerAlreadyRunning) {
		t.Fatalf("expected bind error, got ErrServerAlreadyRunning")
	}

	// Remove the obstacle; a new server must acquire the lock cleanly.
	if err := os.RemoveAll(occupied); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	srv2 := NewServer(occupied, func(ctx context.Context, req Request) Response {
		return Response{Version: ProtocolVersion, RequestID: req.RequestID, OK: true}
	})
	if err := srv2.Listen(ctx2); err != nil {
		t.Fatalf("srv2.Listen failed after obstacle removed: %v", err)
	}
	serveErr2 := make(chan error, 1)
	go func() { serveErr2 <- srv2.Serve(ctx2) }()

	cancel2()
	select {
	case err := <-serveErr2:
		if err != nil {
			t.Errorf("srv2.Serve shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("srv2.Serve did not exit")
	}
}
