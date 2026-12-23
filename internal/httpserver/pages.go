package httpserver

import (
	"bytes"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/auth"
	"jump-pad/internal/paste"
	"jump-pad/internal/redirect"
)

// pageData is what every page template reads.
type pageData struct {
	Title          string
	Description    string
	BaseURL        string
	RedirectPrefix string
	PastePrefix    string
	LinkStart      string // the start of every short link as people read it, such as jp.example/
	TokenRequired  bool
	AdminEnabled   bool
	Highlight      bool // loads highlight.js, on the read page only
}

// viewPage is what the read page of a paste reads: the paste, or the
// status that took its place.
type viewPage struct {
	pageData
	Paste      paste.Paste
	ID         string
	RawURL     string
	Created    bool
	Status     int
	StatusText string
	Error      string
}

// formPage is what a create form reads: the values sent, the error of the
// last try, and the name of the link a create made.
type formPage struct {
	pageData
	Values        url.Values
	Expiry        string
	Status        int
	StatusText    string
	Error         string
	Created       string
	ExpiryOptions []option
	Languages     []option
}

// option is one entry of a select.
type option struct{ Value, Label string }

// expiryOptions are the expiry choices of both forms.
var expiryOptions = []option{{"", "forever"}, {"1d", "1 day"}, {"1w", "1 week"}, {"30d", "30 days"}}

// defaultExpiry is the expiry a fresh form selects.
const defaultExpiry = "1w"

// languages are the highlighting choices of the paste form.
var languages = []option{
	{"", "plaintext"},
	{"auto", "auto-detect"},
	{"javascript", "JavaScript"},
	{"python", "Python"},
	{"go", "Go"},
	{"nim", "Nim"},
	{"bash", "Shell"},
	{"json", "JSON"},
	{"html", "HTML"},
	{"css", "CSS"},
	{"c", "C"},
	{"cpp", "C++"},
	{"rust", "Rust"},
	{"sql", "SQL"},
	{"markdown", "Markdown"},
	{"yaml", "YAML"},
}

// formParams are the fields that both create forms send besides their own.
var formParams = []api.Param{
	{Name: "expiry", Description: "A choice from the expiry select."},
	{Name: "expiry_date", Description: "A date that takes the place of the expiry choice."},
	{Name: "timezone", Description: "The zone of the browser, filled by a script."},
	{Name: "token", Description: "The create token, when auth_token is set."},
}

// embeddedPages parses the embedded templates once.
var embeddedPages = sync.OnceValues(func() (*template.Template, error) {
	return template.ParseFS(embeddedWeb, "web/templates/*.html")
})

// formRoutes are the create forms: a GET that shows one, and a POST that
// creates and then redirects, so a reload does not post twice.
func (s *Server) formRoutes() []api.Route {
	return []api.Route{{
		Method: "GET", Pattern: "/new-redirect", Access: api.Public, Page: true,
		Summary: "Serve the link form, and the link just made when the created parameter names it.",
		Handler: s.newRedirectPage,
	}, {
		Method: "POST", Pattern: "/new-redirect", Access: api.CreateToken, Limited: true, Page: true, Status: http.StatusSeeOther,
		Summary: "Create a link from the form, then answer 303 to the form with the link.",
		Params:  append([]api.Param{{Name: "slug", Required: true, Description: "Wanted short name."}, {Name: "target_url", Required: true, Description: "Full http or https URL."}}, formParams...),
		Handler: api.LimitBody(4096, s.createRedirectPage),
	}, {
		Method: "GET", Pattern: "/new-paste", Access: api.Public, Page: true,
		Summary: "Serve the paste form.",
		Handler: s.newPastePage,
	}, {
		Method: "POST", Pattern: "/new-paste", Access: api.CreateToken, Limited: true, Page: true, Status: http.StatusSeeOther,
		Summary: "Store a paste from the form, then answer 303 to its read page.",
		Params:  append([]api.Param{{Name: "content", Required: true, Description: "The text to store."}, {Name: "slug", Description: "Wanted id."}, {Name: "language", Description: "Language hint for highlighting."}}, formParams...),
		Handler: api.LimitBody(paste.MaxBytes+4096, s.createPastePage),
	}}
}

// newRedirectPage serves the link form. A created parameter that names a
// real link shows that link above the form.
func (s *Server) newRedirectPage(w http.ResponseWriter, r *http.Request) {
	page := s.formPage("New link", nil, nil)
	if created := r.URL.Query().Get("created"); created != "" {
		if one, err := redirect.Get(s.db, created); err == nil {
			page.Created = one.Slug
		}
	}
	s.render(w, http.StatusOK, "new-redirect", page)
}

// createRedirectPage creates a link from the form. An error shows the form
// again, with the values sent and the reason.
func (s *Server) createRedirectPage(w http.ResponseWriter, r *http.Request) {
	var in redirect.Input
	err := s.readForm(r, &in)
	if err == nil {
		in.Expiry = pickedExpiry(r, in.Expiry)
		var slug string
		if slug, err = redirect.Create(s.db, in, time.Now()); err == nil {
			http.Redirect(w, r, "/new-redirect?created="+url.QueryEscape(slug), http.StatusSeeOther)
			return
		}
	}
	s.render(w, api.StatusFor(err), "new-redirect", s.formPage("New link", r.PostForm, err))
}

// newPastePage serves the paste form.
func (s *Server) newPastePage(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "new-paste", s.formPage("New paste", nil, nil))
}

// createPastePage stores a paste from the form and sends the visitor to
// its read page.
func (s *Server) createPastePage(w http.ResponseWriter, r *http.Request) {
	var in paste.Input
	err := s.readForm(r, &in)
	if err == nil {
		in.Expiry = pickedExpiry(r, in.Expiry)
		var id string
		if id, err = paste.Create(s.db, in, time.Now()); err == nil {
			http.Redirect(w, r, paste.ViewPrefix+url.PathEscape(id)+"?created=1", http.StatusSeeOther)
			return
		}
	}
	s.render(w, api.StatusFor(err), "new-paste", s.formPage("New paste", r.PostForm, err))
}

// viewPastePage serves the read page of a paste. An expired paste answers
// 410 and a missing one 404, as a page, and neither shows any content.
func (s *Server) viewPastePage(w http.ResponseWriter, r *http.Request) {
	one, err := paste.Lookup(s.db, r.PathValue("id"), time.Now(), r.Method != http.MethodHead)
	page := viewPage{
		pageData: s.pageData("Paste "+r.PathValue("id")+", jump-pad", "A paste on jump-pad, also readable as raw text with curl."),
		Paste:    one,
		ID:       r.PathValue("id"),
		RawURL:   s.base + s.pastePrefix + url.PathEscape(r.PathValue("id")),
		Created:  r.URL.Query().Has("created"),
		Status:   api.StatusFor(err),
	}
	page.StatusText = http.StatusText(page.Status)
	if err != nil {
		page.Error = err.Error()
	} else {
		page.ID = one.ID
		page.RawURL = s.base + s.pastePrefix + url.PathEscape(one.ID)
		page.Highlight = true
	}
	s.render(w, page.Status, "view", page)
}

// readForm decodes a form post and checks its create token. The token is a
// form field, because a form cannot send a header, and it is read after the
// body limit.
func (s *Server) readForm(r *http.Request, in any) error {
	if err := api.Decode(r, in); err != nil {
		return err
	}
	if s.cfg.AuthToken != "" && !auth.Equal(r.PostFormValue("token"), s.cfg.AuthToken) {
		return api.ErrUnauthorized
	}
	return nil
}

// pickedExpiry lets a picked date take the place of the expiry choice.
func pickedExpiry(r *http.Request, choice string) string {
	if date := r.PostFormValue("expiry_date"); date != "" {
		return date
	}
	return choice
}

// formPage fills a create form: empty with the default expiry, or with the
// values of a post that failed and its reason.
func (s *Server) formPage(title string, values url.Values, err error) formPage {
	page := formPage{
		pageData:      s.pageData(title+", jump-pad", "Create on jump-pad, from this form or from curl."),
		Values:        values,
		Expiry:        defaultExpiry,
		ExpiryOptions: expiryOptions,
		Languages:     languages,
	}
	if values != nil {
		page.Expiry = values.Get("expiry")
	}
	if err != nil {
		page.Status = api.StatusFor(err)
		page.StatusText = http.StatusText(page.Status)
		page.Error = err.Error()
	}
	return page
}

// pageGuard refuses a form post from another site with the built-in check
// of net/http. A safe method such as GET always passes. A form posted from
// a page of this server passes too.
func (s *Server) pageGuard(h http.HandlerFunc) http.HandlerFunc {
	crossOrigin := http.NewCrossOriginProtection()
	return func(w http.ResponseWriter, r *http.Request) {
		if err := crossOrigin.Check(r); err != nil {
			s.pageError(w, api.ErrCrossOrigin)
			return
		}
		h(w, r)
	}
}

// pageError answers a refusal as a page, such as a post from another site
// or one over the create limit.
func (s *Server) pageError(w http.ResponseWriter, err error) {
	page := s.formPage(http.StatusText(api.StatusFor(err)), nil, err)
	s.render(w, page.Status, "error", page)
}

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
	_, host, _ := strings.Cut(s.base, "://")
	return pageData{
		Title:          title,
		Description:    description,
		BaseURL:        s.base,
		RedirectPrefix: s.redirectPrefix,
		PastePrefix:    s.pastePrefix,
		LinkStart:      host + s.redirectPrefix,
		TokenRequired:  s.cfg.AuthToken != "",
		AdminEnabled:   s.cfg.AdminToken != "",
	}
}

// render fills the named template into a buffer first, so a template
// error answers 500 instead of half a page.
func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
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
	w.WriteHeader(status)
	page.WriteTo(w)
}

// landing serves the landing page, which carries the link form.
func (s *Server) landing(w http.ResponseWriter, r *http.Request) {
	page := s.formPage("", nil, nil)
	page.Title = "jump-pad, short links and pastes"
	page.Description = "Give a long link a short name, or share some text."
	s.render(w, http.StatusOK, "landing", page)
}
