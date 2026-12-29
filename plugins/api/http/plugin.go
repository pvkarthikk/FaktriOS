// Package apihttp implements the ipc.server Cordis plugin exposing authenticated
// local REST endpoints over Unix domain socket (0600) or Windows Named Pipe.
package apihttp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
)

// Plugin provides ipc.server and registers core Phase 2 REST endpoints.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "api/http" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(trustseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	authSvc, err := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if err != nil {
		return err
	}
	polSvc, err := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	if err != nil {
		return err
	}
	trustSvc, err := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	if err != nil {
		return err
	}
	auditSvc, err := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	if err != nil {
		return err
	}
	loaderSvc, err := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	if err != nil {
		return err
	}

	srv := &server{
		ctx:    ctx,
		store:  st,
		routes: map[string]routeEntry{},
	}
	srv.rebuildMuxLocked()
	srv.registerCoreRoutes(authSvc, polSvc, trustSvc, auditSvc, loaderSvc)

	if _, err := ctx.Provide(ipcseam.ServiceKey, srv); err != nil {
		return err
	}
	ctx.Effect(func() {
		_ = srv.Shutdown()
	})
	return nil
}

type routeEntry struct {
	pattern string
	policy  ipcseam.RoutePolicy
	handler http.HandlerFunc
}

type server struct {
	ctx   *cordis.Context
	store storeseam.Store

	mu     sync.RWMutex
	routes map[string]routeEntry
	mux    *http.ServeMux
	httpSv *http.Server
	ln     net.Listener
	addr   string
}

func (s *server) rebuildMuxLocked() {
	mux := http.NewServeMux()
	for _, r := range s.routes {
		entry := r
		mux.HandleFunc(entry.pattern, func(w http.ResponseWriter, req *http.Request) {
			rc := &ipcseam.RequestContext{
				Request:  req,
				Response: w,
				Policy:   entry.policy,
			}
			_, err := s.ctx.DispatchWaterfall(ipcseam.EventAPIRequest, rc, func(p any) (any, error) {
				cur := p.(*ipcseam.RequestContext)
				if !cur.Handled {
					entry.handler(cur.Response, cur.Request.WithContext(context.WithValue(cur.Request.Context(), sessionCtxKey{}, cur.Session)))
				}
				return cur, nil
			})
			if err != nil && !rc.Handled {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			}
		})
	}
	s.mux = mux
}

type sessionCtxKey struct{}

func sessionFromReq(r *http.Request) *authseam.Session {
	if v := r.Context().Value(sessionCtxKey{}); v != nil {
		if sess, ok := v.(*authseam.Session); ok {
			return sess
		}
	}
	return nil
}

func (s *server) RegisterRoute(pattern string, policy ipcseam.RoutePolicy, handler http.HandlerFunc) cordis.Disposer {
	s.mu.Lock()
	s.routes[pattern] = routeEntry{pattern: pattern, policy: policy, handler: handler}
	s.rebuildMuxLocked()
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.routes, pattern)
			s.rebuildMuxLocked()
			s.mu.Unlock()
		})
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	mux := s.mux
	s.mu.RUnlock()
	mux.ServeHTTP(w, r)
}

func (s *server) Address() string {
	return ipcAddress(s.store.HomeDir())
}

func (s *server) BaseURL() string {
	return "http://faktri.local"
}

func (s *server) NewHTTPClient() *http.Client {
	return newIPCClient(s.store.HomeDir())
}

func (s *server) Serve() error {
	if err := s.store.EnsureHome(); err != nil {
		return err
	}
	ln, addr, err := listenIPC(s.store.HomeDir())
	if err != nil {
		return err
	}
	httpSv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	s.mu.Lock()
	s.ln = ln
	s.addr = addr
	s.httpSv = httpSv
	s.mu.Unlock()

	err = httpSv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (s *server) Shutdown() error {
	s.mu.Lock()
	sv := s.httpSv
	addr := s.addr
	s.httpSv = nil
	s.ln = nil
	s.mu.Unlock()
	if sv == nil {
		return nil
	}
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := sv.Shutdown(c)
	if addr != "" && addr[0] != '\\' {
		_ = os.Remove(addr)
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *server) registerCoreRoutes(
	authSvc authseam.Service,
	polSvc policyseam.Service,
	trustSvc trustseam.Service,
	auditSvc auditseam.Service,
	loaderSvc mseam.Loader,
) {
	// Public login endpoint ONLY (S1).
	s.RegisterRoute("POST /api/v1/auth/login", ipcseam.RoutePolicy{Public: true}, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			UserID string `json:"user_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		tok, sess, err := authSvc.Login(body.UserID)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": tok, "session": sess})
	})

	s.RegisterRoute("POST /api/v1/auth/logout", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("Authorization")
		if len(tok) > 7 {
			_ = authSvc.Logout(tok[7:])
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	s.RegisterRoute("GET /api/v1/auth/me", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, sessionFromReq(r))
	})

	s.RegisterRoute("GET /api/v1/bays", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, _ *http.Request) {
		bays, err := polSvc.ListBays()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, bays)
	})

	s.RegisterRoute("POST /api/v1/bays", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator}, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Path == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
			return
		}
		lm, err := loaderSvc.LoadFile(body.Path)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		sess := sessionFromReq(r)
		rec, pending, err := polSvc.RegisterBay(sess.PrincipalID, lm)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bay": rec, "pending_approval": pending})
	})

	s.RegisterRoute("POST /api/v1/bays/{id}/trust", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator, ScopeType: "bay"}, func(w http.ResponseWriter, r *http.Request) {
		sess := sessionFromReq(r)
		st, err := trustSvc.Pin(sess.PrincipalID, r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	s.RegisterRoute("GET /api/v1/policy/approvals", ipcseam.RoutePolicy{MinRole: authseam.RoleAdmin}, func(w http.ResponseWriter, _ *http.Request) {
		list, err := polSvc.ListPending()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	s.RegisterRoute("POST /api/v1/policy/approvals/{id}/decision", ipcseam.RoutePolicy{MinRole: authseam.RoleAdmin}, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Decision string `json:"decision"`
			Note     string `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		sess := sessionFromReq(r)
		rec, err := polSvc.DecidePending(sess.PrincipalID, r.PathValue("id"), body.Decision == "approve", body.Note)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, rec)
	})

	s.RegisterRoute("GET /api/v1/audit", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, r *http.Request) {
		events, err := auditSvc.List(auditseam.Filter{
			ActorID: r.URL.Query().Get("actor"),
			Action:  r.URL.Query().Get("action"),
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, events)
	})

	s.RegisterRoute("GET /api/v1/audit/verify", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, _ *http.Request) {
		res, err := auditSvc.Verify()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	s.RegisterRoute("POST /api/v1/daemon/shutdown", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator}, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"stopping": true})
		go func() {
			time.Sleep(50 * time.Millisecond)
			_ = s.Shutdown()
		}()
	})
}
