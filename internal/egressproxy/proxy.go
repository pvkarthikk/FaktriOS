// Package egressproxy provides a real forward HTTP and HTTPS CONNECT proxy
// enforcing per-stage-role host/port egress allowlists and N1 loopback blocks (K1, R2).
package egressproxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CheckFunc returns a non-nil error if egress to host:port is denied.
type CheckFunc func(host string, port int) error

// Server is an HTTP + HTTPS CONNECT forward proxy that gates every outbound request via CheckFunc.
type Server struct {
	ln        net.Listener
	srv       *http.Server
	transport *http.Transport
	check     CheckFunc
	allowed   atomic.Int64
	denied    atomic.Int64
	closeOnce sync.Once
	done      chan struct{}
}

// New starts a forward proxy listening on bindAddr (e.g. "127.0.0.1:0" or "0.0.0.0:0").
func New(bindAddr string, check CheckFunc) (*Server, error) {
	if bindAddr == "" {
		bindAddr = "127.0.0.1:0"
	}
	if check == nil {
		check = func(host string, port int) error {
			return fmt.Errorf("egress denied for %s:%d", host, port)
		}
	}
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return nil, fmt.Errorf("egressproxy listen %q: %w", bindAddr, err)
	}
	s := &Server{
		ln:    ln,
		check: check,
		transport: &http.Transport{
			Proxy:                 nil, // Never loop back through process HTTP_PROXY.
			ForceAttemptHTTP2:     false,
			ResponseHeaderTimeout: 30 * time.Second,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
		done: make(chan struct{}),
	}
	s.srv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		defer close(s.done)
		_ = s.srv.Serve(ln)
	}()
	return s, nil
}

// Addr returns the listening host:port.
func (s *Server) Addr() string {
	return s.ln.Addr().String()
}

// Port returns the listening TCP port.
func (s *Server) Port() int {
	if ta, ok := s.ln.Addr().(*net.TCPAddr); ok {
		return ta.Port
	}
	_, p, err := net.SplitHostPort(s.Addr())
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// URL returns the http:// URL clients should set in HTTP_PROXY/HTTPS_PROXY.
func (s *Server) URL() string {
	host, port, err := net.SplitHostPort(s.Addr())
	if err != nil {
		return "http://" + s.Addr()
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// AllowedCount returns the number of requests permitted by the policy check.
func (s *Server) AllowedCount() int64 { return s.allowed.Load() }

// DeniedCount returns the number of requests blocked by the policy check.
func (s *Server) DeniedCount() int64 { return s.denied.Load() }

// Close shuts down the proxy server and waits for the accept loop to exit cleanly.
func (s *Server) Close() error {
	var retErr error
	s.closeOnce.Do(func() {
		s.transport.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.srv.Shutdown(ctx); err != nil {
			retErr = s.srv.Close()
		}
		_ = s.ln.Close()
		<-s.done
	})
	return retErr
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.handleConnect(w, r)
		return
	}
	s.handleHTTP(w, r)
}

func parseHostPort(rawHost string, defaultPort int) (string, int) {
	rawHost = strings.TrimSpace(rawHost)
	if h, p, err := net.SplitHostPort(rawHost); err == nil {
		port, err := strconv.Atoi(p)
		if err != nil || port <= 0 {
			port = defaultPort
		}
		return strings.Trim(h, "[]"), port
	}
	return strings.Trim(rawHost, "[]"), defaultPort
}

func (s *Server) writeDenied(w http.ResponseWriter, err error) {
	s.denied.Add(1)
	w.Header().Set("X-Faktri-Egress", "blocked")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(w, err.Error()+"\n")
}

func (s *Server) handleHTTP(w http.ResponseWriter, r *http.Request) {
	targetHost := r.URL.Host
	if targetHost == "" {
		targetHost = r.Host
	}
	defaultPort := 80
	if strings.EqualFold(r.URL.Scheme, "https") {
		defaultPort = 443
	}
	host, port := parseHostPort(targetHost, defaultPort)
	if err := s.check(host, port); err != nil {
		s.writeDenied(w, err)
		return
	}
	s.allowed.Add(1)

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	if outReq.URL.Scheme == "" {
		outReq.URL.Scheme = "http"
	}
	if outReq.URL.Host == "" {
		outReq.URL.Host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	removeHopByHop(outReq.Header)

	resp, err := s.transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "egressproxy upstream error: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	removeHopByHop(resp.Header)
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	host, port := parseHostPort(r.Host, 443)
	if err := s.check(host, port); err != nil {
		s.writeDenied(w, err)
		return
	}
	s.allowed.Add(1)

	upstream, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 10*time.Second)
	if err != nil {
		http.Error(w, "egressproxy dial failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "egressproxy hijacking unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, bufRW, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	go func() {
		defer func() {
			_ = upstream.Close()
			_ = clientConn.Close()
		}()
		_, _ = io.Copy(upstream, bufRW)
	}()
	go func() {
		defer func() {
			_ = upstream.Close()
			_ = clientConn.Close()
		}()
		_, _ = io.Copy(clientConn, upstream)
	}()
}

var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailers",
	"Transfer-Encoding",
	"Upgrade",
	"Proxy-Connection",
}

func removeHopByHop(h http.Header) {
	for _, k := range hopByHopHeaders {
		h.Del(k)
	}
}
