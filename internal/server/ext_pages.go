package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
)

const (
	extensionPageWait   = 8 * time.Second
	extensionActionWait = 20 * time.Second
	pageQueryMax        = 16
	pageQueryValueMax   = 200
	pageValuesMax       = 32
	pageValueMax        = 2000
)

var (
	pageIDPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	pageKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

type extensionPage struct {
	extension string
	entry     extend.PageEntry
	provider  extend.PageProvider
}

func loadPages(name string, p extend.PageProvider) ([]extensionPage, error) {
	var out []extensionPage
	seen := map[string]bool{}
	for _, entry := range p.Pages() {
		if !pageIDPattern.MatchString(entry.ID) {
			return nil, fmt.Errorf("extension %s: page id %q must be lowercase letters, digits and dashes", name, entry.ID)
		}
		if seen[entry.ID] {
			return nil, fmt.Errorf("extension %s: two pages are called %q", name, entry.ID)
		}
		seen[entry.ID] = true
		if strings.TrimSpace(entry.Title) == "" {
			return nil, fmt.Errorf("extension %s: page %q has no title", name, entry.ID)
		}
		switch entry.Place {
		case extend.PlaceSettings, extend.PlaceAdmin, extend.PlaceAdminUser, extend.PlacePublic:
		default:
			return nil, fmt.Errorf("extension %s: page %q has an unknown place %q", name, entry.ID, entry.Place)
		}
		out = append(out, extensionPage{extension: name, entry: entry, provider: p})
	}
	return out, nil
}

func pagePath(p extensionPage) string {
	switch p.entry.Place {
	case extend.PlaceSettings:
		return "/settings/x/" + p.extension + "/" + p.entry.ID
	case extend.PlaceAdmin:
		return "/admin/x/" + p.extension + "/" + p.entry.ID
	case extend.PlacePublic:
		return "/pages/" + p.entry.ID
	}
	return ""
}

func checkPublicPages(pages []extensionPage) error {
	owner := map[string]string{}
	for _, p := range pages {
		if p.entry.Place != extend.PlacePublic {
			continue
		}
		if other, taken := owner[p.entry.ID]; taken {
			return fmt.Errorf("extensions %s and %s both add the public page %q", other, p.extension, p.entry.ID)
		}
		owner[p.entry.ID] = p.extension
	}
	return nil
}

func (s *Server) publicPageRefs() []api.PageRef {
	var out []api.PageRef
	for _, p := range s.ext.pages {
		if p.entry.Place == extend.PlacePublic {
			out = append(out, api.PageRef{Extension: p.extension, ID: p.entry.ID, Title: strings.TrimSpace(p.entry.Title), Place: string(p.entry.Place), Path: pagePath(p)})
		}
	}
	return out
}

func (s *Server) findPublicPage(id string) (extensionPage, bool) {
	for _, p := range s.ext.pages {
		if p.entry.Place == extend.PlacePublic && p.entry.ID == id {
			return p, true
		}
	}
	return extensionPage{}, false
}

func (s *Server) handlePublicPage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.findPublicPage(r.PathValue("page"))
	if !ok {
		writeError(w, http.StatusNotFound, "page not found")
		return
	}
	var viewer extend.User
	if principal, signedIn := s.authenticate(r); signedIn && principal.user.ID != "" && !principal.scoped() {
		viewer = extensionUser(principal.user)
	}
	s.servePage(w, r, p, viewer, "")
}

func (s *Server) pageRefs(admin bool) []api.PageRef {
	var out []api.PageRef
	for _, p := range s.ext.pages {
		if p.entry.Place == extend.PlacePublic || (p.entry.Place != extend.PlaceSettings && !admin) {
			continue
		}
		out = append(out, api.PageRef{Extension: p.extension, ID: p.entry.ID, Title: strings.TrimSpace(p.entry.Title), Place: string(p.entry.Place), Path: pagePath(p), Keywords: p.entry.Keywords})
	}
	return out
}

func (s *Server) findPage(extension, id string, place extend.Place) (extensionPage, bool) {
	for _, p := range s.ext.pages {
		if p.extension == extension && p.entry.ID == id && p.entry.Place == place {
			return p, true
		}
	}
	return extensionPage{}, false
}

func (s *Server) pageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/public/pages/{page}", s.handlePublicPage)
	mux.HandleFunc("GET /api/v1/pages/{ext}/{page}", s.auth(s.pageHandler(extend.PlaceSettings)))
	mux.HandleFunc("POST /api/v1/pages/{ext}/{page}/actions/{action}", s.auth(s.actionHandler(extend.PlaceSettings)))
	mux.HandleFunc("GET /api/v1/admin/pages/{ext}/{page}", s.adminAuth(s.pageHandler(extend.PlaceAdmin)))
	mux.HandleFunc("POST /api/v1/admin/pages/{ext}/{page}/actions/{action}", s.adminAuth(s.actionHandler(extend.PlaceAdmin)))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/pages/{ext}/{page}", s.adminAuth(s.pageHandler(extend.PlaceAdminUser)))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/pages/{ext}/{page}/actions/{action}", s.adminAuth(s.actionHandler(extend.PlaceAdminUser)))
}

func (s *Server) pageSubject(w http.ResponseWriter, r *http.Request, place extend.Place) (string, bool) {
	if place != extend.PlaceAdminUser {
		return "", true
	}
	u, ok := s.targetUser(w, r)
	if !ok {
		return "", false
	}
	auditTarget(r, "user", u.ID, u.Login)
	return u.ID, true
}

func pageQuery(r *http.Request) map[string]string {
	out := map[string]string{}
	for key, values := range r.URL.Query() {
		if len(out) == pageQueryMax {
			break
		}
		if !pageKeyPattern.MatchString(key) || len(values) == 0 || len(values[0]) > pageQueryValueMax {
			continue
		}
		out[key] = values[0]
	}
	return out
}

func (s *Server) pageHandler(place extend.Place) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.findPage(r.PathValue("ext"), r.PathValue("page"), place)
		if !ok {
			writeError(w, http.StatusNotFound, "page not found")
			return
		}
		subject, ok := s.pageSubject(w, r, place)
		if !ok {
			return
		}
		s.servePage(w, r, p, extensionUser(principalFrom(r.Context()).user), subject)
	}
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request, p extensionPage, viewer extend.User, subject string) {
	ctx, cancel := context.WithTimeout(r.Context(), extensionPageWait)
	defer cancel()
	page, err := p.provider.Page(ctx, extend.PageRequest{ID: p.entry.ID, Viewer: viewer, Subject: subject, Query: pageQuery(r)})
	if err != nil {
		var refusal *extend.Refusal
		if errors.As(err, &refusal) && strings.TrimSpace(refusal.Message) != "" {
			writeError(w, http.StatusBadGateway, strings.TrimSpace(refusal.Message))
			return
		}
		s.log.Warn("extension page failed", "extension", p.extension, "page", p.entry.ID, "err", err)
		writeError(w, http.StatusBadGateway, p.entry.Title+" is unavailable right now. Try again in a minute.")
		return
	}
	writeJSON(w, http.StatusOK, s.pageView(p, page))
}

func (s *Server) actionHandler(place extend.Place) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.findPage(r.PathValue("ext"), r.PathValue("page"), place)
		action := r.PathValue("action")
		if !ok || !pageIDPattern.MatchString(action) {
			writeError(w, http.StatusNotFound, "page not found")
			return
		}
		subject, ok := s.pageSubject(w, r, place)
		if !ok {
			return
		}
		var req api.PageActionRequest
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		values, err := pageValues(req.Values)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if n := noteFrom(r); n != nil {
			if n.kind == "" {
				n.kind, n.id = "extension", p.extension
			}
			n.details = map[string]any{"extension": p.extension, "page": p.entry.ID, "action": action}
		}
		viewer := extensionUser(principalFrom(r.Context()).user)
		ctx, cancel := context.WithTimeout(r.Context(), extensionActionWait)
		defer cancel()
		result, err := p.provider.Act(ctx, extend.ActionRequest{Page: p.entry.ID, Action: action, Viewer: viewer, Subject: subject, Values: values})
		if err != nil {
			var refusal *extend.Refusal
			if errors.As(err, &refusal) && strings.TrimSpace(refusal.Message) != "" {
				writeJSON(w, http.StatusUnprocessableEntity, api.Error{Error: strings.TrimSpace(refusal.Message), Link: s.absoluteLink(refusal.Link)})
				return
			}
			s.log.Warn("extension action failed", "extension", p.extension, "page", p.entry.ID, "action", action, "err", err)
			writeError(w, http.StatusBadGateway, "That did not work. Try again in a minute.")
			return
		}
		out := api.PageActionResult{Message: strings.TrimSpace(result.Message), Tone: pageTone(result.Tone)}
		if out.Message != "" {
			auditDetail(r, "result", out.Message)
		}
		if open := s.safeHref(result.Open); open != "" {
			out.Open = open
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func pageValues(in map[string]string) (map[string]string, error) {
	if len(in) > pageValuesMax {
		return nil, fmt.Errorf("at most %d values", pageValuesMax)
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if !pageKeyPattern.MatchString(k) {
			return nil, fmt.Errorf("value name %q is not allowed", k)
		}
		if len(v) > pageValueMax {
			return nil, fmt.Errorf("value %q is too long", k)
		}
		out[k] = v
	}
	return out, nil
}

func pageTone(t extend.Tone) string {
	switch t {
	case extend.ToneInfo, extend.ToneSuccess, extend.ToneWarning, extend.ToneError:
		return string(t)
	}
	return ""
}

func (s *Server) safeHref(href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	if strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") && !strings.Contains(href, `\`) {
		return s.cfg.BaseURL + href
	}
	if strings.HasPrefix(href, "https://") || (strings.HasPrefix(href, "http://") && strings.HasPrefix(s.cfg.BaseURL, "http://")) {
		return href
	}
	return ""
}

func pageFieldKind(k extend.FieldKind) string {
	switch k {
	case extend.FieldEmail, extend.FieldNumber:
		return string(k)
	}
	return string(extend.FieldText)
}

func (s *Server) pageView(p extensionPage, page extend.Page) api.Page {
	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = strings.TrimSpace(p.entry.Title)
	}
	out := api.Page{Extension: p.extension, ID: p.entry.ID, Title: title, Sections: []api.PageSection{}}
	for _, key := range page.ClearQuery {
		if key = strings.TrimSpace(key); key != "" {
			out.ClearQuery = append(out.ClearQuery, key)
		}
	}
	for _, sec := range page.Sections {
		view := api.PageSection{Title: strings.TrimSpace(sec.Title), Note: strings.TrimSpace(sec.Note), Tone: pageTone(sec.Tone), Text: strings.TrimSpace(sec.Text), Footnote: strings.TrimSpace(sec.Footnote)}
		for _, st := range sec.Stats {
			view.Stats = append(view.Stats, api.PageStat{Label: st.Label, Value: st.Value, Note: st.Note, Tone: pageTone(st.Tone)})
		}
		if sec.Table != nil {
			table := &api.PageTable{Columns: []api.PageColumn{}, Rows: []api.PageTableRow{}, Empty: sec.Table.Empty}
			for _, c := range sec.Table.Columns {
				table.Columns = append(table.Columns, api.PageColumn{Label: c.Label, Numeric: c.Numeric})
			}
			for _, row := range sec.Table.Rows {
				cells := append([]string{}, row.Cells...)
				for len(cells) < len(table.Columns) {
					cells = append(cells, "")
				}
				table.Rows = append(table.Rows, api.PageTableRow{Cells: cells[:len(table.Columns)], Href: s.safeHref(row.Href), Strong: row.Strong})
			}
			view.Table = table
		}
		interactive := p.entry.Place != extend.PlacePublic
		for _, c := range sec.Choices {
			choice := api.PageChoice{Title: c.Title, Detail: c.Detail, Points: c.Points, Current: c.Current}
			if a, ok := pageActionView(c.Action); ok && interactive {
				choice.Action = &a
			}
			view.Choices = append(view.Choices, choice)
		}
		for _, f := range sec.Fields {
			if !interactive || !pageKeyPattern.MatchString(f.Name) {
				continue
			}
			view.Fields = append(view.Fields, api.PageField{Name: f.Name, Label: f.Label, Kind: pageFieldKind(f.Kind), Value: f.Value, Placeholder: f.Placeholder, Required: f.Required})
		}
		for _, a := range sec.Actions {
			if v, ok := pageActionView(a); ok && interactive {
				view.Actions = append(view.Actions, v)
			}
		}
		out.Sections = append(out.Sections, view)
	}
	return out
}

func pageActionView(a extend.PageAction) (api.PageAction, bool) {
	if !pageIDPattern.MatchString(a.ID) || strings.TrimSpace(a.Label) == "" {
		return api.PageAction{}, false
	}
	values := map[string]string{}
	for k, v := range a.Values {
		if pageKeyPattern.MatchString(k) {
			values[k] = v
		}
	}
	if len(values) == 0 {
		values = nil
	}
	return api.PageAction{ID: a.ID, Label: strings.TrimSpace(a.Label), Primary: a.Primary, Danger: a.Danger, Disabled: a.Disabled, Confirm: strings.TrimSpace(a.Confirm), Values: values}, true
}
