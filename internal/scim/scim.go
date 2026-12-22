// Package scim es el servidor SCIM 2.0 (RFC 7643 y 7644) de jighub: deja que un proveedor de identidad (Okta, Entra, etc.)
// cree, actualice y desactive a las personas de una organización y administre sus equipos.
//
// Cuelga de /scim/v2/{org}/ (Users, Groups, ServiceProviderConfig, ResourceTypes y Schemas). Se autentica solo con un token SCIM
// de esa organización (Authorization: Bearer jh_scim_…); nunca con la sesión del navegador. Todo lo que cambia datos vive en
// internal/accounts (con su auditoría en la misma transacción); aquí solo se traduce el protocolo: formas de JSON, PATCH,
// filtros, paginación, ETag y errores en el formato del RFC.
package scim

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/obs"
	"jighub/internal/tope"
)

// Backend son las operaciones que el servidor necesita (las cumple *accounts.Service).
type Backend interface {
	ScimAuthenticate(ctx context.Context, orgSlug, raw, ip string) (accounts.ScimPrincipal, error)

	ScimListUsers(ctx context.Context, p accounts.ScimPrincipal, f accounts.ScimUserFilter, start, count int) ([]accounts.ScimUser, int, error)
	ScimGetUser(ctx context.Context, p accounts.ScimPrincipal, id uuid.UUID) (accounts.ScimUser, error)
	ScimCreateUser(ctx context.Context, p accounts.ScimPrincipal, in accounts.ScimUserInput) (accounts.ScimUser, error)
	ScimUpdateUser(ctx context.Context, p accounts.ScimPrincipal, id uuid.UUID, in accounts.ScimUserInput) (accounts.ScimUser, error)
	ScimDeactivateUser(ctx context.Context, p accounts.ScimPrincipal, id uuid.UUID) error

	ScimListGroups(ctx context.Context, p accounts.ScimPrincipal, f accounts.ScimGroupFilter, start, count int) ([]accounts.ScimGroup, int, error)
	ScimGetGroup(ctx context.Context, p accounts.ScimPrincipal, id uuid.UUID) (accounts.ScimGroup, error)
	ScimCreateGroup(ctx context.Context, p accounts.ScimPrincipal, in accounts.ScimGroupInput) (accounts.ScimGroup, error)
	ScimUpdateGroup(ctx context.Context, p accounts.ScimPrincipal, id uuid.UUID, in accounts.ScimGroupInput) (accounts.ScimGroup, error)
	ScimDeleteGroup(ctx context.Context, p accounts.ScimPrincipal, id uuid.UUID) error
}

// Handler atiende /scim/v2/.
type Handler struct {
	svc  Backend
	base string
}

// New crea el manejador. baseURL es la dirección pública de jighub (sin barra final): con ella se arman los `meta.location`.
func New(svc Backend, baseURL string) *Handler {
	return &Handler{svc: svc, base: strings.TrimRight(baseURL, "/")}
}

// scimError es el cuerpo de error del RFC 7644 §3.12.
type scimError struct {
	Schemas  []string `json:"schemas"`
	Status   string   `json:"status"`
	ScimType string   `json:"scimType,omitempty"`
	Detail   string   `json:"detail"`
}

func fail(w http.ResponseWriter, status int, scimType, detail string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(scimError{Schemas: []string{SchemaError}, Status: strconv.Itoa(status), ScimType: scimType, Detail: detail})
}

// failErr traduce un error de accounts (o del protocolo) a su respuesta.
func failErr(w http.ResponseWriter, r *http.Request, err error) {
	var pe *patchError
	if errors.As(err, &pe) {
		fail(w, http.StatusBadRequest, pe.scimType, pe.msg)
		return
	}
	switch accounts.KindOf(err) {
	case accounts.KindInvalid:
		fail(w, http.StatusBadRequest, "invalidValue", err.Error())
	case accounts.KindConflict:
		fail(w, http.StatusConflict, "uniqueness", err.Error())
	case accounts.KindNotFound:
		fail(w, http.StatusNotFound, "", err.Error())
	case accounts.KindRate:
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		fail(w, http.StatusTooManyRequests, "", err.Error())
	case accounts.KindForbidden, accounts.KindQuota:
		fail(w, http.StatusForbidden, "", err.Error())
	default:
		slog.Error("scim: error interno", "ruta", r.URL.Path, "método", r.Method, "error", err)
		fail(w, http.StatusInternalServerError, "", "Error interno del servidor.")
	}
}

func (h *Handler) send(w http.ResponseWriter, status int, v any, etag, location string) {
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if location != "" {
		w.Header().Set("Location", location)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func clientIP(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}

// bearer saca el token de la cabecera Authorization. Un token en la dirección se rechaza: acabaría en los registros.
func bearer(r *http.Request) (string, bool) {
	scheme, raw, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	raw = strings.TrimSpace(raw)
	return raw, raw != ""
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="jighub-scim"`)
	fail(w, http.StatusUnauthorized, "", "Falta el token SCIM, o no es válido, venció, se revocó o es de otra organización.")
}

// orgSlug es la forma de organizations.slug (la misma que exige la base).
var orgSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}$`)

// ServeHTTP enruta /scim/v2/{org}/{recurso}[/{id}].
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Content-Type", ContentType)
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")

	if !strings.HasPrefix(r.URL.Path, scimPathPrefix) {
		fail(w, http.StatusNotFound, "", "Esa ruta SCIM no existe.")
		return
	}
	segs := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, scimPathPrefix), "/"), "/")
	org := segs[0]
	// Lo que no tiene la forma de un identificador de organización, o llegó codificado, no es de nadie: ni se busca. El segmento
	// se compara tal como llegó, para que «ac%2Fme» no pase por «ac».
	// RawPath y no EscapedPath: este descarta la forma original si trae «|», «{» o «é», y con ella el «%2F».
	raw := r.URL.RawPath
	if raw == "" {
		raw = r.URL.Path
	}
	arrived, _, _ := strings.Cut(strings.TrimPrefix(raw, scimPathPrefix), "/")
	if !orgSlug.MatchString(org) || arrived != org {
		fail(w, http.StatusNotFound, "", "Esa ruta SCIM no existe.")
		return
	}
	if r.URL.RawQuery != "" && (r.URL.Query().Has("access_token") || r.URL.Query().Has("token")) {
		fail(w, http.StatusBadRequest, "invalidSyntax", "El token va en la cabecera Authorization, nunca en la dirección.")
		return
	}
	raw, ok := bearer(r)
	if !ok {
		unauthorized(w)
		return
	}
	p, err := h.svc.ScimAuthenticate(r.Context(), org, raw, clientIP(r))
	if errors.Is(err, accounts.ErrScimUnauthorized) {
		unauthorized(w)
		return
	}
	if err != nil {
		failErr(w, r, err)
		return
	}
	if len(segs) < 2 || len(segs) > 3 {
		fail(w, http.StatusNotFound, "", "Esa ruta SCIM no existe.")
		return
	}
	id := ""
	if len(segs) == 3 {
		id = segs[2]
	}
	switch strings.ToLower(segs[1]) {
	case strings.ToLower(configDoc):
		h.discovery(w, r, id, func() any { return h.configDoc(org) }, nil)
	case strings.ToLower(resourceTypesDoc):
		h.discovery(w, r, id, nil, func() []map[string]any { return h.resourceTypeDocs(org) })
	case strings.ToLower(schemasDoc):
		h.discovery(w, r, id, nil, func() []map[string]any { return h.schemaDocs(org) })
	case strings.ToLower(resourceUsers):
		h.users(w, r, p, id)
	case strings.ToLower(resourceGroups):
		h.groups(w, r, p, id)
	default:
		fail(w, http.StatusNotFound, "", "Ese recurso SCIM no existe.")
	}
}

func methodNotAllowed(w http.ResponseWriter, allow ...string) {
	w.Header().Set("Allow", strings.Join(allow, ", "))
	fail(w, http.StatusMethodNotAllowed, "", "Ese método no existe en esta ruta.")
}

// discovery sirve ServiceProviderConfig (one) y las listas de ResourceTypes y Schemas (many; con id devuelve uno).
func (h *Handler) discovery(w http.ResponseWriter, r *http.Request, id string, one func() any, many func() []map[string]any) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if one != nil {
		if id != "" {
			fail(w, http.StatusNotFound, "", "Esa ruta SCIM no existe.")
			return
		}
		h.send(w, http.StatusOK, one(), "", "")
		return
	}
	docs := many()
	if id != "" {
		for _, d := range docs {
			if v, _ := d["id"].(string); strings.EqualFold(v, id) {
				h.send(w, http.StatusOK, d, "", "")
				return
			}
		}
		fail(w, http.StatusNotFound, "", "Ese documento no existe.")
		return
	}
	h.send(w, http.StatusOK, listOut{Schemas: []string{SchemaList}, TotalResults: len(docs), StartIndex: 1, ItemsPerPage: len(docs), Resources: toAny(docs)}, "", "")
}

type listOut struct {
	Schemas      []string `json:"schemas"`
	TotalResults int      `json:"totalResults"`
	StartIndex   int      `json:"startIndex"`
	ItemsPerPage int      `json:"itemsPerPage"`
	Resources    []any    `json:"Resources"`
}

func toAny[T any](in []T) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

// page lee startIndex (desde 1) y count (0 a 200; 100 si falta). Lo que no es un número se toma como si faltara.
func page(r *http.Request) (start, count int) {
	start, count = 1, defaultPageSize
	q := r.URL.Query()
	if v, err := strconv.Atoi(q.Get("startIndex")); err == nil && v > 1 {
		start = v
	}
	if v, err := strconv.Atoi(q.Get("count")); err == nil {
		count = min(max(v, 0), maxPageSize)
	}
	return start, count
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		obs.CountBodyTooLarge()
		fail(w, http.StatusRequestEntityTooLarge, "", "El cuerpo es demasiado grande o no se pudo leer.")
		return nil, false
	}
	return b, true
}

func weak(t string) string { return strings.TrimPrefix(strings.TrimSpace(t), "W/") }

// preconditionFails dice si If-Match no coincide con la versión actual (RFC 7644 §3.14): entonces no se escribe nada (412).
func preconditionFails(r *http.Request, current string) bool {
	h := r.Header.Get("If-Match")
	if h == "" {
		return false
	}
	for _, t := range strings.Split(h, ",") {
		if strings.TrimSpace(t) == "*" || weak(t) == weak(current) {
			return false
		}
	}
	return true
}

func notModified(r *http.Request, current string) bool {
	h := r.Header.Get("If-None-Match")
	if h == "" {
		return false
	}
	for _, t := range strings.Split(h, ",") {
		if strings.TrimSpace(t) == "*" || weak(t) == weak(current) {
			return true
		}
	}
	return false
}

func parseID(w http.ResponseWriter, id string) (uuid.UUID, bool) {
	u, err := uuid.Parse(id)
	if err != nil {
		fail(w, http.StatusNotFound, "", "Ese recurso no existe.")
		return uuid.Nil, false
	}
	return u, true
}

// ---- Users ----

func (h *Handler) users(w http.ResponseWriter, r *http.Request, p accounts.ScimPrincipal, id string) {
	org := p.Org.Slug
	ctx := r.Context()
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			f, err := parseFilter(r.URL.Query().Get("filter"), "username", "externalid", "id")
			if err != nil {
				fail(w, http.StatusBadRequest, "invalidFilter", err.Error())
				return
			}
			start, count := page(r)
			list, total, err := h.svc.ScimListUsers(ctx, p, accounts.ScimUserFilter{UserName: f["username"], ExternalID: f["externalid"], ID: f["id"]}, start, count)
			if err != nil {
				failErr(w, r, err)
				return
			}
			out := make([]any, 0, len(list))
			for _, u := range list {
				out = append(out, h.userJSON(org, u))
			}
			h.send(w, http.StatusOK, listOut{Schemas: []string{SchemaList}, TotalResults: total, StartIndex: start, ItemsPerPage: len(out), Resources: out}, "", "")
		case http.MethodPost:
			body, ok := readBody(w, r)
			if !ok {
				return
			}
			in, err := UserInput(body)
			if err != nil {
				failErr(w, r, err)
				return
			}
			u, err := h.svc.ScimCreateUser(ctx, p, in)
			if err != nil {
				failErr(w, r, err)
				return
			}
			j := h.userJSON(org, u)
			h.send(w, http.StatusCreated, j, j.Meta.Version, j.Meta.Location)
		default:
			methodNotAllowed(w, http.MethodGet, http.MethodPost)
		}
		return
	}
	uid, ok := parseID(w, id)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		u, err := h.svc.ScimGetUser(ctx, p, uid)
		if err != nil {
			failErr(w, r, err)
			return
		}
		j := h.userJSON(org, u)
		if notModified(r, j.Meta.Version) {
			w.Header().Set("ETag", j.Meta.Version)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		h.send(w, http.StatusOK, j, j.Meta.Version, "")
	case http.MethodPut, http.MethodPatch:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var in accounts.ScimUserInput
		var err error
		if r.Method == http.MethodPut {
			in, err = UserInput(body)
		} else {
			in, err = UserPatch(body)
		}
		if err != nil {
			failErr(w, r, err)
			return
		}
		if !h.matches(w, r, func() (string, error) {
			u, err := h.svc.ScimGetUser(ctx, p, uid)
			return userETag(u), err
		}) {
			return
		}
		u, err := h.svc.ScimUpdateUser(ctx, p, uid, in)
		if err != nil {
			failErr(w, r, err)
			return
		}
		j := h.userJSON(org, u)
		h.send(w, http.StatusOK, j, j.Meta.Version, "")
	case http.MethodDelete:
		if !h.matches(w, r, func() (string, error) {
			u, err := h.svc.ScimGetUser(ctx, p, uid)
			return userETag(u), err
		}) {
			return
		}
		if err := h.svc.ScimDeactivateUser(ctx, p, uid); err != nil {
			failErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete)
	}
}

// matches comprueba If-Match antes de escribir. Sin cabecera no consulta nada. Devuelve false si ya respondió (404 o 412).
func (h *Handler) matches(w http.ResponseWriter, r *http.Request, current func() (string, error)) bool {
	if r.Header.Get("If-Match") == "" {
		return true
	}
	etag, err := current()
	if err != nil {
		failErr(w, r, err)
		return false
	}
	if preconditionFails(r, etag) {
		fail(w, http.StatusPreconditionFailed, "", "El recurso cambió desde que lo leíste (If-Match no coincide). Vuelve a leerlo.")
		return false
	}
	return true
}

// ---- Groups ----

func (h *Handler) groups(w http.ResponseWriter, r *http.Request, p accounts.ScimPrincipal, id string) {
	org := p.Org.Slug
	ctx := r.Context()
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			f, err := parseFilter(r.URL.Query().Get("filter"), "displayname", "externalid", "id")
			if err != nil {
				fail(w, http.StatusBadRequest, "invalidFilter", err.Error())
				return
			}
			start, count := page(r)
			list, total, err := h.svc.ScimListGroups(ctx, p, accounts.ScimGroupFilter{DisplayName: f["displayname"], ExternalID: f["externalid"], ID: f["id"]}, start, count)
			if err != nil {
				failErr(w, r, err)
				return
			}
			withMembers := !excludes(r, "members")
			out := make([]any, 0, len(list))
			for _, g := range list {
				out = append(out, h.groupJSON(org, g, withMembers))
			}
			h.send(w, http.StatusOK, listOut{Schemas: []string{SchemaList}, TotalResults: total, StartIndex: start, ItemsPerPage: len(out), Resources: out}, "", "")
		case http.MethodPost:
			body, ok := readBody(w, r)
			if !ok {
				return
			}
			in, err := GroupInput(body)
			if err != nil {
				failErr(w, r, err)
				return
			}
			g, err := h.svc.ScimCreateGroup(ctx, p, in)
			if err != nil {
				failErr(w, r, err)
				return
			}
			j := h.groupJSON(org, g, true)
			h.send(w, http.StatusCreated, j, j.Meta.Version, j.Meta.Location)
		default:
			methodNotAllowed(w, http.MethodGet, http.MethodPost)
		}
		return
	}
	gid, ok := parseID(w, id)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		g, err := h.svc.ScimGetGroup(ctx, p, gid)
		if err != nil {
			failErr(w, r, err)
			return
		}
		j := h.groupJSON(org, g, !excludes(r, "members"))
		if notModified(r, j.Meta.Version) {
			w.Header().Set("ETag", j.Meta.Version)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		h.send(w, http.StatusOK, j, j.Meta.Version, "")
	case http.MethodPut, http.MethodPatch:
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		var in accounts.ScimGroupInput
		var err error
		if r.Method == http.MethodPut {
			in, err = GroupInput(body)
		} else {
			in, err = GroupPatch(body)
		}
		// Con un error y bajas en la misma petición, las bajas se aplican y después se contesta el error.
		if err != nil && in.SetMembers == nil && len(in.Remove) == 0 {
			failErr(w, r, err)
			return
		}
		in.Invalid = err
		if !h.matches(w, r, func() (string, error) {
			g, err := h.svc.ScimGetGroup(ctx, p, gid)
			return groupETag(g), err
		}) {
			return
		}
		g, err := h.svc.ScimUpdateGroup(ctx, p, gid, in)
		if err != nil {
			failErr(w, r, err)
			return
		}
		j := h.groupJSON(org, g, true)
		h.send(w, http.StatusOK, j, j.Meta.Version, "")
	case http.MethodDelete:
		if !h.matches(w, r, func() (string, error) {
			g, err := h.svc.ScimGetGroup(ctx, p, gid)
			return groupETag(g), err
		}) {
			return
		}
		if err := h.svc.ScimDeleteGroup(ctx, p, gid); err != nil {
			failErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete)
	}
}

// excludes dice si `excludedAttributes` pide dejar fuera ese atributo.
func excludes(r *http.Request, attr string) bool {
	for _, a := range strings.Split(r.URL.Query().Get("excludedAttributes"), ",") {
		if strings.EqualFold(strings.TrimSpace(a), attr) {
			return true
		}
	}
	return false
}

// Comprobación en compilación: *accounts.Service cumple Backend.
var _ Backend = (*accounts.Service)(nil)
