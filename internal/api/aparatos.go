package api

// Sesiones y aparatos (internal/aparatos): la misma lista que en /ajustes/sesiones. La persona ve lo suyo y lo de sus agentes,
// y su token necesita account.sessions; el token de un agente ve y cierra solo lo del agente.
//
//	GET    /api/v1/user/sessions              todo lo que puede actuar sin volver a entrar
//	DELETE /api/v1/user/sessions/{kind}/{id}  cierra una
//	POST   /api/v1/user/sessions/close-all    cierra todo lo de una cuenta menos la credencial con la que se pide

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/aparatos"
	"jighub/internal/authz"
)

const sessionsRoute = "/api/v1/user/sessions"

func (a *API) registerAccountSessions() {
	a.handle("GET "+sessionsRoute, a.need(a.accountSessionList))
	a.handle("DELETE "+sessionsRoute+"/{kind}/{id}", a.need(a.accountSessionClose))
	a.handle("POST "+sessionsRoute+"/close-all", a.need(a.accountSessionCloseAll))
}

type accountSessionJSON struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`    // web | jh | jig | aplicacion | token
	Account    string     `json:"account"` // con qué cuenta actúa
	Agent      bool       `json:"agent"`
	Name       string     `json:"name"`
	System     string     `json:"system,omitempty"`
	ApprovedBy string     `json:"approved_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"` // ya pasada: no puede actuar (jh, jig o aplicación sin usar)
	IP         string     `json:"ip,omitempty"`         // desde donde se abrió
	LastIP     string     `json:"last_ip,omitempty"`    // desde donde se usó por última vez
	Current    bool       `json:"current"`              // la credencial de esta petición
}

type accountSessionListJSON struct {
	Sessions []accountSessionJSON `json:"sessions"`
}

type accountCloseAllIn struct {
	Account string `json:"account,omitempty"` // nombre de un agente a tu cargo; vacío: tu cuenta
}

type accountClosedJSON struct {
	Closed int    `json:"closed"`
	Note   string `json:"note,omitempty"` // lo que este cierre no corta
}

func when(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func accountSessionView(x aparatos.Item) accountSessionJSON {
	return accountSessionJSON{ID: x.ID.String(), Kind: string(x.Kind), Account: x.Handle, Agent: x.Agent, Name: x.Name, System: x.System,
		ApprovedBy: x.ApprovedBy, CreatedAt: x.Created, LastUsedAt: when(x.LastUsed), ExpiresAt: when(x.Expires), IP: x.IP, LastIP: x.LastIP,
		Current: x.Current}
}

// sessionsViewer deja pasar a quien puede y dice quién es; si no, ya contestó.
func (a *API) sessionsViewer(w http.ResponseWriter, r *http.Request, c caller) (*aparatos.Service, aparatos.Viewer, bool) {
	v := aparatos.Viewer{Actor: c.actor, IP: c.ip}
	if c.token != nil {
		v.TokenID = c.token.Token.ID
	}
	if a.d.Sessions == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las sesiones no están disponibles en este servidor.")
		return nil, v, false
	}
	if !aparatos.Allowed(r.Context(), a.d.Authz, c.actor) {
		a.deny(w, r, c, authz.AccountSessions, "user", c.actor.Handle)
		return nil, v, false
	}
	return a.d.Sessions, v, true
}

func (a *API) accountSessionList(w http.ResponseWriter, r *http.Request, c caller) {
	svc, v, good := a.sessionsViewer(w, r, c)
	if !good {
		return
	}
	items, err := svc.List(r.Context(), v)
	if err != nil {
		a.accountSessionFail(w, r, err)
		return
	}
	out := accountSessionListJSON{Sessions: make([]accountSessionJSON, 0, len(items))}
	for _, x := range items {
		out.Sessions = append(out.Sessions, accountSessionView(x))
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

func (a *API) accountSessionClose(w http.ResponseWriter, r *http.Request, c caller) {
	svc, v, good := a.sessionsViewer(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.accountSessionFail(w, r, aparatos.ErrNotFound)
		return
	}
	if _, err := svc.Close(r.Context(), v, aparatos.Kind(r.PathValue("kind")), id); err != nil {
		a.accountSessionFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) accountSessionCloseAll(w http.ResponseWriter, r *http.Request, c caller) {
	svc, v, good := a.sessionsViewer(w, r, c)
	if !good {
		return
	}
	var in accountCloseAllIn
	if !readStrict(w, r, &in) {
		return
	}
	n, err := svc.CloseAll(r.Context(), v, in.Account)
	if err != nil {
		a.accountSessionFail(w, r, err)
		return
	}
	out := accountClosedJSON{Closed: n}
	// Una persona que cierra lo suyo no toca lo de sus agentes, y conviene que no crea lo contrario.
	if who := strings.TrimPrefix(strings.TrimSpace(in.Account), "@"); c.actor.IsHuman() && (who == "" || strings.EqualFold(who, c.actor.Handle)) {
		out.Note = said(w, "Tus agentes y sus tokens siguen activos. Para pararlos: "+strings.TrimRight(a.d.BaseURL, "/")+"/ajustes/agentes")
	}
	ok(w, out)
}

func (a *API) accountSessionFail(w http.ResponseWriter, r *http.Request, err error) {
	slog.DebugContext(r.Context(), "api: sesiones y aparatos", "error", err)
	a.failAccounts(w, err)
}
