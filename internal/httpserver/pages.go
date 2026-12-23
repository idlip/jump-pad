package httpserver

import (
	"bytes"
	"html/template"
	"net/http"
	"os"
	"sync"
)

// pageData is what every page template reads.
type pageData struct {
	Title          string
	Description    string
	BaseURL        string
	RedirectPrefix string
	PastePrefix    string
	TokenRequired  bool
	AdminEnabled   bool
}

// embeddedPages parses the embedded templates once.
var embeddedPages = sync.OnceValues(func() (*template.Template, error) {
	return template.ParseFS(embeddedWeb, "web/templates/*.html")
})

// pages returns the page templates. An on-disk override parses per
// request, so an edit shows without a restart.
func (s *Server) pages() (*template.Template, error) {
	if s.cfg.WebDir != "" {
		return template.ParseFS(os.DirFS(s.cfg.WebDir), "templates/*.html")
	}
	return embeddedPages()
}

// pageData fills the fields that every page shares.
func (s *Server) pageData(title, description string) pageData {
	return pageData{
		Title:          title,
		Description:    description,
		BaseURL:        s.base,
		RedirectPrefix: s.redirectPrefix,
		PastePrefix:    s.pastePrefix,
		TokenRequired:  s.cfg.AuthToken != "",
		AdminEnabled:   s.cfg.AdminToken != "",
	}
}

// render fills the named template into a buffer first, so a template
// error answers 500 instead of half a page.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	pages, err := s.pages()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var page bytes.Buffer
	if err := pages.ExecuteTemplate(&page, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page.WriteTo(w)
}

// landing serves the landing page.
func (s *Server) landing(w http.ResponseWriter, r *http.Request) {
	s.render(w, "landing", s.pageData("jump-pad, short links and pastes", "Short links and pastes over plain HTTP, from a form or from curl."))
}
