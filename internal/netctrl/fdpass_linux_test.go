//go:build linux

package netctrl

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFDPassServerDeliversToListener(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "tun-test.sock")

	// Создаём осиротевший файл сокета — StartFDPassServer должен его удалить,
	// чтобы слушающий клиент не упал с "address already in use".
	if err := os.WriteFile(sockPath, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale sock: %v", err)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer r.Close()

	srv, err := StartFDPassServer(sockPath, w)
	if err != nil {
		w.Close()
		t.Fatalf("StartFDPassServer: %v", err)
	}
	defer srv.Close()

	// Имитируем recvTunFD в qwdtt-client / mrtt-client: движок сам слушает сокет.
	addr, err := net.ResolveUnixAddr("unix", sockPath)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatalf("listen unix (must not be in use): %v", err)
	}
	defer ln.Close()

	_ = ln.SetDeadline(time.Now().Add(3 * time.Second))
	uc, err := ln.AcceptUnix()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer uc.Close()

	buf := make([]byte, 4)
	oob := make([]byte, syscall.CmsgSpace(4))
	_, oobn, _, _, err := uc.ReadMsgUnix(buf, oob)
	if err != nil {
		t.Fatalf("ReadMsgUnix: %v", err)
	}
	scms, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(scms) == 0 {
		t.Fatalf("ParseSocketControlMessage: %v (len=%d)", err, len(scms))
	}
	fds, err := syscall.ParseUnixRights(&scms[0])
	if err != nil || len(fds) == 0 {
		t.Fatalf("ParseUnixRights: %v (len=%d)", err, len(fds))
	}
	recvFile := os.NewFile(uintptr(fds[0]), "recv-pipe")
	defer recvFile.Close()

	if _, err := recvFile.Write([]byte("ok")); err != nil {
		t.Fatalf("write received fd: %v", err)
	}
	got := make([]byte, 2)
	if _, err := r.Read(got); err != nil || string(got) != "ok" {
		t.Fatalf("expected 'ok' from received fd, got %q (err=%v)", string(got), err)
	}
}
