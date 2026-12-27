package api

// Correo de prueba: POST /api/v1/instance/mail-test. Va siempre a la dirección de la cuenta del token.

import (
	"context"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/comprobar"
	"jighub/internal/idioma"
)

func (a *API) registerMailTest() {
	a.handle("POST /api/v1/instance/mail-test", a.need(a.mailTestSend))
}

// SetMailTest conecta la prueba; sin ella la ruta contesta 503.
func (a *API) SetMailTest(f func(context.Context, string) []comprobar.Resultado) { a.mailTest = f }

type mailCheckJSON struct {
	State  string `json:"state"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	Remedy string `json:"remedy,omitempty"`
}

type mailTestJSON struct {
	OK      bool            `json:"ok"`
	Results []mailCheckJSON `json:"results"`
}

func (a *API) mailTestSend(w http.ResponseWriter, r *http.Request, c caller) {
	// Manda un mensaje: un token solo de lectura no basta.
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "mail")
		return
	}
	if a.mailTest == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no prueba el correo por la API.")
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer tu cuenta.")
		return
	}
	if u.Email == nil || *u.Email == "" {
		fail(w, http.StatusConflict, "no_email", "Tu cuenta no tiene correo: ponle uno en Ajustes y vuelve a probar.")
		return
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.MailTested, ResourceKind: "instance", ResourceID: "correo", IP: c.ip}.By(c.actor))
	out := mailTestJSON{OK: true, Results: []mailCheckJSON{}}
	for _, res := range a.mailTest(idioma.Con(r.Context(), string(idioma.ES)), *u.Email) {
		if res.Estado == comprobar.Mal {
			out.OK = false
		}
		out.Results = append(out.Results, mailCheckJSON{State: res.Estado.String(), Name: res.Nombre, Detail: res.Detalle, Remedy: res.Remedio})
	}
	ok(w, out)
}
