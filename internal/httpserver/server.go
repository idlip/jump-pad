// Package httpserver assembles the route table of every feature, registers
// it, and serves the single page frontend. It is the only package that
// knows about more than one feature.
package httpserver

import (
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"jump-pad/internal/admin"
	"jump-pad/internal/api"
	"jump-pad/internal/auth"
	"jump-pad/internal/config"
	"jump-pad/internal/openapi"
	"jump-pad/internal/paste"
	"jump-pad/internal/ratelimit"
	"jump-pad/internal/redirect"
	"jump-pad/internal/session"
)

//go:embed web
var embeddedWeb embed.FS

// contentPolicy allows same origin files only. Every script and style of
// this project is a local file, so no host outside this origin is needed.
const contentPolicy = "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'"

// Server holds what every handler needs: the database, the configuration,
// and the resolved path prefixes.
type Server struct {
	db             *sql.DB
	cfg            config.Config
	base           string // base_url with no trailing slash
	redirectPrefix string
	pastePrefix    string
	limiter        *ratelimit.Limiter // nil when create_limit is 0
	loginLimiter   *ratelimit.Limiter // admin logins, always on
	sessions       *session.Store
}

// New builds a Server from cfg. An empty AuthToken leaves the create
// routes open, and an empty AdminToken removes the admin routes.
func New(db *sql.DB, cfg config.Config) *Server {
	return &Server{
		db:             db,
		cfg:            cfg,
		base:           strings.TrimSuffix(cfg.BaseURL, "/"),
		redirectPrefix: config.NormalizePrefix(cfg.RedirectPrefix),
		pastePrefix:    config.NormalizePrefix(cfg.PastePrefix),
		limiter:        newLimiter(cfg),
		loginLimiter:   ratelimit.New(loginsPerMinute, cfg.TrustedProxies),
		sessions:       session.New(sessionLifetime, maxSessions),
	}
}

// newLimiter returns the create limiter, or nil when the limit is off.
func newLimiter(cfg config.Config) *ratelimit.Limiter {
	if cfg.CreateLimit == 0 {
		return nil
	}
	return ratelimit.New(cfg.CreateLimit, cfg.TrustedProxies)
}

// RouteTable is every route this server serves. The registration below and
// cmd/apidocs both read it, so a route documents itself.
func (s *Server) RouteTable() []api.Route {
	routes := []api.Route{
		{
			Method:  "GET",
			Pattern: "/",
			Access:  api.Public,
			Summary: "Serve the landing page. A path that no other route claims gets 404 here.",
			Handler: s.rootPage,
		},
		{
			Method:  "GET",
			Pattern: paste.ViewPrefix + "{id}",
			Access:  api.Public,
			Page:    true,
			Summary: "Serve the read page of a paste: 200 with the text, 404, or 410 once it expires.",
			Params:  []api.Param{{Name: "id", Required: true, Description: "The paste id in the path."}},
			Handler: s.viewPastePage,
		},
		{
			Method:  "GET",
			Pattern: "/api/v1/openapi.json",
			Access:  api.Public,
			JSON:    true,
			Summary: "Answer with the OpenAPI 3.1 document of this server, built from this route table.",
			Handler: s.openAPI,
		},
		{
			Method:  "GET",
			Pattern: "/static/config.js",
			Access:  api.Public,
			Summary: "Answer with the resolved prefixes and the auth state as JavaScript, for the frontend.",
			Handler: s.staticConfig,
		},
		{
			Method:  "GET",
			Pattern: "/static/",
			Access:  api.Public,
			Summary: "Serve the stylesheet, the scripts, and the vendored files.",
			Handler: s.static,
		},
	}

	routes = append(routes, s.formRoutes()...)
	routes = append(routes, redirect.Routes(s.db, s.redirectPrefix, s.base)...)
	routes = append(routes, paste.Routes(s.db, s.pastePrefix, s.base)...)
	if s.cfg.AdminToken != "" {
		routes = append(routes, s.adminRoutes()...)
		routes = append(routes, s.adminFormRoutes()...)
		routes = append(routes, admin.Routes(s.db)...)
	}
	return routes
}

// Routes registers every route behind the guard its access level asks for.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	for _, route := range s.RouteTable() {
		mux.HandleFunc(fmt.Sprintf("%s %s", route.Method, route.Pattern), s.guard(route))
	}
	return withSecurityHeaders(mux)
}

// guard wraps one handler with the create limit when the route counts
// toward it, and with the check that its access level asks for. The limit
// runs first, so a wrong token also uses up a try.
func (s *Server) guard(route api.Route) http.HandlerFunc {
	handler := s.checkAccess(route)
	if route.Limited && s.limiter != nil {
		return s.limiter.Wrap(handler, s.errorWriter(route))
	}
	return handler
}

// checkAccess wraps one handler with the check that its access level asks
// for.
func (s *Server) checkAccess(route api.Route) http.HandlerFunc {
	if route.Page {
		return s.pageGuard(route.Handler)
	}
	switch route.Access {
	case api.CreateToken:
		if route.JSON {
			return auth.RequireTokenHeader(s.cfg.AuthToken, route.Handler)
		}
		return auth.RequireToken(s.cfg.AuthToken, route.Handler)
	case api.AdminToken:
		return auth.RequireAdmin(s.cfg.AdminToken, withNoStore(route.Handler))
	}
	return route.Handler
}

// errorWriter picks the error shape of a route: JSON for a JSON route, an
// HTML page for a page, and plain text for a route that curl reads.
func (s *Server) errorWriter(route api.Route) func(http.ResponseWriter, error) {
	if route.Page {
		return s.pageError
	}
	if route.JSON {
		return api.WriteError
	}
	return api.WritePlainError
}

// withSecurityHeaders sets the headers that every answer carries.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", contentPolicy)
		next.ServeHTTP(w, r)
	})
}

// withNoStore keeps an admin answer out of the browser cache, so a shared
// browser holds no copy of the rows.
func withNoStore(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	}
}

// pageRoute describes one route that serves the single page shell.
func (s *Server) pageRoute(pattern, summary string) api.Route {
	return api.Route{Method: "GET", Pattern: pattern, Access: api.Public, Summary: summary, Handler: s.page}
}

// frontend returns the on-disk override when one is configured, and the
// embedded default otherwise. It resolves per request, so an override
// takes effect without a restart.
func (s *Server) frontend() (fs.FS, error) {
	if s.cfg.WebDir != "" {
		return os.DirFS(s.cfg.WebDir), nil
	}
	return fs.Sub(embeddedWeb, "web")
}

// rootPage serves the landing page. The "/" pattern also matches every
// path that no other route claims, and those get 404 instead of the page
// shell, so a probe of a route that does not exist gets a true answer.
func (s *Server) rootPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	s.landing(w, r)
}

// page serves index.html. The client side script picks the section from
// the path.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	files, err := s.frontend()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.ServeFileFS(w, r, files, "index.html")
}

// static serves everything under static/.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	files, err := s.frontend()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	staticFiles, err := fs.Sub(files, "static")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.StripPrefix("/static/", http.FileServerFS(staticFiles)).ServeHTTP(w, r)
}

// openAPI answers with the OpenAPI document. It reads the route table per
// request, so the admin routes appear only when they exist.
func (s *Server) openAPI(w http.ResponseWriter, r *http.Request) {
	api.WriteJSON(w, http.StatusOK, openapi.Document(s.RouteTable(), s.base, s.cfg.AuthToken != ""))
}

// staticConfig tells the frontend the resolved prefixes and which tokens
// the server asks for, so the page builds correct links and hides the
// fields that have nothing to fill.
func (s *Server) staticConfig(w http.ResponseWriter, r *http.Request) {
	settings, _ := json.Marshal(map[string]any{
		"redirectPrefix": s.redirectPrefix,
		"pastePrefix":    s.pastePrefix,
		"authRequired":   s.cfg.AuthToken != "",
		"adminEnabled":   s.cfg.AdminToken != "",
	})
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	fmt.Fprintf(w, "window.JUMPPAD_CONFIG = %s;\n", settings)
}
