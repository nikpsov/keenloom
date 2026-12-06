//go:build !linux

package netctrl

import (
	"errors"
	"os"
)

type FDPassServer struct{}

func StartFDPassServer(_ string, _ *os.File) (*FDPassServer, error) {
	return nil, errors.New("SCM_RIGHTS FD passing is only supported on Linux")
}

func (s *FDPassServer) Close() {}
