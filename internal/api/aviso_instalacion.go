package api

// El aviso de la instalación: GET, PUT y DELETE /api/v1/instance/announcement, lo mismo que /admin/aviso y «jighub admin
// aviso». El que está a la vista lo lee cualquiera que haya entrado (sale arriba de todas las páginas); el programado o
// terminado, y publicar y quitar, solo la persona que la administra. Lo decide internal/accounts.

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/aviso"
)

const (
	instanceAnnouncementPath = "/api/v1/instance/announcement"
	// instanceAnnouncementHours es lo que dura un aviso si no se dice hasta cuándo, como en «jighub admin aviso».
	instanceAnnouncementHours = 24
	instanceAnnouncementMax   = 24 * 365
)

type instanceAnnouncementIn struct {
	Text     string     `json:"text"`
	Hours    int        `json:"hours,omitempty"` // desde el inicio; 24 si no va ni esto ni ends_at
	Starts   *time.Time `json:"starts_at,omitempty"`
	Ends     *time.Time `json:"ends_at,omitempty"`
	Incident string     `json:"incident_id,omitempty"`
}

// instanceAnnouncementJSON: sin aviso, `text` va vacío y no hay fechas.
type instanceAnnouncementJSON struct {
	Text     string     `json:"text"`
	Starts   *time.Time `json:"starts_at,omitempty"`
	Ends     *time.Time `json:"ends_at,omitempty"`
	Active   bool       `json:"active"`
	Incident string     `json:"incident_id,omitempty"`
}

func instanceAnnouncementOut(n aviso.Announcement) instanceAnnouncementJSON {
	starts, ends := n.Starts.UTC(), n.Ends.UTC()
	out := instanceAnnouncementJSON{Text: n.Text, Starts: &starts, Ends: &ends, Active: n.ActiveAt(time.Now())}
	if n.Incident != nil {
		out.Incident = n.Incident.String()
	}
	return out
}

func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones y con `instance.manage`."
	docs["GET "+instanceAnnouncementPath] = opDoc{Tag: tCuenta, Summary: "El aviso de la instalación", Perm: authz.InstanceManage, Resp: instanceAnnouncementJSON{},
		Desc: "El texto que sale arriba de todas las páginas. Sin ninguno a la vista, `text` va vacío; quien administra la instalación ve también el programado o el terminado (`active` en false)."}
	docs["PUT "+instanceAnnouncementPath] = opDoc{Tag: tCuenta, Summary: "Publicar el aviso de la instalación", Perm: authz.InstanceManage, Body: instanceAnnouncementIn{}, Resp: instanceAnnouncementJSON{},
		Desc: "Sustituye al que hubiera. Sin `starts_at`, desde ahora; sin `ends_at`, dura `hours` (24 si no va)." + who}
	docs["DELETE "+instanceAnnouncementPath] = opDoc{Tag: tCuenta, Summary: "Quitar el aviso de la instalación", Perm: authz.InstanceManage, NoContent: true, Desc: who}
}

func (a *API) registerInstanceAnnouncement() {
	a.handle("GET "+instanceAnnouncementPath, a.need(a.instanceAnnouncement))
	a.handle("PUT "+instanceAnnouncementPath, a.need(a.instanceAnnouncementPut))
	a.handle("DELETE "+instanceAnnouncementPath, a.need(a.instanceAnnouncementDelete))
}

func (a *API) instanceAnnouncement(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.accountsReady(w) {
		return
	}
	n, found, err := a.d.Accounts.Announcement(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer el aviso.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !found || !n.ActiveAt(time.Now()) && !a.instanceOwner(r.Context(), c) {
		ok(w, instanceAnnouncementJSON{})
		return
	}
	ok(w, instanceAnnouncementOut(n))
}

// announcementWriter pasa a quien puede cambiar el aviso; con false ya respondió.
func (a *API) announcementWriter(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "announcement")
		return false
	}
	return a.accountsReady(w)
}

// announcementSpan es cuándo empieza y termina lo pedido.
func announcementSpan(in instanceAnnouncementIn, now time.Time) (starts, ends time.Time, problem string) {
	starts = now
	if in.Starts != nil {
		starts = *in.Starts
	}
	switch {
	case in.Ends != nil && in.Hours != 0:
		return starts, ends, "Di `hours` o `ends_at`, no los dos."
	case in.Ends != nil:
		return starts, *in.Ends, ""
	case in.Hours < 0 || in.Hours > instanceAnnouncementMax:
		return starts, ends, "`hours` es un número de horas entre 1 y 8760."
	}
	hours := in.Hours
	if hours == 0 {
		hours = instanceAnnouncementHours
	}
	return starts, starts.Add(time.Duration(hours) * time.Hour), ""
}

func (a *API) instanceAnnouncementPut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.announcementWriter(w, r, c) {
		return
	}
	var in instanceAnnouncementIn
	if !readStrict(w, r, &in) {
		return
	}
	starts, ends, problem := announcementSpan(in, time.Now())
	if problem != "" {
		fail(w, http.StatusBadRequest, "invalid_request", problem)
		return
	}
	var incident *uuid.UUID
	if in.Incident != "" {
		id, err := uuid.Parse(in.Incident)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_request", "`incident_id` no es un identificador.")
			return
		}
		incident = &id
	}
	if err := a.d.Accounts.PublishAnnouncement(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, in.Text, starts, ends, incident); err != nil {
		a.failAccounts(w, err)
		return
	}
	a.writeAnnouncement(r.Context(), w)
}

// writeAnnouncement responde con lo que quedó guardado, ya limpio.
func (a *API) writeAnnouncement(ctx context.Context, w http.ResponseWriter) {
	n, found, err := a.d.Accounts.Announcement(ctx)
	if err != nil || !found {
		fail(w, http.StatusInternalServerError, "internal", "El aviso se publicó, pero no se pudo leer.")
		return
	}
	ok(w, instanceAnnouncementOut(n))
}

func (a *API) instanceAnnouncementDelete(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.announcementWriter(w, r, c) {
		return
	}
	if err := a.d.Accounts.WithdrawAnnouncement(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
