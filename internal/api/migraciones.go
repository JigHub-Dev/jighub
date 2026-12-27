package api

// Migrar por la API: traer a un proyecto lo que un repositorio de otro sistema tiene además del código. Es lo de la pantalla
// /migrar/{origen}, con el mismo servicio (internal/migrate) y sus reglas: la pide una persona que pueda cambiar los ajustes
// del proyecto. No se pasa token del origen: es una credencial de otro sitio y la pone una persona en la web.

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/motivo"
	"jighub/internal/store"
)

// MigrationTools conecta el servicio de migraciones, que nace después de la API: se mira en cada petición.
type MigrationTools struct{ Service func() *migrate.Service }

// SetMigrations conecta el servicio de migraciones.
func (a *API) SetMigrations(t MigrationTools) { a.migrations = t }

const migrationPath = "/migrations"

func (a *API) registerMigrations() {
	b := projectGroup + migrationPath
	a.handle("POST "+b, a.need(a.migrationStart))
	a.handle("GET "+b+"/{id}", a.need(a.migrationGet))
	a.handle("DELETE "+b+"/{id}", a.need(a.migrationCancel))
	a.handle("POST "+b+"/{id}/resume", a.need(a.migrationResume))
	a.handle("POST "+projectGroup+uploadExcludedPath, a.need(a.uploadExcluded)) // subida_fuera.go
}

// migrationNotesShown es cuántas notas de lo que no se pudo traer se devuelven; las cuentas por pieza van enteras.
const migrationNotesShown = 50

type migrationIn struct {
	Origin string `json:"origin"` // github, gitlab, gitea o bitbucket
	Repo   string `json:"repo"`
	Server string `json:"server,omitempty"` // instalación propia de GitLab, Gitea o Forgejo
	// Pieces son labels, milestones, issues, releases, pulls y wiki (GitLab y Gitea); sin ellas, todas las que el origen tiene.
	Pieces   []string `json:"pieces,omitempty"`
	OpenOnly bool     `json:"open_only,omitempty"`
}

type migrationPieceJSON struct {
	Piece    string `json:"piece"`
	State    string `json:"state"`
	Total    int32  `json:"total"`
	Created  int32  `json:"created"`
	Existing int32  `json:"existing"`
	Unlinked int32  `json:"unlinked"`
	Failed   int32  `json:"failed"`
	Detail   string `json:"detail,omitempty"`
	Error    string `json:"error,omitempty"`
	Notes    int    `json:"notes"`
}

type migrationNoteJSON struct {
	Piece   string `json:"piece"`
	Ref     string `json:"ref,omitempty"`
	Message string `json:"message"`
	URL     string `json:"url,omitempty"`
}

type migrationJSON struct {
	ID        string               `json:"id"`
	Origin    string               `json:"origin"`
	Source    string               `json:"source"`
	State     string               `json:"state"` // queued, running, waiting, done, failed o canceled
	Detail    string               `json:"detail,omitempty"`
	Error     string               `json:"error,omitempty"`
	URL       string               `json:"url"` // la página de avance
	CreatedAt time.Time            `json:"created_at"`
	Pieces    []migrationPieceJSON `json:"pieces"`
	Notes     []migrationNoteJSON  `json:"notes"`
	// Solo en una migración terminada: lo que sigue apuntando al origen y deja de abrir si se borra el repositorio viejo.
	StillAtOrigin *migrationPendingJSON `json:"still_at_origin,omitempty"`
}

type migrationPendingJSON struct {
	Total   int                        `json:"total"`
	Partial bool                       `json:"partial,omitempty"` // había más textos de los que se miran
	Links   []migrationPendingLinkJSON `json:"links"`             // los primeros, con los archivos delante
}

type migrationPendingLinkJSON struct {
	Where  string `json:"where"`
	URL    string `json:"url"`            // la dirección del origen
	Page   string `json:"page,omitempty"` // dónde está en jighub
	Kind   string `json:"kind"`           // file o link
	Reason string `json:"reason"`
}

// migrationPendingShown son los enlaces que caben en la respuesta.
const migrationPendingShown = 200

// migrationProject es el proyecto de la ruta y el servicio, para quien puede cambiar sus ajustes.
func (a *API) migrationProject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, *migrate.Service, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, nil, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, nil, false
	}
	var svc *migrate.Service
	if a.migrations.Service != nil {
		svc = a.migrations.Service()
	}
	if svc == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece migrar por la API.")
		return org, p, nil, false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return org, p, svc, true
}

// migratePage es la pantalla de la web donde una persona pide la migración de este proyecto (y pega el token si hace falta).
func (a *API) migratePage(origin string, org store.Organization, p store.Project) string {
	return strings.TrimRight(a.d.BaseURL, "/") + "/migrar/" + origin + "?proyecto=" + org.Slug + "/" + p.Slug
}

// migrationPerson rechaza a los agentes en lo que pone a trabajar una migración: la pide una persona. where dice dónde la hace.
func migrationPerson(w http.ResponseWriter, c caller, where string) bool {
	if c.actor.IsHuman() {
		return true
	}
	fail(w, http.StatusForbidden, "needs_person", "Migrar lo pide una persona, con su token o desde la web: "+where+
		". Pídeselo a quien responde por ti. Un agente puede seguir una migración ya pedida, y para traer solo issues tiene `issue-source-imports`.")
	return false
}

// migrationPersonAt es migrationPerson para una migración ya pedida: la dirección es la de su página.
func (a *API) migrationPersonAt(w http.ResponseWriter, r *http.Request, c caller) bool {
	where := "en su página (el campo `url` al consultarla)"
	if id, err := uuid.Parse(r.PathValue("id")); err == nil {
		where = strings.TrimRight(a.d.BaseURL, "/") + "/migraciones/" + id.String()
	}
	return migrationPerson(w, c, where)
}

// migrationOf es la migración {id} (o `latest`) de este proyecto, si la cuenta puede verla.
func (a *API) migrationOf(w http.ResponseWriter, r *http.Request, c caller, svc *migrate.Service, p store.Project) (store.Migration, bool) {
	missing := func() (store.Migration, bool) {
		fail(w, http.StatusNotFound, "not_found", "Esa migración no existe.")
		return store.Migration{}, false
	}
	var id uuid.UUID
	if raw := r.PathValue("id"); raw == "latest" {
		m, err := a.d.Q.LatestProjectMigration(r.Context(), &p.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return missing()
		} else if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la migración.")
			return store.Migration{}, false
		}
		id = m.ID
	} else {
		var err error
		if id, err = uuid.Parse(raw); err != nil {
			return missing()
		}
	}
	m, err := svc.Get(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, id)
	if err != nil {
		a.failAccounts(w, err)
		return store.Migration{}, false
	}
	if m.ProjectID == nil || *m.ProjectID != p.ID {
		return missing()
	}
	return m, true
}

// migrationAnswer contesta con la migración como está ahora.
func (a *API) migrationAnswer(w http.ResponseWriter, r *http.Request, c caller, svc *migrate.Service, m store.Migration, status int) {
	v, err := svc.View(r.Context(), m)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la migración.")
		return
	}
	// Lo que pide un token se hace en la web: la respuesta dice en qué dirección, para que se le pueda pasar a una persona.
	page := strings.TrimRight(a.d.BaseURL, "/") + "/migrar/" + m.Provider + "?proyecto=" + r.PathValue("org") + "/" + r.PathValue("project")
	failure := motivo.Limpio(m.Error)
	if m.State == migrate.StFailed && (m.ErrorCode == migrate.CodeAuth || m.ErrorCode == migrate.CodeNotFound) {
		failure += " Una persona la reanuda con un token del origen en la dirección de `url`."
	}
	out := migrationJSON{ID: m.ID.String(), Origin: m.Provider, Source: m.Source, State: m.State, Detail: motivo.Limpio(m.Detail), Error: failure,
		URL: strings.TrimRight(a.d.BaseURL, "/") + "/migraciones/" + m.ID.String(), CreatedAt: m.CreatedAt.Time,
		Pieces: []migrationPieceJSON{}, Notes: []migrationNoteJSON{}}
	for _, s := range v.Steps {
		detail := s.Detail
		if s.State == migrate.StepSkipped && strings.Contains(detail, "token") {
			detail += " Lo hace una persona en " + page
		}
		out.Pieces = append(out.Pieces, migrationPieceJSON{Piece: s.Piece, State: s.State, Total: s.Total, Created: s.Created, Existing: s.Existing,
			Unlinked: s.Unlinked, Failed: s.Failed, Detail: detail, Error: s.Error, Notes: v.NoteCount[s.Piece]})
	}
	for _, n := range v.Notes[:min(len(v.Notes), migrationNotesShown)] {
		out.Notes = append(out.Notes, migrationNoteJSON{Piece: n.Piece, Ref: n.Ref, Message: n.Message, URL: n.Url})
	}
	pending, ok, err := svc.StillAtOrigin(r.Context(), c.actor, m)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la migración.")
		return
	}
	if ok {
		still := &migrationPendingJSON{Total: pending.Total, Partial: pending.Partial, Links: []migrationPendingLinkJSON{}}
		for _, l := range pending.Links[:min(len(pending.Links), migrationPendingShown)] {
			j := migrationPendingLinkJSON{Where: l.Where, URL: l.URL, Kind: "link", Reason: l.Reason}
			if l.File {
				j.Kind = "file"
			}
			if l.Path != "" {
				j.Page = strings.TrimRight(a.d.BaseURL, "/") + l.Path
			}
			still.Links = append(still.Links, j)
		}
		out.StillAtOrigin = still
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

// migrationPieces son las piezas pedidas o, sin pedir ninguna, las que el origen tiene y no piden token. page es la pantalla de
// la web para lo que aquí no se puede.
func migrationPieces(origin, page string, asked []string) ([]string, string) {
	var all []string
	for _, p := range migrate.Pieces {
		if p != migrate.PieceDiscussions && migrate.PieceOffered(origin, p) {
			all = append(all, p)
		}
	}
	if len(asked) == 0 {
		return all, ""
	}
	for _, p := range asked {
		if p == migrate.PieceDiscussions {
			return nil, "Las discusiones piden un token del origen: esa pieza la migra una persona desde la web, en " + page + "."
		}
		if p == migrate.PieceWiki && !slices.Contains(all, p) {
			return nil, "La wiki de ese origen solo existe como git y el servidor no la clona. Clónala en tu máquina (la dirección del repositorio con «.wiki.git»), " +
				"tráela con «jh pagina importar <org/proyecto> <carpeta>» (MCP `wiki_import`, con un zip de sus .md). Sin `wiki`, las piezas son: " + strings.Join(all, ", ") + "."
		}
		if !slices.Contains(all, p) {
			return nil, "«" + p + "» no se trae de ese origen. Sus piezas: " + strings.Join(all, ", ") + "."
		}
	}
	return asked, ""
}

func (a *API) migrationStart(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, svc, good := a.migrationProject(w, r, c)
	if !good || !migrationPerson(w, c, a.migratePage("github", org, p)+" (o /migrar/gitlab, /migrar/gitea y /migrar/bitbucket)") {
		return
	}
	var in migrationIn
	// Un campo que no existe se rechaza: quien manda un token tiene que saber que no se usó.
	if !readBody(w, r, &in, bodyRules{max: 16 << 10, strict: true, unknown: map[string]bodyHint{
		"token": {"token_not_accepted", "Por aquí no se pasa token: un repositorio privado lo migra una persona desde la web, en " +
			a.migratePage("github", org, p) + " (o /migrar/gitlab, /migrar/gitea y /migrar/bitbucket)."},
	}}) {
		return
	}
	if !slices.Contains(migrate.Providers(), in.Origin) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "origin", migrate.Providers())
		return
	}
	page := a.migratePage(in.Origin, org, p)
	if refuseCredential(w, page, in.Repo, in.Server) {
		return
	}
	pieces, why := migrationPieces(in.Origin, page, in.Pieces)
	if why != "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", why)
		return
	}
	done, good := uploading(w, c) // comprobar el origen sale a la red: un cupo por quien paga
	if !good {
		return
	}
	defer done()
	m, err := svc.Start(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, migrate.StartRequest{
		Provider: in.Origin, Repo: in.Repo, Server: in.Server, Org: org, Project: &p, Pieces: pieces, IncludeClosed: !in.OpenOnly})
	if err != nil {
		var ae *accounts.Error
		if errors.As(err, &ae) && ae.Kind == accounts.KindInvalid && strings.Contains(strings.ToLower(ae.Msg), "token") {
			err = &accounts.Error{Kind: ae.Kind, Msg: strings.TrimSuffix(ae.Msg, ".") + ". Por la API no se pasa token: un repositorio privado lo migra una persona desde la web, en " + page + "."}
		}
		a.failAccounts(w, err)
		return
	}
	a.migrationAnswer(w, r, c, svc, m, http.StatusCreated)
}

func (a *API) migrationGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, svc, good := a.migrationProject(w, r, c)
	if !good {
		return
	}
	if m, good := a.migrationOf(w, r, c, svc, p); good {
		a.migrationAnswer(w, r, c, svc, m, http.StatusOK)
	}
}

func (a *API) migrationCancel(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, svc, good := a.migrationProject(w, r, c)
	if !good || !a.migrationPersonAt(w, r, c) {
		return
	}
	m, good := a.migrationOf(w, r, c, svc, p)
	if !good {
		return
	}
	if err := svc.Cancel(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, m.ID); err != nil {
		a.failAccounts(w, err)
		return
	}
	if fresh, err := a.d.Q.GetMigration(r.Context(), m.ID); err == nil {
		m = fresh
	}
	a.migrationAnswer(w, r, c, svc, m, http.StatusOK)
}

func (a *API) migrationResume(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, svc, good := a.migrationProject(w, r, c)
	if !good || !a.migrationPersonAt(w, r, c) {
		return
	}
	m, good := a.migrationOf(w, r, c, svc, p)
	if !good {
		return
	}
	out, err := svc.Resume(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, m.ID, "")
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.migrationAnswer(w, r, c, svc, out, http.StatusOK)
}
