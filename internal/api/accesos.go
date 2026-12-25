package api

// Revisión de accesos de la instalación: GET /api/v1/instance/accounts. Sin correos ni nombres completos. Cada cuenta trae con
// qué versión de jh y de jig entró por última vez (internal/apiusage/clientes.go).

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/cuentas"
)

// instanceAccountRows es cuántas cuentas caben en una respuesta; con más, `truncated` lo dice y la web las baja todas en CSV.
const instanceAccountRows = 2000

func (a *API) registerInstanceAccounts() {
	a.handle("GET /api/v1/instance/accounts", a.need(a.instanceAccounts))
}

// SetInstanceAccounts conecta la lista; sin ella la ruta contesta 503.
func (a *API) SetInstanceAccounts(f func(context.Context, cuentas.Filtro) ([]cuentas.Cuenta, error)) {
	a.accountList = f
}

type instanceAccountJSON struct {
	Handle     string     `json:"handle"`
	Kind       string     `json:"kind"`
	Admin      bool       `json:"admin"`
	Disabled   bool       `json:"disabled"`
	TOTP       bool       `json:"totp"`
	Passkeys   int64      `json:"passkeys"`
	Identities int64      `json:"identities"`
	Sessions   int64      `json:"sessions"`
	Tokens     int64      `json:"tokens"`
	LastActive *time.Time `json:"last_active,omitempty"`
	// Clients es la última versión de cada programa vista a la cuenta.
	Clients []instanceClientJSON `json:"clients,omitempty"`
}

type instanceClientJSON struct {
	Client  string    `json:"client"`            // jh | jig
	Version string    `json:"version,omitempty"` // vacía: el programa no la dijo
	SeenAt  time.Time `json:"seen_at"`
}

type instanceAccountsJSON struct {
	Accounts  []instanceAccountJSON `json:"accounts"`
	Total     int                   `json:"total"`
	Truncated bool                  `json:"truncated"`
}

func (a *API) instanceAccounts(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "accounts")
		return
	}
	if a.accountList == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no enseña sus accesos por la API.")
		return
	}
	q := r.URL.Query()
	f := cuentas.Filtro{Administran: q.Get("admins") == "true", SinSegundoPaso: q.Get("without_2fa") == "true"}
	if v := q.Get("inactive_days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > cuentas.MaxDias {
			fail(w, http.StatusBadRequest, "invalid_request", "`inactive_days` es un número de días mayor que cero.")
			return
		}
		f.SinActividad = n
	}
	list, err := a.accountList(r.Context(), f)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer la lista de accesos.")
		return
	}
	rows := list[:min(len(list), instanceAccountRows)]
	handles := make([]string, len(rows))
	for i, x := range rows {
		handles[i] = x.Usuario
	}
	seen, err := a.d.Q.ListClientVersions(r.Context(), handles)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer la lista de accesos.")
		return
	}
	clients := map[string][]instanceClientJSON{}
	for _, v := range seen {
		clients[v.Handle] = append(clients[v.Handle], instanceClientJSON{Client: v.Client, Version: v.Version, SeenAt: v.SeenAt.Time.UTC()})
	}
	out := instanceAccountsJSON{Accounts: []instanceAccountJSON{}, Total: len(list), Truncated: len(list) > instanceAccountRows}
	for _, x := range rows {
		out.Accounts = append(out.Accounts, instanceAccountJSON{Handle: x.Usuario, Kind: x.Tipo, Admin: x.Administra, Disabled: x.Desactivada,
			TOTP: x.Totp, Passkeys: x.Passkeys, Identities: x.Entradas, Sessions: x.Sesiones, Tokens: x.Keys, LastActive: x.Actividad,
			Clients: clients[x.Usuario]})
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.InstanceAccountsRead, ResourceKind: "instance", ResourceID: "cuentas", IP: c.ip,
		Detail: map[string]any{"cuentas": len(out.Accounts), "origen": "api"}}.By(c.actor))
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
