package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/fredrir/dot-agents/internal/gen/dotagents/v1/dotagentsv1connect"
	"github.com/fredrir/dot-agents/internal/paths"
)

const (
	socketMode      = 0o600
	readHeaderLimit = 10 * time.Second
	drainTimeout    = 5 * time.Second
)

type Server struct {
	http     *http.Server
	listener net.Listener
	path     string
}

// Listen binds handler to an AF_UNIX socket at path. The parent directory is
// created and tightened to 0700: os.MkdirAll leaves an existing "<home>/run"
// directory's mode alone, and the socket is only as private as its directory.
func Listen(path string, handler *Handler) (*Server, error) {
	if err := paths.Ensure(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("socket dir: %w", err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("remove stale socket: %w", err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", path, err)
	}
	if err := protectSocket(path); err != nil {
		return nil, errors.Join(fmt.Errorf("chmod socket: %w", err), listener.Close())
	}
	mux := http.NewServeMux()
	route, served := dotagentsv1connect.NewKernelServiceHandler(handler)
	mux.Handle(route, served)
	return &Server{
		http:     &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderLimit},
		listener: listener,
		path:     path,
	}, nil
}

func (s *Server) Serve() error {
	if err := s.http.Serve(s.listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

func (s *Server) Close(ctx context.Context) error {
	drain, cancel := context.WithTimeout(ctx, drainTimeout)
	defer cancel()
	err := s.http.Shutdown(drain)
	if errors.Is(err, context.DeadlineExceeded) {
		err = s.http.Close()
	}
	removeErr := os.Remove(s.path)
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(err, removeErr)
}
