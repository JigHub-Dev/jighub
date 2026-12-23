package api

// `Idempotency-Key` en los POST autenticados: un agente que reintenta tras un corte no duplica issues, comentarios, propuestas ni
// versiones. Está aquí una sola vez y lo aplica la puerta común (need), ya pasados el token, el ritmo, el SSO, el alcance del
// agente, el archivado y las secciones. La respuesta 2xx se recuerda idemTTL en el proceso, atada al token, al método, a la ruta y
// al proyecto u organización que hay en ella; solo se repite a quien todavía puede leerlos. La petición no se junta en memoria:
// se guarda la huella de su cuerpo, calculada mientras la ruta lo lee.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

const (
	idemTTL = 10 * time.Minute
	// Lo que se guarda en total y por cuenta (una persona y sus agentes): así una cuenta no expulsa lo de las demás.
	idemMaxEntries = 4096
	idemMaxBytes   = 16 << 20
	idemOwnEntries = 256
	idemOwnBytes   = 1 << 20
	// Una respuesta más grande no se guarda: repetida, se dice que ya se hizo.
	idemMaxResponse = 128 << 10
	idemEntryCost   = 512 // lo que pesa una entrada aparte de su respuesta
	idemReadTime    = time.Minute
)

// idemSkip son las rutas que no pasan por aquí: las que ya tratan la clave (commits.go; revertir y llevar se la dan a jig) y las
// subidas de archivos grandes.
var idemSkip = map[string]bool{
	"POST /api/v1/projects/{org}/{project}/commits":                              true,
	"POST /api/v1/projects/{org}/{project}/replace":                              true,
	"POST /api/v1/projects/{org}/{project}/restore":                              true,
	"POST /api/v1/projects/{org}/{project}/move":                                 true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/revert":                  true,
	"POST /api/v1/projects/{org}/{project}/reverts":                              true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/graft":                   true,
	"POST /api/v1/projects/{org}/{project}/releases/{tag}/assets/{name}":         true,
	"POST /api/v1/projects/{org}/{project}/issue-imports":                        true,
	"POST /api/v1/projects/{org}/{project}/issue-images":                         true,
	"POST /api/v1/projects/{org}/{project}/wiki/images":                          true,
	"POST /api/v1/projects/{org}/{project}/wiki/import":                          true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/sarif":          true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/coverage":       true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/junit":          true,
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/analysis/sarif":    true,
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/analysis/coverage": true,
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/analysis/junit":    true,
}

// ---- memoria ----

type idemEntry struct {
	account     uuid.UUID
	query, body [sha256.Size]byte
	done        bool
	dropped     bool // la respuesta era demasiado grande para guardarla
	status      int
	header      http.Header // solo lo que puso la ruta
	resp        []byte
	born        time.Time // al terminar, desde cuándo cuenta idemTTL
}

func (e *idemEntry) size() int { return idemEntryCost + len(e.resp) }

type idemStore struct {
	mu sync.Mutex
	m  map[string]*idemEntry
}

// begin devuelve la entrada vigente de id; si no la hay, la abre. room falso: la cuenta ya tiene demasiadas en curso.
func (s *idemStore) begin(id string, account uuid.UUID, query [sha256.Size]byte, now time.Time) (prior idemEntry, found, room bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[id]; e != nil {
		if !e.done || now.Sub(e.born) < idemTTL {
			return *e, true, true
		}
		delete(s.m, id)
	}
	if s.m == nil {
		s.m = map[string]*idemEntry{}
	}
	if !s.trim(account, 1, idemEntryCost, "", now) {
		return idemEntry{}, false, false
	}
	s.m[id] = &idemEntry{account: account, query: query, born: now}
	return idemEntry{}, false, true
}

// finish guarda lo que se contestó.
func (s *idemStore) finish(id string, status int, header http.Header, resp []byte, body [sha256.Size]byte, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[id]
	if e == nil {
		return
	}
	e.done, e.status, e.header, e.body, e.born = true, status, header, body, now
	if len(resp) > idemMaxResponse {
		e.dropped = true
		return
	}
	e.resp = bytes.Clone(resp)
	s.trim(e.account, 0, 0, id, now)
}

// abort olvida una petición que no acabó bien: se puede repetir con la misma clave.
func (s *idemStore) abort(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[id]; e != nil && !e.done {
		delete(s.m, id)
	}
}

// trim tira lo caducado y deja sitio para n entradas y size bytes más, primero en el cupo de la cuenta (tirando lo suyo más viejo)
// y después en el total. keep no se tira. Falso: lo que ocupa el sitio está en curso.
func (s *idemStore) trim(account uuid.UUID, n, size int, keep string, now time.Time) bool {
	var ownN, ownSize, allN, allSize int
	for id, e := range s.m {
		if e.done && now.Sub(e.born) >= idemTTL {
			delete(s.m, id)
			continue
		}
		allN, allSize = allN+1, allSize+e.size()
		if e.account == account {
			ownN, ownSize = ownN+1, ownSize+e.size()
		}
	}
	// oldest tira la terminada más vieja (de owner, o de cualquiera si es nil) y la devuelve.
	oldest := func(owner *uuid.UUID) *idemEntry {
		var pick string
		var found *idemEntry
		for id, e := range s.m {
			if e.done && id != keep && (owner == nil || e.account == *owner) && (found == nil || e.born.Before(found.born)) {
				pick, found = id, e
			}
		}
		if found != nil {
			delete(s.m, pick)
		}
		return found
	}
	for ownN+n > idemOwnEntries || ownSize+size > idemOwnBytes {
		e := oldest(&account)
		if e == nil {
			return false
		}
		ownN, ownSize = ownN-1, ownSize-e.size()
		allN, allSize = allN-1, allSize-e.size()
	}
	for allN+n > idemMaxEntries || allSize+size > idemMaxBytes {
		e := oldest(nil)
		if e == nil {
			return false
		}
		allN, allSize = allN-1, allSize-e.size()
	}
	return true
}

// ---- cuerpo ----

// idemBody calcula la huella del cuerpo mientras la ruta lo lee.
type idemBody struct {
	rc  io.ReadCloser
	h   hash.Hash
	err error // el último de la lectura; io.EOF: se leyó entero
}

func (b *idemBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	b.h.Write(p[:n])
	if err != nil {
		b.err = err
	}
	return n, err
}

func (b *idemBody) Close() error { return b.rc.Close() }

// sum lee lo que la ruta dejó sin leer y devuelve la huella de todo. Falso: no se pudo leer entero.
func (b *idemBody) sum(w http.ResponseWriter) (out [sha256.Size]byte, whole bool) {
	if b.err == nil {
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(idemReadTime))
		_, _ = io.Copy(io.Discard, io.LimitReader(b, idemMaxBody()+1))
		if errors.Is(b.err, io.EOF) {
			_ = rc.SetReadDeadline(time.Time{})
		}
	}
	if !errors.Is(b.err, io.EOF) {
		return out, false
	}
	b.h.Sum(out[:0])
	return out, true
}

// idemMaxBody es el cuerpo más grande que acepta una ruta de las que pasan por aquí.
func idemMaxBody() int64 { return max(16<<20, MaxProposalBody()) }

// ---- puerta ----

// idempotent va detrás de todas las comprobaciones de need y delante de la ruta.
func (a *API) idempotent(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		key := r.Header.Get("Idempotency-Key")
		bw, buffered := w.(*bufWriter)
		if key == "" || r.Method != http.MethodPost || idemSkip[r.Pattern] || !buffered || c.token == nil || c.token.Token.ID == uuid.Nil {
			h(w, r, c)
			return
		}
		if len(key) > maxIdempotencyKey {
			fail(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key admite hasta "+strconv.Itoa(maxIdempotencyKey)+" caracteres.")
			return
		}
		scope, readable := a.idemScope(r, c)
		if !readable { // quien no puede leerlo no recibe nada guardado: la ruta contesta lo de siempre
			h(w, r, c)
			return
		}
		sum := sha256.Sum256([]byte(c.actor.ID.String() + "\x00" + c.token.Token.ID.String() + "\x00" + r.Method + "\x00" + r.URL.EscapedPath() + "\x00" + scope + "\x00" + key))
		id := hex.EncodeToString(sum[:])
		query := sha256.Sum256([]byte(r.URL.RawQuery))
		prior, found, room := a.idem.begin(id, c.payer, query, time.Now())
		switch {
		case found:
			idemRepeat(w, r, prior, query)
		case !room:
			failCap(w, http.StatusTooManyRequests, "rate_limited", "Tienes demasiados envíos con Idempotency-Key a la vez (caben "+strconv.Itoa(idemOwnEntries)+" por cuenta). Espera 5 s.",
				capDetails{Resource: "idempotent_in_flight", Limit: idemOwnEntries, RetryAfter: 5})
		default:
			a.idemFirst(bw, r, c, h, id)
		}
	}
}

// idemScope es el proyecto o la organización de la ruta, si quien llama lo puede leer (sin ninguno de los dos, lo suyo).
func (a *API) idemScope(r *http.Request, c caller) (string, bool) {
	ctx := r.Context()
	slug := r.PathValue("org")
	if slug == "" {
		return "", true
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, slug)
	if err != nil {
		return "", false
	}
	if project := r.PathValue("project"); project != "" {
		p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: project})
		if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
			return "", false
		}
		return p.ID.String(), true
	}
	role, err := a.d.Authz.OrgRole(ctx, c.actor, org.ID)
	if (err != nil || role == authz.RoleNone) && !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		return "", false
	}
	return org.ID.String(), true
}

// idemRepeat contesta a una clave ya vista.
func idemRepeat(w http.ResponseWriter, r *http.Request, prior idemEntry, query [sha256.Size]byte) {
	reused := func() {
		fail(w, http.StatusUnprocessableEntity, "idempotency_key_reused", "Esa Idempotency-Key ya se usó con otro cuerpo u otra consulta. No se hizo nada.")
	}
	switch {
	case prior.query != query:
		reused()
		return
	case !prior.done:
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusConflict, "request_in_progress", "Ese envío todavía se está atendiendo. Espera unos segundos y repítelo.")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(idemReadTime))
	h := sha256.New()
	_, err := io.Copy(h, http.MaxBytesReader(w, r.Body, idemMaxBody()))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		reused()
		return
	case err != nil:
		w.Header().Set("Connection", "close")
		fail(w, http.StatusRequestTimeout, "too_slow", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo.")
		return
	}
	_ = rc.SetReadDeadline(time.Time{})
	if !bytes.Equal(h.Sum(nil), prior.body[:]) {
		reused()
		return
	}
	if prior.dropped {
		fail(w, http.StatusConflict, "idempotency_response_not_saved", "Ese envío ya se hizo, pero su respuesta era demasiado grande para guardarla: léela con un GET. No se repitió nada.")
		return
	}
	for k, v := range prior.header {
		w.Header()[k] = slices.Clone(v)
	}
	w.Header().Set("Idempotency-Replayed", "true")
	w.WriteHeader(prior.status)
	_, _ = w.Write(prior.resp)
}

// idemFirst atiende la petición y, si salió bien, la recuerda.
func (a *API) idemFirst(w *bufWriter, r *http.Request, c caller, h handler, id string) {
	defer a.idem.abort(id) // no toca lo que terminó
	// Con clave, un corte de quien llama no deja el trabajo a medias: termina, y el reintento recibe la respuesta. El plazo sigue.
	ctx := context.WithoutCancel(r.Context())
	if d, ok := r.Context().Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, d)
		defer cancel()
	}
	r = r.WithContext(ctx)
	body := &idemBody{rc: r.Body, h: sha256.New()}
	r.Body = body
	before := w.Header().Clone()
	h(w, r, c)
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	if w.sent || status < 200 || status > 299 {
		return
	}
	sum, whole := body.sum(w)
	if !whole {
		return
	}
	set := http.Header{}
	for k, v := range w.Header() {
		if !slices.Equal(before[k], v) {
			set[k] = slices.Clone(v)
		}
	}
	a.idem.finish(id, status, set, w.body.Bytes(), sum, time.Now())
}
