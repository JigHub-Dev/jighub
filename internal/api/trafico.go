package api

import (
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/trafico"
)

// Las visitas a las páginas web de un proyecto (internal/trafico). Pide el mismo permiso que la página, y a quien no lo tiene le
// responde como si el proyecto no existiera. Las lecturas de la API no se cuentan.

func (a *API) registerTraffic() {
	a.handle("GET "+projectGroup+"/traffic", a.any(a.traffic))
}

type trafficDayJSON struct {
	Day      string `json:"day"` // AAAA-MM-DD, en UTC
	Views    int64  `json:"views"`
	Visitors int64  `json:"visitors"`
}

type trafficPageJSON struct {
	Path  string `json:"path"` // ruta dentro del proyecto; «/» es la portada
	Views int64  `json:"views"`
}

type trafficReferrerJSON struct {
	Domain string `json:"domain"`
	Views  int64  `json:"views"`
}

type trafficJSON struct {
	Views              int64                 `json:"views"`
	Days               []trafficDayJSON      `json:"days"` // 14, del más antiguo a hoy
	Pages              []trafficPageJSON     `json:"pages"`
	OtherPageViews     int64                 `json:"other_page_views"`
	Referrers          []trafficReferrerJSON `json:"referrers"`
	OtherReferrerViews int64                 `json:"other_referrer_views"`
}

func (a *API) traffic(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	rep, err := trafico.Load(r.Context(), a.d.Q, p.ID, time.Now())
	if err != nil {
		slog.Error("api: tráfico", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tráfico.")
		return
	}
	j := trafficJSON{
		Views: rep.Views, Days: make([]trafficDayJSON, len(rep.Days)),
		Pages: make([]trafficPageJSON, len(rep.Pages)), OtherPageViews: rep.OtherPages,
		Referrers: make([]trafficReferrerJSON, len(rep.Referrers)), OtherReferrerViews: rep.OtherReferrers,
	}
	for i, d := range rep.Days {
		j.Days[i] = trafficDayJSON{Day: d.Date.Format("2006-01-02"), Views: d.Views, Visitors: d.Visitors}
	}
	for i, it := range rep.Pages {
		j.Pages[i] = trafficPageJSON{Path: it.Name, Views: it.Views}
	}
	for i, it := range rep.Referrers {
		j.Referrers[i] = trafficReferrerJSON{Domain: it.Name, Views: it.Views}
	}
	ok(w, j)
}
