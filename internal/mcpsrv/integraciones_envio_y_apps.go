package mcpsrv

// Lo de integraciones que solo estaba en `jh`: el envío a un git externo (`jh envio-git ver|reintentar`, …/push-mirror) y las
// aplicaciones (`jh aplicaciones`, `aplicacion ver|uso`, `aplicaciones-mias`, `aplicaciones-de`). Apagar el envío, instalar o
// quitar una aplicación no tienen herramienta: son de una persona.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type pushMirrorInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Retry   bool   `json:"retry,omitempty" jsonschema:"true: envía ya al repositorio externo, sin esperar; uno parado lo reanuda una persona en la web"`
}

type listAppsInput struct {
	Query    string `json:"query,omitempty" jsonschema:"buscar en el directorio"`
	Category string `json:"category,omitempty" jsonschema:"categoría del directorio"`
	App      string `json:"app,omitempty" jsonschema:"identificador de una aplicación: su ficha, con los permisos que pide"`
	Usage    bool   `json:"usage,omitempty" jsonschema:"con app tuya: cuánto usan la API sus usuarios, sin decir quiénes son"`
	Days     int    `json:"days,omitempty" jsonschema:"con usage: de cuántos días"`
	Mine     bool   `json:"mine,omitempty" jsonschema:"en vez del directorio, las que autorizó tu cuenta"`
	Org      string `json:"org,omitempty" jsonschema:"en vez del directorio, las de la organización (solo una persona dueña)"`
	cursorInput
	textInput
}

func registerPushMirrorAndApps(srv *mcp.Server, s *session) {
	add(srv, "push_mirror", "Envío a un git externo", "Estado del envío del proyecto a un repositorio git externo: último cambio enviado, último error, próximo reintento y etiquetas de versión sin poner con su porqué; con retry, lo envía ya. Pide project.settings.", false, s.pushMirror)
	add(srv, "list_apps", "Aplicaciones", "El directorio de aplicaciones, la ficha o el uso de una (app), las de tu cuenta (mine) o las de una organización (org). Instalarlas o quitarlas es en la web.", true, s.listApps)
}

func (s *session) pushMirror(ctx context.Context, in pushMirrorInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/push-mirror"
	if in.Retry {
		if err := s.post(ctx, base+"/retry", nil, nil); err != nil {
			return "", err
		}
		return s.dice("Pedido el envío. Mira cómo fue con push_mirror sin retry."), nil
	}
	var m struct {
		Configured        bool       `json:"configured"`
		Available         bool       `json:"available"`
		URL               string     `json:"url"`
		Branch            string     `json:"branch"`
		Status            string     `json:"status"`
		Reason            string     `json:"reason"`
		LastChange        int64      `json:"last_change"`
		LastSentAt        *time.Time `json:"last_sent_at"`
		LastError         string     `json:"last_error"`
		UnavailableReason string     `json:"unavailable_reason"`
		Sending           bool       `json:"sending"`
		Notice            string     `json:"notice"`
		NextRetryAt       *time.Time `json:"next_retry_at"`
		LastCommit        string     `json:"last_commit"`
		SkippedTags       []struct {
			Tag     string `json:"tag"`
			Message string `json:"message"`
		} `json:"skipped_tags"`
		SkippedTagsMore int `json:"skipped_tags_more"`
	}
	if err := s.get(ctx, base, &m); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if !m.Configured {
		if m.Available {
			return s.dice("No hay envío a git. Lo configura una persona en la web, en los ajustes del proyecto."), nil
		}
		t.line("%s", s.dice("No hay envío a git, y aquí no se puede configurar."))
		if m.UnavailableReason != "" {
			t.line("%s", t.inline(m.UnavailableReason, 500))
		}
		return t.finish(), nil
	}
	state := s.dice("activo")
	switch {
	case m.Status == "paused":
		state = s.dice("parado: ") + t.inline(m.Reason, 300)
	case m.Sending:
		state = s.dice("enviando")
	}
	t.line(s.dice("%s · rama %s · %s"), t.inline(m.URL, 300), t.inline(m.Branch, 100), state)
	if m.LastSentAt != nil {
		t.line(s.dice("Último envío: @%d, %s."), m.LastChange, day(*m.LastSentAt))
	} else {
		t.line("%s", s.dice("Todavía no se ha enviado nada."))
	}
	for _, l := range []string{m.UnavailableReason, m.Notice} {
		if l != "" {
			t.line("%s", t.inline(l, 500))
		}
	}
	if m.LastError != "" {
		t.line(s.dice("Último error: %s"), t.inline(m.LastError, 500))
	}
	if m.NextRetryAt != nil {
		t.line(s.dice("Próximo intento automático: %s."), day(*m.NextRetryAt))
	}
	if m.LastCommit != "" {
		t.line(s.dice("Último commit enviado: %s"), t.inline(m.LastCommit, 80))
	}
	if len(m.SkippedTags) > 0 {
		t.line("%s", s.dice("Etiquetas de versión sin poner en el destino:"))
		for _, x := range m.SkippedTags {
			t.line("- %s: %s", t.inline(x.Tag, 200), t.inline(x.Message, 500))
		}
		if m.SkippedTagsMore > 0 {
			t.line(s.dice("Y %d más."), m.SkippedTagsMore)
		}
	}
	return t.finish(), nil
}

// appCardOut es una aplicación del directorio.
type appCardOut struct {
	ClientID    string `json:"client_id"`
	Name        string `json:"name"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Homepage    string `json:"homepage_url"`
	Privacy     string `json:"privacy_url"`
	Scopes      []struct {
		Scope  string `json:"scope"`
		Label  string `json:"label"`
		Reason string `json:"reason"`
	} `json:"scopes"`
}

func (s *session) listApps(ctx context.Context, in listAppsInput) (string, error) {
	switch {
	case in.App != "":
		if strings.ContainsAny(in.App, "/?#%.") {
			return "", errors.New("«app» es el identificador que da list_apps")
		}
		return s.appCard(ctx, in)
	case in.Usage:
		return "", errors.New("«usage» va con «app»")
	case in.Mine && in.Org != "":
		return "", errors.New("di «mine» u «org», uno solo")
	case in.Mine:
		return s.installedApps(ctx, "/api/v1/user/apps", in)
	case in.Org != "":
		path, err := orgPath(in.Org)
		if err != nil {
			return "", err
		}
		return s.installedApps(ctx, path+"/apps", in)
	}
	q := url.Values{}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Category != "" {
		q.Set("category", in.Category)
	}
	path := "/api/v1/apps"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var d page[appCardOut]
	if err := s.get(ctx, withCursor(path, in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay aplicaciones.")
		return t.finish(), nil
	}
	t.open()
	for _, a := range d.Data {
		t.line("- %s · %s · %s · %s", t.inline(a.ClientID, 100), t.inline(a.Name, 100), t.inline(a.Category, 60), t.inline(a.Summary, 200))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}

func (s *session) appCard(ctx context.Context, in listAppsInput) (string, error) {
	path := "/api/v1/apps/" + url.PathEscape(in.App)
	t := newText(ctx, in.textInput)
	if in.Usage {
		if in.Days > 0 {
			path += "/usage?days=" + strconv.Itoa(in.Days)
		} else {
			path += "/usage"
		}
		var u struct {
			Days        int    `json:"days"`
			Since       string `json:"since"`
			Users       int64  `json:"users"`
			Requests    int64  `json:"requests"`
			Errors      int64  `json:"errors"`
			RateLimited int64  `json:"rate_limited"`
		}
		if err := s.get(ctx, path, &u); err != nil {
			return "", err
		}
		t.line("En %d días (desde %s): %d personas, %d peticiones, %d errores, %d rechazadas por límite.", u.Days, t.inline(u.Since, 40), u.Users, u.Requests, u.Errors, u.RateLimited)
		return t.finish(), nil
	}
	var a appCardOut
	if err := s.get(ctx, path, &a); err != nil {
		return "", err
	}
	t.open()
	t.line("%s · %s · %s", t.inline(a.ClientID, 100), t.inline(a.Name, 100), t.inline(a.Category, 60))
	for _, l := range []string{a.Summary, a.Description} {
		if l != "" {
			t.line("%s", t.inline(l, 2000))
		}
	}
	if a.Homepage != "" {
		t.line("Sitio: %s", t.inline(a.Homepage, 300))
	}
	if a.Privacy != "" {
		t.line("Privacidad: %s", t.inline(a.Privacy, 300))
	}
	for _, x := range a.Scopes {
		t.line("- %s · %s · %s", t.inline(x.Scope, 80), t.inline(x.Label, 200), t.inline(x.Reason, 300))
	}
	t.close()
	return t.finish(), nil
}

func (s *session) installedApps(ctx context.Context, path string, in listAppsInput) (string, error) {
	var d page[struct {
		ClientID    string     `json:"client_id"`
		Name        string     `json:"name"`
		Scopes      []string   `json:"scopes"`
		Installed   bool       `json:"installed"`
		Removed     bool       `json:"removed"`
		Withdrawn   bool       `json:"withdrawn"`
		AllProjects bool       `json:"all_projects"`
		Projects    int        `json:"projects"`
		LastUsedAt  *time.Time `json:"last_used_at"`
	}]
	if err := s.get(ctx, withCursor(path, in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay ninguna aplicación ahí.")
		return t.finish(), nil
	}
	t.open()
	for _, a := range d.Data {
		state, where := "activa", strconv.Itoa(a.Projects)+" proyectos"
		switch {
		case a.Withdrawn:
			state = "retirada del directorio"
		case a.Removed:
			state = "quitada"
		case !a.Installed:
			state = "sin instalar"
		}
		if a.AllProjects {
			where = "todos los proyectos"
		}
		used := ""
		if a.LastUsedAt != nil {
			used = " · usada " + day(*a.LastUsedAt)
		}
		t.line("- %s · %s · %s · %s%s · %s", t.inline(a.ClientID, 100), t.inline(a.Name, 100), state, where, used, t.inline(strings.Join(a.Scopes, ","), 400))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}
