package server

import (
	"context"
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/Tanq16/kamui/internal/blocklist"
	"github.com/Tanq16/kamui/internal/cache"
	"github.com/Tanq16/kamui/internal/config"
	"github.com/Tanq16/kamui/internal/filter"
	"github.com/Tanq16/kamui/internal/store"
	"github.com/Tanq16/kamui/internal/upstream"
)

//go:embed static
var staticFiles embed.FS

const maxBody = 8 << 20

type Deps struct {
	Version  string
	Config   *config.Manager
	Lists    *blocklist.Manager
	Filter   *filter.Filter
	Cache    *cache.Cache
	Upstream *upstream.Resolver
	Store    *store.Store
}

type Server struct {
	ctx    context.Context
	addr   string
	d      Deps
	mux    *http.ServeMux
	srv    *http.Server
	assets map[string]func() (*asset, error)
	events *events
	kick   chan struct{}
}

func New(ctx context.Context, addr string, d Deps) *Server {
	s := &Server{ctx: ctx, addr: addr, d: d, mux: http.NewServeMux(), events: newEvents(), kick: make(chan struct{}, 1)}
	s.srv = &http.Server{Addr: addr, Handler: s.knownHost(s.mux), ReadHeaderTimeout: 10 * time.Second}
	s.srv.RegisterOnShutdown(s.events.Close)
	return s
}

func (s *Server) Setup() error {
	staticFS, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return err
	}
	if s.assets, err = loadAssets(staticFS); err != nil {
		return err
	}
	s.mux.HandleFunc("GET /static/", s.handleStatic)
	s.mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		http.ServeFileFS(w, r, staticFS, "sw.js")
	})
	s.mux.HandleFunc("/", s.handleIndex)

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusForbidden, "cross-origin request rejected")
	}))
	mutate := func(h http.HandlerFunc) http.Handler {
		return cop.Handler(requireJSON(h))
	}

	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not found")
	})
	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.Handle("PUT /api/blocking", mutate(s.handleBlocking))
	s.mux.HandleFunc("GET /api/stats", s.handleStats)
	s.mux.HandleFunc("GET /api/stats/clients", s.handleStatsClients)
	s.mux.HandleFunc("GET /api/querylog", s.handleQueryLog)
	s.mux.HandleFunc("GET /api/querylog/export", s.handleQueryLogExport)

	s.mux.HandleFunc("GET /api/lists", s.handleLists)
	s.mux.Handle("POST /api/lists", mutate(s.handleListAdd))
	s.mux.Handle("PATCH /api/lists/{id}", mutate(s.handleListPatch))
	s.mux.Handle("DELETE /api/lists/{id}", mutate(s.handleListDelete))
	s.mux.Handle("POST /api/lists/refresh", mutate(s.handleListsRefresh))
	s.mux.Handle("POST /api/lists/{id}/refresh", mutate(s.handleListRefresh))

	s.mux.HandleFunc("GET /api/rules/{kind}", s.handleRules)
	s.mux.Handle("POST /api/rules/{kind}", mutate(s.handleRuleAdd))
	s.mux.Handle("DELETE /api/rules/{kind}/{id}", mutate(s.handleRuleDelete))

	s.mux.HandleFunc("GET /api/rewrites", s.handleRewrites)
	s.mux.Handle("POST /api/rewrites", mutate(s.handleRewriteAdd))
	s.mux.Handle("DELETE /api/rewrites/{id}", mutate(s.handleRewriteDelete))

	s.mux.HandleFunc("GET /api/test", s.handleTest)
	s.mux.HandleFunc("GET /api/settings", s.handleSettings)
	s.mux.Handle("PUT /api/settings", mutate(s.handleSettingsPut))
	s.mux.Handle("POST /api/cache/flush", mutate(s.handleCacheFlush))
	s.mux.HandleFunc("GET /api/config/export", s.handleExport)
	s.mux.Handle("POST /api/config/import", mutate(s.handleImport))
	return nil
}

func (s *Server) Run() error {
	slog.Info("listening", "addr", s.addr)
	if err := s.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}

func (s *Server) knownHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		if !s.allowedHost(r.Host) {
			writeError(w, r, http.StatusForbidden, "unknown host")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowedHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
	}
	host = filter.Normalize(host)
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "localhost" {
		return true
	}
	if _, ok := s.d.Filter.Rewrite(host); ok {
		return true
	}
	_, ok := s.d.Filter.LocalDomain(host)
	return ok
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func requireJSON(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mt != "application/json" {
				writeError(w, r, http.StatusUnsupportedMediaType, "request body must be application/json")
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next(w, r)
	})
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("failed to encode response", "err", err)
		http.Error(w, "failed to encode response", http.StatusInternalServerError)
		return
	}
	writeBody(w, r, status, "application/json", data)
}

func writeBody(w http.ResponseWriter, r *http.Request, status int, contentType string, data []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Add("Vary", "Accept-Encoding")
	if len(data) >= 1<<10 && acceptsGzip(r) {
		data = gzipped(data)
		h.Set("Content-Encoding", "gzip")
	}
	w.WriteHeader(status)
	w.Write(data)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	writeJSON(w, r, status, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.UnmarshalRead(r.Body, v); err != nil {
		writeError(w, r, http.StatusBadRequest, fmt.Sprintf("invalid JSON body: %v", err))
		return false
	}
	return true
}

func badRequest(w http.ResponseWriter, r *http.Request, err error) {
	writeError(w, r, http.StatusBadRequest, err.Error())
}
