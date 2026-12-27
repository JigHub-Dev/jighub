package api

// `Idempotency-Key` en los POST autenticados: un agente que reintenta tras un corte no duplica issues, comentarios, propuestas ni
// versiones. Está aquí una sola vez y lo aplica la puerta común (need), ya pasados el token, el ritmo, el SSO, el alcance del
// agente, el archivado y las secciones. La respuesta 2xx se recuerda en la base (internal/idempotencia), atada al token, al
// método, a la ruta y al proyecto u organización que hay en ella; solo se repite a quien todavía puede leerlos. La petición no se
// junta en memoria: se guarda la huella de su cuerpo, calculada mientras la ruta lo lee.
//
// Una clave solo se suelta cuando consta que no se hizo nada: un 4xx, o un 5xx de los de averia.NothingDone. Tras otro 5xx (o un
// pánico) puede que sí se haya hecho: se anota así y repetirla da 409 `idempotency_outcome_unknown`, sin ejecutar, hasta que la
// anotación caduca.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/averia"
	"jighub/internal/idempotencia"
	"jighub/internal/store"
)

const (
	idemReadTime  = time.Minute
	idemStoreTime = 5 * time.Second
	// idemLooseLease es cuánto se reserva un envío sin plazo propio.
	idemLooseLease = 20 * time.Minute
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
	"POST /api/v1/projects/{org}/{project}/discussions/import":                   true,
	"POST /api/v1/projects/{org}/{project}/wiki/import":                          true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/sarif":          true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/coverage":       true,
	"POST /api/v1/projects/{org}/{project}/changes/{tx}/analysis/junit":          true,
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/analysis/sarif":    true,
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/analysis/coverage": true,
	"POST /api/v1/projects/{org}/{project}/proposals/{number}/analysis/junit":    true,
}

// ---- reserva ----

// idemLease es cuánto se guarda el sitio de una petición en curso: lo que le queda de plazo y un minuto. Si el proceso muere a
// medias, pasado ese tiempo la clave queda libre.
func idemLease(ctx context.Context) time.Duration {
	if d, ok := ctx.Deadline(); ok {
		return max(time.Until(d), 0) + time.Minute
	}
	return idemLooseLease
}

// idemKeep anota lo contestado. Se llama con el envío ya hecho, o sin saber si se hizo: si la base no lo guarda, la clave sigue
// reservada hasta que pase su plazo, para que un reintento inmediato no lo haga otra vez.
func (a *API) idemKeep(ctx context.Context, k idempotencia.Kind, id string, claim uuid.UUID, status int, header http.Header, resp, body []byte) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), idemStoreTime)
	defer cancel()
	if err := a.idem.Finish(ctx, k, id, claim, status, header, resp, body); err != nil {
		slog.ErrorContext(ctx, "no se pudo guardar la respuesta de una Idempotency-Key", "error", err)
	}
}

// idemRelease suelta un envío que consta que no hizo nada: se puede repetir con la misma clave.
func (a *API) idemRelease(ctx context.Context, id string, claim uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), idemStoreTime)
	defer cancel()
	if err := a.idem.Release(ctx, id, claim); err != nil {
		slog.ErrorContext(ctx, "no se pudo soltar una Idempotency-Key", "error", err)
	}
}

// idemFailed contesta cuando no se pudo reservar la clave: sin reserva no se atiende.
func idemFailed(w http.ResponseWriter, r *http.Request, err error, limit int) {
	if errors.Is(err, idempotencia.ErrFull) {
		failCap(w, http.StatusTooManyRequests, "rate_limited", "Tienes demasiados envíos con Idempotency-Key a la vez (caben "+strconv.Itoa(limit)+" por cuenta). Espera 5 s.",
			capDetails{Resource: "idempotent_in_flight", Limit: int64(limit), RetryAfter: 5})
		return
	}
	slog.ErrorContext(r.Context(), "no se pudo reservar una Idempotency-Key", "error", err)
	w.Header().Set("Retry-After", "5")
	fail(w, http.StatusServiceUnavailable, "server_busy", "No se pudo comprobar la Idempotency-Key: no se hizo nada. Repítelo en unos segundos.")
}

const (
	idemReusedText  = "Esa Idempotency-Key ya se usó con otro cuerpo u otra consulta. No se hizo nada."
	idemRunningText = "Ese envío todavía se está atendiendo. Espera unos segundos y repítelo. Si el servidor se reinició a medias, la clave queda libre en unos minutos: comprueba entonces si se hizo."
	idemDoubtText   = "Ese envío falló por nuestra parte y puede que sí se haya hecho: compruébalo con un GET antes de repetirlo. No se repitió nada. Si no se hizo, repítelo con otra Idempotency-Key, o con la misma pasados 10 minutos."
	idemLostText    = "Ese envío ya se hizo, pero su respuesta no se guardó (la petición o la respuesta no se pudo conservar entera, o cambió la clave de la instalación): léela con un GET. No se repitió nada."
)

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
		scope, readable, err := a.idemScope(r, c)
		if err != nil { // sin saber qué clave es no se sabe si ya se hizo: no se atiende
			idemFailed(w, r, err, idempotencia.Posts.Entries)
			return
		}
		if !readable { // quien no puede leerlo no recibe nada guardado: la ruta contesta lo de siempre
			h(w, r, c)
			return
		}
		sum := sha256.Sum256([]byte(c.actor.ID.String() + "\x00" + c.token.Token.ID.String() + "\x00" + r.Method + "\x00" + r.URL.EscapedPath() + "\x00" + scope + "\x00" + key))
		id := hex.EncodeToString(sum[:])
		query := sha256.Sum256([]byte(r.URL.RawQuery))
		claim, prior, err := a.idem.Begin(r.Context(), idempotencia.Posts, id, c.payer, query[:], nil, idemLease(r.Context()))
		switch {
		case err != nil:
			idemFailed(w, r, err, idempotencia.Posts.Entries)
		case prior != nil:
			idemRepeat(w, r, *prior, query)
		default:
			a.idemFirst(bw, r, c, h, id, claim)
		}
	}
}

// idemScope es el proyecto o la organización de la ruta, si quien llama lo puede leer (sin ninguno de los dos, lo suyo). Un
// error es que no se pudo consultar, que no es lo mismo que no existir o no poder leerlo.
func (a *API) idemScope(r *http.Request, c caller) (scope string, readable bool, err error) {
	ctx := r.Context()
	slug := r.PathValue("org")
	if slug == "" {
		return "", true, nil
	}
	org, err := a.d.Q.GetOrgBySlug(ctx, slug)
	if err != nil {
		return "", false, idemLookupError(err)
	}
	if project := r.PathValue("project"); project != "" {
		p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: project})
		if err != nil {
			return "", false, idemLookupError(err)
		}
		d, err := a.d.Authz.Decide(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p))
		if err != nil || !d.Allowed {
			return "", false, err
		}
		return p.ID.String(), true, nil
	}
	role, err := a.d.Authz.OrgRole(ctx, c.actor, org.ID)
	if err != nil {
		return "", false, err
	}
	if role == authz.RoleNone {
		d, err := a.d.Authz.Decide(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID))
		if err != nil || !d.Allowed {
			return "", false, err
		}
	}
	return org.ID.String(), true, nil
}

// idemLookupError deja en nil el «no hay tal fila»: eso lo contesta la ruta.
func idemLookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// idemRepeat contesta a una clave ya vista.
func idemRepeat(w http.ResponseWriter, r *http.Request, prior idempotencia.Prior, query [sha256.Size]byte) {
	reused := func() { fail(w, http.StatusUnprocessableEntity, "idempotency_key_reused", idemReusedText) }
	switch {
	case !bytes.Equal(prior.Query, query[:]):
		reused()
		return
	case !prior.Done:
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusConflict, "request_in_progress", idemRunningText)
		return
	case prior.Status >= http.StatusInternalServerError && prior.Body == nil:
		idemDoubted(w)
		return
	case prior.Body == nil: // se hizo sin que el cuerpo llegara entero: no hay con qué comparar
		fail(w, http.StatusConflict, "idempotency_response_not_saved", idemLostText)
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
	if !bytes.Equal(h.Sum(nil), prior.Body) {
		reused()
		return
	}
	if prior.Status >= http.StatusInternalServerError {
		idemDoubted(w)
		return
	}
	if prior.Lost {
		fail(w, http.StatusConflict, "idempotency_response_not_saved", idemLostText)
		return
	}
	for k, v := range prior.Header {
		w.Header()[k] = slices.Clone(v)
	}
	w.Header().Set("Idempotency-Replayed", "true")
	w.WriteHeader(prior.Status)
	_, _ = w.Write(prior.Response)
}

// idemDoubted contesta a una clave cuyo envío falló sin saberse si se hizo.
func idemDoubted(w http.ResponseWriter) {
	fail(w, http.StatusConflict, "idempotency_outcome_unknown", idemDoubtText)
}

// idemCode es el `error.code` de una respuesta de fallo; «» si no lo trae.
func idemCode(body []byte) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return e.Error.Code
}

// idemFirst atiende la petición y la recuerda si salió bien o si no se sabe qué llegó a hacer.
func (a *API) idemFirst(w *bufWriter, r *http.Request, c caller, h handler, id string, claim uuid.UUID) {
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
	// Sin el cuerpo entero no hay huella, pero la clave se queda igual.
	digest := func() []byte {
		if sum, whole := body.sum(w); whole {
			return sum[:]
		}
		return nil
	}
	answered := false
	defer func() { // un pánico: la ruta pudo haber hecho ya lo suyo
		if !answered {
			a.idemKeep(r.Context(), idempotencia.Posts, id, claim, http.StatusInternalServerError, nil, nil, digest())
		}
	}()
	h(w, r, c)
	answered = true
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	switch {
	case w.sent:
		a.idemRelease(r.Context(), id, claim)
	case status >= http.StatusInternalServerError:
		if averia.NothingDone(r.Context(), idemCode(w.body.Bytes())) {
			a.idemRelease(r.Context(), id, claim)
			return
		}
		a.idemKeep(r.Context(), idempotencia.Posts, id, claim, status, nil, nil, digest())
	case status < 200 || status > 299:
		a.idemRelease(r.Context(), id, claim)
	default:
		sum := digest()
		set := http.Header{}
		for k, v := range w.Header() {
			if !slices.Equal(before[k], v) {
				set[k] = slices.Clone(v)
			}
		}
		a.idemKeep(r.Context(), idempotencia.Posts, id, claim, status, set, w.body.Bytes(), sum)
	}
}
