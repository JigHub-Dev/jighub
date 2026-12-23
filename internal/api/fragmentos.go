package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/fragmentos"
	"jighub/internal/tope"
)

// Fragmentos sueltos (docs/diseno/fragmentos.md). Quién ve y quién cambia cada uno lo decide internal/fragmentos. Lo que
// escribe, y lo privado, piden `user.snippets`; sin ese permiso se mira como una visita: públicos y secretos con su dirección.
//
//	GET    /api/v1/fragments                        los tuyos; con ?trashed=true, tu papelera
//	POST   /api/v1/fragments                        crear
//	GET    /api/v1/fragments/{key}                  leer, con el contenido
//	PATCH  /api/v1/fragments/{key}                  cambiar
//	DELETE /api/v1/fragments/{key}                  borrar; de un agente o con ?trash=true, a la papelera
//	POST   /api/v1/fragments/{key}/restore          sacar de la papelera
//	POST   /api/v1/fragments/{key}/copy             guardar como propio
//	GET    /api/v1/fragments/{key}/versions         historia
//	GET    /api/v1/fragments/{key}/versions/{rev}   una versión
//	GET    /api/v1/fragments/{key}/comments         comentarios
//	POST   /api/v1/fragments/{key}/comments         comentar
//	DELETE /api/v1/fragments/{key}/comments/{id}    borrar un comentario
//	GET    /api/v1/users/{user}/fragments           los públicos de una persona

// fragmentBody: 2 MiB de texto, que en JSON puede pesar varias veces más.
const fragmentBody = 13 << 20

// SetFragments engancha los fragmentos. commented avisa de un comentario nuevo (lo hace la web, que tiene el repartidor).
func (a *API) SetFragments(svc *fragmentos.Service, commented func(context.Context, fragmentos.Fragment, fragmentos.Comment)) {
	a.snippets, a.snippetCommented = svc, commented
}

func (a *API) registerFragments() {
	b := "/api/v1/fragments"
	a.handle("GET "+b, a.need(a.fragmentList))
	a.handle("POST "+b, a.need(a.fragmentCreate))
	a.handle("GET "+b+"/{key}", a.any(a.fragmentGet))
	a.handle("PATCH "+b+"/{key}", a.need(a.fragmentPatch))
	a.handle("DELETE "+b+"/{key}", a.need(a.fragmentDelete))
	a.handle("POST "+b+"/{key}/restore", a.need(a.fragmentRestore))
	a.handle("POST "+b+"/{key}/copy", a.need(a.fragmentCopy))
	a.handle("GET "+b+"/{key}/versions", a.any(a.fragmentVersions))
	a.handle("GET "+b+"/{key}/versions/{rev}", a.any(a.fragmentVersion))
	a.handle("GET "+b+"/{key}/comments", a.any(a.fragmentComments))
	a.handle("POST "+b+"/{key}/comments", a.need(a.fragmentComment))
	a.handle("DELETE "+b+"/{key}/comments/{id}", a.need(a.fragmentCommentDelete))
	a.handle("GET /api/v1/users/{user}/fragments", a.any(a.fragmentsOfUser))
}

type fragmentFileJSON struct {
	Name    string `json:"name"`
	Size    int    `json:"size,omitempty"`
	Content string `json:"content,omitempty"`
	RawURL  string `json:"raw_url,omitempty"`
}

type fragmentJSON struct {
	Key         string             `json:"key"`
	URL         string             `json:"url"`
	Description string             `json:"description"`
	Visibility  string             `json:"visibility"`
	Owner       string             `json:"owner"`
	CreatedBy   string             `json:"created_by"`
	Agent       bool               `json:"agent"`
	Revision    int                `json:"revision"`
	CopiedFrom  string             `json:"copied_from,omitempty"` // de quién era el original
	OriginalURL string             `json:"original_url,omitempty"`
	Hidden      bool               `json:"hidden,omitempty"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Files       []fragmentFileJSON `json:"files"`
}

type fragmentFileIn struct {
	Name    string `json:"name,omitempty"`
	Content string `json:"content"`
}

type fragmentIn struct {
	Description *string          `json:"description,omitempty"`
	Visibility  *string          `json:"visibility,omitempty"` // secreto (por defecto) | privado | publico
	Files       []fragmentFileIn `json:"files,omitempty"`
	// BaseRevision, al cambiar: la versión que leíste. Si ya no es la actual responde 409 en vez de pisarla.
	BaseRevision int `json:"base_revision,omitempty"`
}

type fragmentVersionJSON struct {
	Revision    int                `json:"revision"`
	Description string             `json:"description"`
	By          string             `json:"by"`
	Bytes       int                `json:"bytes"`
	CreatedAt   time.Time          `json:"created_at"`
	Files       []fragmentFileJSON `json:"files,omitempty"`
}

type fragmentCommentJSON struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent"`
	Body      string    `json:"body"`
	Hidden    bool      `json:"hidden,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url,omitempty"` // al comentario en la web; va al crearlo
}

// view arma la forma pública. Sin content, las listas: solo nombres.
func (a *API) fragmentView(f fragmentos.Fragment, content bool) fragmentJSON {
	href := a.d.BaseURL + "/fragmentos/" + f.Key
	out := fragmentJSON{Key: f.Key, URL: href, Description: f.Description, Visibility: f.Visibility, Owner: f.OwnerHandle,
		CreatedBy: f.CreatedByName, Agent: f.Agent, Revision: f.Rev, CopiedFrom: f.ForkedOwner, Hidden: f.Hidden,
		CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt, Files: []fragmentFileJSON{}}
	for _, x := range f.Files {
		file := fragmentFileJSON{Name: x.Name, Size: x.Size, RawURL: href + "/crudo/@1/" + url.PathEscape(x.Name)}
		if content {
			file.Size, file.Content = len(x.Content), x.Content
		}
		out.Files = append(out.Files, file)
	}
	return out
}

func failFragment(w http.ResponseWriter, err error) {
	var invalid fragmentos.Invalid
	var limit *fragmentos.Limit
	switch {
	case errors.Is(err, fragmentos.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, fragmentos.ErrForbidden), errors.Is(err, fragmentos.ErrNoAccount), errors.Is(err, fragmentos.ErrAgentPublic), errors.Is(err, fragmentos.ErrAboveCap),
		errors.Is(err, fragmentos.ErrAgentWiden), errors.Is(err, fragmentos.ErrBlocked):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, fragmentos.ErrStale), errors.Is(err, fragmentos.ErrLastVersion):
		failConflict(w, "conflict", err)
	case errors.As(err, &invalid):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case errors.As(err, &limit) && limit.Wait > 0:
		tope.SetRetryAfter(w.Header(), limit.Wait)
		fail(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case errors.As(err, &limit), tope.RetryIn(err) > 0:
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		fail(w, http.StatusTooManyRequests, "limit_reached", err.Error())
	default:
		slog.Error("api: fragmentos", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// fragmentWho dice como quién mira la petición. allowed es falso si quien llama no tiene `user.snippets`: se mira como visita.
func (a *API) fragmentWho(w http.ResponseWriter, r *http.Request, c caller) (who fragmentos.Who, allowed, good bool) {
	if a.snippets == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los fragmentos no están disponibles en este servidor.")
		return who, false, false
	}
	if c.actor.IsAnonymous() || !a.d.Authz.Can(r.Context(), c.actor, authz.UserSnippets, authz.UserRes(c.actor.ID)) {
		return who, false, true
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		failFragment(w, err)
		return who, false, false
	}
	return fragmentos.OfActor(c.actor, u), true, true
}

// fragmentWriter es fragmentWho para lo que escribe.
func (a *API) fragmentWriter(w http.ResponseWriter, r *http.Request, c caller) (fragmentos.Who, bool) {
	who, allowed, good := a.fragmentWho(w, r, c)
	if good && !allowed {
		a.deny(w, r, c, authz.UserSnippets, "user", c.actor.Handle)
	}
	return who, good && allowed
}

func (a *API) auditFragment(r *http.Request, c caller, action string, id uuid.UUID, detail map[string]any) {
	a.au.Log(r.Context(), audit.Event{Action: action, ResourceKind: "snippet", ResourceID: id.String(), Detail: detail, IP: c.ip}.By(c.actor))
}

func readFragment(w http.ResponseWriter, r *http.Request, v *fragmentIn) bool {
	return readBody(w, r, v, bodyRules{max: fragmentBody, strict: true})
}

func inputFiles(list []fragmentFileIn) []fragmentos.File {
	out := make([]fragmentos.File, 0, len(list))
	for _, x := range list {
		out = append(out, fragmentos.File{Name: x.Name, Content: x.Content})
	}
	return out
}

// fragmentListPage responde una página de una lista: la base trae solo esa página y sin el contenido. Con `q`, solo los que
// llevan ese texto.
func (a *API) fragmentListPage(w http.ResponseWriter, r *http.Request, read func(fragmentos.Page) ([]fragmentos.Fragment, error)) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(text) > fragmentos.MaxSearch || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`q` es texto de hasta "+strconv.Itoa(fragmentos.MaxSearch)+" bytes.")
		return
	}
	list, err := read(fragmentos.Page{After: cursor, Limit: limit + 1, Text: text})
	if errors.Is(err, fragmentos.ErrCursor) {
		fail(w, http.StatusBadRequest, "invalid_cursor", "La lista cambió desde que empezaste a leerla: pídela desde el principio.")
		return
	}
	if err != nil {
		failFragment(w, err)
		return
	}
	p := Page[fragmentJSON]{Data: []fragmentJSON{}}
	for i, f := range list {
		if i == limit {
			c := encodeCursor(list[i-1].Key)
			p.NextCursor = &c
			setNextLink(w, r, c)
			break
		}
		p.Data = append(p.Data, a.fragmentView(f, false))
	}
	ok(w, p)
}

func (a *API) fragmentList(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	if !good {
		return
	}
	list := a.snippets.Mine
	if r.URL.Query().Get("trashed") == "true" {
		list = a.snippets.Trashed
	}
	a.fragmentListPage(w, r, func(p fragmentos.Page) ([]fragmentos.Fragment, error) { return list(r.Context(), who, p) })
}

func (a *API) fragmentsOfUser(w http.ResponseWriter, r *http.Request, c caller) {
	if _, _, good := a.fragmentWho(w, r, c); !good {
		return
	}
	u, err := a.d.Q.GetUserByHandle(r.Context(), r.PathValue("user"))
	if err != nil || u.Kind == "agent" || u.DisabledAt.Valid || u.QuarantinedAt.Valid || u.ProfileHidden && u.ID != c.actor.ID {
		fail(w, http.StatusNotFound, "not_found", "No existe esa cuenta o su perfil no es público.")
		return
	}
	a.fragmentListPage(w, r, func(p fragmentos.Page) ([]fragmentos.Fragment, error) {
		return a.snippets.PublicOf(r.Context(), u.ID, p)
	})
}

func (a *API) fragmentCreate(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	var in fragmentIn
	if !good || !readFragment(w, r, &in) {
		return
	}
	f, err := a.snippets.Create(r.Context(), who, fragmentos.Input{Description: deref(in.Description), Visibility: deref(in.Visibility), Files: inputFiles(in.Files)})
	if err != nil {
		failFragment(w, err)
		return
	}
	a.auditFragment(r, c, audit.SnippetCreated, f.ID, map[string]any{"visibilidad": f.Visibility})
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.fragmentView(f, true))
}

// fragmentRead lee el de la ruta con lo que quien llama puede ver.
func (a *API) fragmentRead(w http.ResponseWriter, r *http.Request, c caller) (fragmentos.Fragment, fragmentos.Who, bool) {
	who, _, good := a.fragmentWho(w, r, c)
	if !good {
		return fragmentos.Fragment{}, who, false
	}
	f, err := a.snippets.Get(r.Context(), who, r.PathValue("key"))
	if err != nil {
		failFragment(w, err)
		return f, who, false
	}
	return f, who, true
}

func (a *API) fragmentGet(w http.ResponseWriter, r *http.Request, c caller) {
	f, who, good := a.fragmentRead(w, r, c)
	if !good {
		return
	}
	out := a.fragmentView(f, true)
	if from, found := a.snippets.Origin(r.Context(), who, f); found {
		out.OriginalURL = a.d.BaseURL + "/fragmentos/" + from.Key
	}
	ok(w, out)
}

func (a *API) fragmentPatch(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	var in fragmentIn
	if !good || !readFragment(w, r, &in) {
		return
	}
	cur, err := a.snippets.Get(r.Context(), who, r.PathValue("key"))
	if err != nil {
		failFragment(w, err)
		return
	}
	next := fragmentos.Input{Description: cur.Description, Visibility: cur.Visibility, Files: cur.Files}
	if in.Description != nil {
		next.Description = *in.Description
	}
	if in.Visibility != nil {
		next.Visibility = *in.Visibility
	}
	if in.Files != nil {
		next.Files = inputFiles(in.Files)
	}
	base := in.BaseRevision
	if base == 0 {
		base = cur.Rev // lo que se completa sale de esta versión
	}
	f, err := a.snippets.Update(r.Context(), who, cur.Key, base, next)
	if err != nil {
		failFragment(w, err)
		return
	}
	a.auditFragment(r, c, audit.SnippetUpdated, f.ID, map[string]any{"version": f.Rev, "antes": cur.Visibility, "visibilidad": f.Visibility})
	ok(w, a.fragmentView(f, true))
}

func (a *API) fragmentDelete(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	if !good {
		return
	}
	// Un agente no elimina para siempre: lo suyo va a la papelera. Una persona puede pedir lo mismo.
	remove, action := a.snippets.Delete, audit.SnippetDeleted
	if who.Agent || r.URL.Query().Get("trash") == "true" {
		remove, action = a.snippets.Trash, audit.SnippetTrashed
	}
	f, err := remove(r.Context(), who, r.PathValue("key"))
	if err != nil {
		failFragment(w, err)
		return
	}
	a.auditFragment(r, c, action, f.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) fragmentRestore(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	if !good {
		return
	}
	f, err := a.snippets.Restore(r.Context(), who, r.PathValue("key"))
	if err != nil {
		failFragment(w, err)
		return
	}
	a.auditFragment(r, c, audit.SnippetRestored, f.ID, nil)
	ok(w, a.fragmentView(f, true))
}

func (a *API) fragmentCopy(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	if !good {
		return
	}
	f, err := a.snippets.Copy(r.Context(), who, r.PathValue("key"))
	if err != nil {
		failFragment(w, err)
		return
	}
	a.auditFragment(r, c, audit.SnippetCreated, f.ID, map[string]any{"copia": true, "visibilidad": f.Visibility})
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.fragmentView(f, true))
}

func versionView(v fragmentos.Version) fragmentVersionJSON {
	out := fragmentVersionJSON{Revision: v.Rev, Description: v.Description, By: v.ByName, Bytes: v.Bytes, CreatedAt: v.At}
	for _, x := range v.Files {
		out.Files = append(out.Files, fragmentFileJSON{Name: x.Name, Size: len(x.Content), Content: x.Content})
	}
	return out
}

func (a *API) fragmentVersions(w http.ResponseWriter, r *http.Request, c caller) {
	f, _, good := a.fragmentRead(w, r, c)
	if !good {
		return
	}
	list, err := a.snippets.Versions(r.Context(), f)
	if err != nil {
		failFragment(w, err)
		return
	}
	out := make([]fragmentVersionJSON, 0, len(list))
	for _, v := range list {
		out = append(out, versionView(v))
	}
	if pg, good := paginate(w, r, out, func(x fragmentVersionJSON) string { return strconv.Itoa(x.Revision) }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) fragmentVersion(w http.ResponseWriter, r *http.Request, c caller) {
	f, _, good := a.fragmentRead(w, r, c)
	if !good {
		return
	}
	rev, _ := strconv.Atoi(r.PathValue("rev"))
	v, err := a.snippets.VersionAt(r.Context(), f, rev)
	if err != nil {
		failFragment(w, err)
		return
	}
	ok(w, versionView(v))
}

func commentView(c fragmentos.Comment) fragmentCommentJSON {
	return fragmentCommentJSON{ID: c.ID.String(), Author: c.AuthorName, Agent: c.Agent, Body: c.Body, Hidden: c.Hidden, CreatedAt: c.CreatedAt}
}

func (a *API) fragmentComments(w http.ResponseWriter, r *http.Request, c caller) {
	f, who, good := a.fragmentRead(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	// De la base sale solo la página: todos juntos pueden ser decenas de MiB.
	list, more, err := a.snippets.Comments(r.Context(), who, f, cursor, 0, limit)
	if errors.Is(err, fragmentos.ErrCursor) {
		fail(w, http.StatusBadRequest, "invalid_cursor", "La lista cambió desde que empezaste a leerla: pídela desde el principio.")
		return
	}
	if err != nil {
		failFragment(w, err)
		return
	}
	pg := Page[fragmentCommentJSON]{Data: make([]fragmentCommentJSON, 0, len(list))}
	for _, x := range list {
		pg.Data = append(pg.Data, commentView(x))
	}
	if more && len(list) > 0 {
		next := encodeCursor(list[len(list)-1].ID.String())
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	ok(w, pg)
}

func (a *API) fragmentComment(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	var in textIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	f, x, err := a.snippets.AddComment(r.Context(), who, r.PathValue("key"), in.Body)
	if err != nil {
		failFragment(w, err)
		return
	}
	if a.snippetCommented != nil {
		a.snippetCommented(r.Context(), f, x)
	}
	out := commentView(x)
	out.URL = a.d.BaseURL + "/fragmentos/" + f.Key + "#c-" + out.ID
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) fragmentCommentDelete(w http.ResponseWriter, r *http.Request, c caller) {
	who, good := a.fragmentWriter(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failFragment(w, fragmentos.ErrNotFound)
		return
	}
	f, x, err := a.snippets.DeleteComment(r.Context(), who, r.PathValue("key"), id)
	if err != nil {
		failFragment(w, err)
		return
	}
	if x.AuthorID == nil || *x.AuthorID != c.actor.ID {
		a.auditFragment(r, c, audit.SnippetCommentDeleted, f.ID, map[string]any{"comentario": id.String()})
	}
	w.WriteHeader(http.StatusNoContent)
}
