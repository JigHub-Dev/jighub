package api

// Informe de soporte de la instalación: GET /api/v1/instance/support, el mismo texto que /admin/diagnostico y «jighub admin
// diagnostico». Sin secretos ni datos personales.

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
)

func (a *API) registerSupport() {
	a.handle("GET /api/v1/instance/support", a.need(a.instanceSupport))
}

// SetSupportReport conecta quien arma el informe; sin él la ruta contesta 503.
func (a *API) SetSupportReport(f func(context.Context) string) { a.support = f }

type supportReportJSON struct {
	Filename string `json:"filename"`
	Report   string `json:"report"`
}

// instanceOwner pide lo mismo que las comprobaciones (salud.go): la persona que administra la instalación, con un token sin
// recortar a unos proyectos u organizaciones.
func (a *API) instanceOwner(ctx context.Context, c caller) bool {
	t := c.actor.Token
	narrowed := t != nil && (len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 || t.PerProject != nil || t.Only != nil)
	return c.actor.IsHuman() && c.actor.Admin && !narrowed && a.d.Authz.Can(ctx, c.actor, authz.InstanceManage, authz.UserRes(c.actor.ID))
}

func (a *API) instanceSupport(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "support")
		return
	}
	if a.support == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no prepara informes de soporte.")
		return
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.SupportReportRead, ResourceKind: "instance", ResourceID: "soporte", IP: c.ip,
		Detail: map[string]any{"origen": "api"}}.By(c.actor))
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	ok(w, supportReportJSON{Filename: "jighub-soporte-" + time.Now().UTC().Format("2006-01-02") + ".txt", Report: a.support(ctx)})
}
