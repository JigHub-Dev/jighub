package api

// Secretos de jighub a la vista. Anular uno presentándolo (internal/tokens/filtrado.go) va sin token de sesión: quien lo
// encontró no tiene por qué tener cuenta, la respuesta es la misma valiera o no y los intentos por dirección están contados.
// Los que jighub vio escritos (internal/tokens/hallados.go) los lista y anula quien responde por ellos.
//
//	POST /api/v1/credentials/revoke
//	GET  /api/v1/user/leaked-tokens
//	POST /api/v1/user/leaked-tokens/{id}/revoke

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/aparatos"
	"jighub/internal/authz"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

const (
	revokeHeldRoute = "/api/v1/credentials/revoke"
	// revokeHeldPerMinute son los intentos por minuto de una dirección.
	revokeHeldPerMinute = 10
	revokeHeldMessage   = "Si era un secreto de jighub que valía, ya no vale y quien responde por él está avisado."
)

type revokeHeldIn struct {
	// Token es el secreto entero.
	Token string `json:"token"`
}

type revokeHeldOut struct {
	Message string `json:"message"`
}

func (a *API) registerHeldRevoke() {
	a.handle("POST "+revokeHeldRoute, a.revokeHeld)
	a.handle("GET "+exposedRoute, a.need(a.exposedList))
	a.handle("POST "+exposedRoute+"/{id}/revoke", a.need(a.exposedRevoke))
}

const exposedRoute = "/api/v1/user/leaked-tokens"

type exposedJSON struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"` // token | autorizacion | scim | secreto_de_aplicacion | enlace
	Name    string    `json:"name"`
	Account string    `json:"account,omitempty"` // con qué cuenta actúa; vacío: es de una organización
	Where   string    `json:"where"`
	FoundAt time.Time `json:"found_at"`
}

type exposedListJSON struct {
	Exposed []exposedJSON `json:"exposed"`
	// Truncated: hay más de los que salen; al anular estos salen los demás.
	Truncated bool `json:"truncated"`
}

func init() {
	for _, route := range []string{"GET " + exposedRoute, "POST " + exposedRoute + "/{id}/revoke"} {
		crossOrg[route] = "son las credenciales de quien las pide y de lo que responde, en cualquier organización"
	}
	docs["GET "+exposedRoute] = opDoc{Tag: tCuenta, Summary: "Secretos tuyos vistos a la vista", Perm: authz.AccountSessions, Resp: exposedListJSON{},
		Desc: "Las credenciales que todavía valen y cuyo secreto jighub vio escrito (código, issues, propuestas, discusiones o comentarios): las " +
			"tuyas, las de tus agentes y las de las organizaciones que posees (estas piden además org.security.read). `where` solo nombra proyectos " +
			"que puedes leer. Ningún campo lleva el secreto."}
	docs["POST "+exposedRoute+"/{id}/revoke"] = opDoc{Tag: tCuenta, Summary: "Anular una credencial vista a la vista", Perm: authz.AccountSessions, Status: http.StatusNoContent,
		Desc: "Anula la credencial de ese hallazgo. No se deshace. 404 si no es tuya, ya no vale o no existe. 403 con un token si es de una " +
			"organización (SCIM, aplicaciones, enlaces): esas se anulan desde la web."}
	crossOrg["POST "+revokeHeldRoute] = "el secreto presentado puede ser de cualquier cuenta u organización y se busca por su huella"
	docs["POST "+revokeHeldRoute] = opDoc{Tag: tCuenta, Summary: "Anular un secreto que se quedó a la vista", Public: true, Perm: authz.Action(""),
		Body: revokeHeldIn{}, Resp: revokeHeldOut{},
		Desc: "Quien tiene en la mano un token, secreto de aplicación o enlace de jighub (`jh_pat_`, `jh_agt_`, `jh_oat_`, `jh_ort_`, " +
			"`jh_scim_`, `jh_ocs_`, `jh_inv_`) lo anula mandándolo en `token`, sea suyo o no y sin autenticarse. Contesta lo mismo " +
			"exista o no: no dice de quién es ni si valía. Quien responde por él recibe un aviso de seguridad. Deja de valer al " +
			"instante y no se deshace. 10 intentos por minuto y dirección; después, 429."}
}

func (a *API) revokeHeld(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ip := ipOf(r)
	if _, reset, ok := a.lim.take("held:"+tope.OriginKey(ip), revokeHeldPerMinute); !ok {
		retry := max(time.Until(reset), time.Second)
		tope.SetRetryAfter(w.Header(), retry)
		fail(w, http.StatusTooManyRequests, "rate_limited", "Demasiados intentos desde tu dirección; espera "+tope.Wait(retry)+".")
		return
	}
	if a.d.Tokens == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los tokens no están disponibles en este servidor.")
		return
	}
	var in revokeHeldIn
	// Ni el error de lectura ni ningún otro mensaje citan lo recibido.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in) != nil || !tokens.Presentable(strings.TrimSpace(in.Token)) {
		fail(w, http.StatusBadRequest, "invalid_request", "Manda {\"token\": \"…\"} con el secreto de jighub entero (empieza por jh_).")
		return
	}
	if err := a.d.Tokens.RevokeByHolder(r.Context(), strings.TrimSpace(in.Token), ip); err != nil {
		slog.ErrorContext(r.Context(), "api: anular un secreto presentado", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar. Vuelve a intentarlo.")
		return
	}
	ok(w, revokeHeldOut{Message: revokeHeldMessage})
}

// exposedViewer deja pasar con la misma regla que las sesiones y credenciales de la cuenta.
func (a *API) exposedViewer(w http.ResponseWriter, r *http.Request, c caller) bool {
	if a.d.Tokens == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los tokens no están disponibles en este servidor.")
		return false
	}
	if !aparatos.Allowed(r.Context(), a.d.Authz, c.actor) {
		a.deny(w, r, c, authz.AccountSessions, "user", c.actor.Handle)
		return false
	}
	return true
}

func (a *API) exposedList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.exposedViewer(w, r, c) {
		return
	}
	found, truncated, err := a.d.Tokens.Exposed(r.Context(), c.actor)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := exposedListJSON{Exposed: make([]exposedJSON, 0, len(found)), Truncated: truncated}
	for _, x := range found {
		out.Exposed = append(out.Exposed, exposedJSON{ID: x.ID.String(), Kind: x.Kind, Name: x.Name, Account: x.Holder, Where: x.Where, FoundAt: x.Found})
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

func (a *API) exposedRevoke(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.exposedViewer(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failAccounts(w, tokens.ErrNoExposed)
		return
	}
	if err := a.d.Tokens.RevokeExposed(r.Context(), c.actor, c.ip, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
