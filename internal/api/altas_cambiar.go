package api

// Cerrar las altas por la API: PUT /api/v1/instance/registration, lo mismo que guardar en /admin/altas. Solo lo pone quien
// administra la instalación, y solo cierra: abrir más se hace en la configuración del servidor (accounts.SetSignupRules).

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// registrationIn: lo que no venga se queda como está; una lista vacía la quita.
type registrationIn struct {
	ClosedByAdmin *string   `json:"closed_by_admin,omitempty"` // "", invite o closed
	AdminDomains  *[]string `json:"admin_domains,omitempty"`
	AdminBlocked  *[]string `json:"admin_blocked_domains,omitempty"`
}

func init() {
	docs["PUT /api/v1/instance/registration"] = opDoc{Tag: tCuenta, Summary: "Cerrar las altas", Perm: authz.InstanceManage, Body: registrationIn{}, Resp: RegistrationStatus{},
		Desc: "`closed_by_admin`: `invite`, `closed` o vacío (lo que diga la configuración). `admin_domains`: si la lista no está vacía, solo se dan de alta por su cuenta correos de esos dominios. `admin_blocked_domains`: dominios, con sus subdominios, que no abren cuenta. Lo que no venga se queda como está y `[]` quita la lista. Solo cierra: nunca abre más que la configuración. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones y con `instance.manage`."}
}

func (a *API) instanceRegistrationPut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "registration")
		return
	}
	if !a.accountsReady(w) {
		return
	}
	if a.registration == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja sus altas por la API.")
		return
	}
	var in registrationIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.ClosedByAdmin == nil && in.AdminDomains == nil && in.AdminBlocked == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di qué cerrar: `closed_by_admin`, `admin_domains` o `admin_blocked_domains`.")
		return
	}
	now, err := a.registration(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer quién puede crear cuentas.")
		return
	}
	rules, err := accounts.ReadSignupRules(r.Context(), a.d.Q)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer quién puede crear cuentas.")
		return
	}
	if in.ClosedByAdmin != nil {
		rules.Policy = *in.ClosedByAdmin
		switch rules.Policy {
		case "invite", "closed":
			if accounts.StricterPolicy(now.Configured, rules.Policy) == now.Configured {
				rules.Policy = "" // la configuración ya cierra tanto o más
			}
		}
	}
	for _, list := range []struct {
		from *[]string
		to   *[]string
	}{{in.AdminDomains, &rules.Domains}, {in.AdminBlocked, &rules.Blocked}} {
		if list.from == nil {
			continue
		}
		if *list.to, err = accounts.ParseDomains(strings.Join(*list.from, " ")); err != nil {
			a.failAccounts(w, err)
			return
		}
	}
	if err := a.d.Accounts.SetSignupRules(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, rules, now.ConfigDomains); err != nil {
		a.failAccounts(w, err)
		return
	}
	a.instanceRegistration(w, r, c)
}
