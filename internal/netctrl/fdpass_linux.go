//go:build linux

package netctrl

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// FDPassServer слушает Unix-сокет (-tun-fd-sock) и передаёт подключившемуся
// движку открытый дескриптор TUN через SCM_RIGHTS.
type FDPassServer struct {
	sockPath string
	ln       *net.UnixListener
	tunFile  *os.File
	done     chan struct{}
}

func StartFDPassServer(sockPath string, tunFile *os.File) (*FDPassServer, error) {
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, err
	}
	_ = os.Remove(sockPath)

	addr, err := net.ResolveUnixAddr("unix", sockPath)
	if err != nil {
		return nil, err
	}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)

	s := &FDPassServer{
		sockPath: sockPath,
		ln:       ln,
		tunFile:  tunFile,
		done:     make(chan struct{}),
	}
	go s.serve()
	return s, nil
}

func (s *FDPassServer) serve() {
	defer close(s.done)
	rights := syscall.UnixRights(int(s.tunFile.Fd()))
	for {
		conn, err := s.ln.AcceptUnix()
		if err != nil {
			return
		}
		_, _, _ = conn.WriteMsgUnix([]byte{1}, rights, nil)
		_ = conn.Close()
	}
}

func (s *FDPassServer) Close() {
	_ = s.ln.Close()
	<-s.done
	_ = os.Remove(s.sockPath)
	if s.tunFile != nil {
		_ = s.tunFile.Close()
	}
}
