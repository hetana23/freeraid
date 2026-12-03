package access

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// Listeners runs the web UI's HTTP and HTTPS servers; ports can be opened
// and closed while the daemon runs.
type Listeners struct {
	Plain          http.Handler // HTTP (redirects to HTTPS when that is on)
	Secure         http.Handler
	GetCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	// Failed receives an error when a server stops by itself.
	Failed chan error

	mu   sync.Mutex
	open map[string]*http.Server
}

func key(secure bool, addr string) string {
	if secure {
		return "https " + addr
	}
	return "http " + addr
}

// Open starts serving on addr; a taken port is reported at once.
func (l *Listeners) Open(secure bool, addr string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := key(secure, addr)
	if _, ok := l.open[k]; ok {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: l.Plain, ReadHeaderTimeout: 10 * time.Second}
	if secure {
		srv.Handler = l.Secure
		srv.TLSConfig = &tls.Config{GetCertificate: l.GetCertificate, MinVersion: tls.VersionTLS12}
	}
	if l.open == nil {
		l.open = map[string]*http.Server{}
	}
	l.open[k] = srv
	slog.Info("web UI listening", "addr", addr, "https", secure)
	go func() {
		var err error
		if secure {
			err = srv.ServeTLS(ln, "", "")
		} else {
			err = srv.Serve(ln)
		}
		if !errors.Is(err, http.ErrServerClosed) && l.Failed != nil {
			l.Failed <- err
		}
	}()
	return nil
}

// Close stops serving on addr; requests in flight finish (in the
// background: one of them may be the request that asked for this).
func (l *Listeners) Close(secure bool, addr string) {
	l.mu.Lock()
	srv := l.open[key(secure, addr)]
	delete(l.open, key(secure, addr))
	l.mu.Unlock()
	if srv == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			_ = srv.Close()
		}
	}()
}

// Shutdown stops every server.
func (l *Listeners) Shutdown(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var errs []error
	for k, srv := range l.open {
		errs = append(errs, srv.Shutdown(ctx))
		delete(l.open, k)
	}
	return errors.Join(errs...)
}
