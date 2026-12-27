package web

// La wiki entera en un zip, para quien la lee: /{org}/{proj}/wiki/-/descargar (lo que lleva, en internal/wiki/descarga.go).

import (
	"net/http"
	"time"

	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		if s.wiki == nil {
			return
		}
		p.HandleFunc("GET /{org}/{proj}/wiki/-/descargar", sinCopia(s.projectBearer(s.wikiDownload(newWindowLimiter(vbase.CsvPerMinute, time.Minute)))))
	})
}

func (s *Server) wikiDownload(lim *windowLimiter) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
		ctx, who := r.Context(), wikiWho(u)
		key := clientIP(r)
		if u != nil {
			key = u.ID.String()
		}
		if actor, ok := ctxActor(ctx); ok {
			who.Actor = actor // con un token, lo que alcance el token
		}
		if ok, retry := lim.allow(key); !ok {
			obs.CountRateLimited(obs.LimiterCSV)
			tope.SetRetryAfter(w.Header(), retry)
			s.fail(w, r, http.StatusTooManyRequests, textos.EntregaBDemasiadasBajas.T(ctx), textos.EntregaFEsperaMomento.T(ctx))
			return
		}
		archive, err := s.wiki.Archive(ctx, ref.Project, who)
		if err != nil {
			s.wikiFail(w, r, err)
			return
		}
		name := "wiki-" + ref.Org.Slug + "-" + ref.Project.Slug + "-" + time.Now().UTC().Format("20060102") + ".zip"
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		// Si algo falla a medias, el zip se queda sin índice y ningún programa lo da por bueno.
		if err := archive.Write(ctx, w); err != nil {
			s.logErr(r, err)
		}
	}
}
