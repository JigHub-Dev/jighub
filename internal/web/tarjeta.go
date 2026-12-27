package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/card"
	"jighub/internal/community"
	"jighub/internal/fecha"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// Tarjetas sociales (PNG 1200x630) e insignia de verde (SVG) de lo público. Solo existen para proyectos públicos y para perfiles que
// ve cualquiera; para el resto la respuesta es un 404 igual a la de una dirección que no existe, tenga o no sesión quien pregunta.
// Quien guarda una copia pregunta siempre por su ETag, que la tarjeta saca de lo que dibuja: el permiso y las cifras se miran en
// cada petición, y solo el PNG ya dibujado se guarda, con esa misma clave.

// publicProject resuelve {org}/{proj} y exige que sea público; cualquier otra cosa es un 404 sin pistas.
func (s *Server) publicProject(w http.ResponseWriter, r *http.Request) (vbase.ProjectRef, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return vbase.ProjectRef{}, false
	}
	p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
	if err != nil && s.movedProject(w, r, org, actorOf(nil)) { // la dirección de antes de uno público sigue dando su tarjeta
		return vbase.ProjectRef{}, false
	}
	if err != nil || p.Visibility != authz.VisPublic || !s.canView(r.Context(), p, nil) {
		s.notFound(w, r)
		return vbase.ProjectRef{}, false
	}
	return vbase.ProjectRef{Org: org, Project: p}, true
}

// shortHost es la dirección sin esquema: «jighub.dev», para el pie de la tarjeta.
func (s *Server) shortHost(path string) string {
	h := strings.TrimPrefix(strings.TrimPrefix(strings.TrimRight(s.cfg.BaseURL, "/"), "https://"), "http://")
	return h + path
}

// countStat es un dato con su nombre en el idioma de ctx; en cero queda vacío y no se dibuja.
func countStat(ctx context.Context, n int, label idioma.Plural) card.Stat {
	if n <= 0 {
		return card.Stat{}
	}
	return card.Stat{Value: idioma.Numero(ctx, n), Label: label.T(ctx, n)}
}

// shortDay es «Dec 26» o «26 dic», y «Dec 2025» si es de otro año. Va la fecha y no «hace 3 h»: la imagen se guarda fuera y
// lo relativo envejece.
func shortDay(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.Local()
	es := idioma.Actual(ctx) == idioma.ES
	switch {
	case t.Year() == ui.Ahora().Year() && es:
		d := fecha.Dia(t)
		return d[:strings.LastIndexByte(d, ' ')]
	case t.Year() == ui.Ahora().Year():
		return t.Format("Jan 2")
	case es:
		_, month, _ := strings.Cut(fecha.Dia(t), " ")
		return month
	}
	return t.Format("Jan 2006")
}

// trunkStats son los datos grandes de uno o varios troncos: agentes de hoy (primero si hay más de uno), cambios y último cambio.
func trunkStats(ctx context.Context, agents, changes int, last time.Time) []card.Stat {
	a, c := countStat(ctx, agents, textos.TarjetaAgentes), countStat(ctx, changes, textos.TarjetaCambios)
	out := []card.Stat{c, a}
	if agents > 1 {
		out = []card.Stat{a, c}
	}
	if day := shortDay(ctx, last); day != "" {
		out = append(out, card.Stat{Value: day, Label: textos.TarjetaUltimoCambio.T(ctx)})
	}
	return out
}

func drawn(stats ...card.Stat) []card.Stat {
	return slices.DeleteFunc(stats, func(st card.Stat) bool { return st.Value == "" })
}

// projectCardData arma lo que se dibuja de un proyecto: nombre, datos del tronco, estrellas y, si hay pruebas, su estado.
func (s *Server) projectCardData(ctx context.Context, ref vbase.ProjectRef) (card.Data, error) {
	p := ref.Project
	cs, err := s.com.CardsOf(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return card.Data{}, err
	}
	changes, last, err := s.com.TrunkFigures(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return card.Data{}, err
	}
	var c community.Card
	if len(cs) > 0 {
		c = cs[0]
	}
	d := card.Data{Kicker: textos.TarjetaProyecto.T(ctx), Prefix: ref.Org.Slug + "/", Title: p.Slug, Footer: s.shortHost(ref.Base()),
		Stats: drawn(append(trunkStats(ctx, c.Agents24h, changes, last), countStat(ctx, c.Stars, textos.TarjetaEstrellas))...)}
	switch {
	case c.LastRunOK == nil:
	case !*c.LastRunOK:
		d.Kind, d.Headline = card.KindRed, textos.TarjetaRojo.T(ctx)
	case !c.SinCubrir: // lo último que entró está probado
		if st, err := s.loadStatus(ctx, p); err != nil || !st.PendienteSinRunner() {
			d.Kind, d.Headline = card.KindOK, textos.TarjetaVerde.T(ctx)
		}
	}
	return d, nil
}

// sendCard responde con la tarjeta: 304 si el ETag coincide; si no, el PNG (dibujado una vez por estado y guardado en memoria).
func (s *Server) sendCard(w http.ResponseWriter, r *http.Request, d card.Data) {
	// La imagen sale fuera con lo que la gente escribió.
	d.Title, d.Description, d.Headline = tapado.Texto(d.Title), tapado.Texto(d.Description), tapado.Texto(d.Headline)
	key := d.Key()
	etag := `"` + key + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, no-cache")
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	png, err := memo(s.cache, "tarjeta:"+key, 10*time.Minute, func() ([]byte, error) { return card.Render(d) })
	if err != nil {
		h.Del("ETag")
		h.Set("Cache-Control", "no-store")
		http.Error(w, textos.ErrorWebNoTarjeta.T(r.Context()), http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "image/png")
	h.Set("Content-Length", strconv.Itoa(len(png)))
	_, _ = w.Write(png)
}

// etagMatch dice si algún valor de If-None-Match es ese ETag (acepta la forma débil W/ y «*»).
func etagMatch(header, etag string) bool {
	for _, v := range strings.Split(header, ",") {
		v = strings.TrimPrefix(strings.TrimSpace(v), "W/")
		if v == "*" || v == etag {
			return true
		}
	}
	return false
}

func (s *Server) projectCard(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.publicProject(w, r)
	if !ok || s.ownCard(w, r, ref) || s.readmeCard(w, r, ref) {
		return
	}
	d, err := s.projectCardData(r.Context(), ref)
	if err != nil {
		http.Error(w, textos.ErrorWebNoProyecto.T(r.Context()), http.StatusInternalServerError)
		return
	}
	s.sendCard(w, r, d)
}

// profileCardData arma la tarjeta de una cuenta con sus cifras honestas, solo sobre proyectos públicos.
func (s *Server) profileCardData(ctx context.Context, who store.User) (card.Data, error) {
	_, ids, err := s.readableProjects(ctx, nil)
	if err != nil {
		return card.Data{}, err // sin la lista, la tarjeta diría cero
	}
	fam := []store.User{who}
	if who.Kind != "agent" {
		if fam, err = s.com.Family(ctx, who.ID); err != nil {
			return card.Data{}, err
		}
	}
	st, err := s.com.Stats(ctx, s.com.JigNames(ctx, fam), ids)
	if err != nil {
		return card.Data{}, err
	}
	d := card.Data{Kicker: textos.TarjetaPersona.T(ctx), Title: who.DisplayName, Footer: s.shortHost("/u/" + who.Handle),
		Stats: drawn(countStat(ctx, st.Kept, textos.TarjetaCambios), countStat(ctx, st.Projects, textos.TarjetaProyectos))}
	if who.Kind == "agent" {
		d.Kicker = textos.TarjetaAgente.T(ctx)
	}
	if pct, ok := st.GreenPct(); ok {
		d.Kind, d.Headline = card.KindNeutro, textos.TarjetaPctVerde.T(ctx, pct)
		if pct >= 80 {
			d.Kind = card.KindOK
		}
		if st.Reverted > 0 {
			d.Headline += "  ·  " + textos.TarjetaRevertidos.T(ctx, st.Reverted)
		}
	}
	return d, nil
}

func (s *Server) profileCard(w http.ResponseWriter, r *http.Request) {
	who, err := s.userByHandle(r.Context(), r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(r.Context(), nil, who) { // para la tarjeta, todos somos anónimos
		s.notFound(w, r)
		return
	}
	d, err := s.profileCardData(r.Context(), who)
	if err != nil {
		http.Error(w, textos.ErrorWebNoPerfil.T(r.Context()), http.StatusInternalServerError)
		return
	}
	s.sendCard(w, r, d)
}

// orgCardData arma la tarjeta de una organización con cifras de sus proyectos públicos, y solo de ellos.
func (s *Server) orgCardData(ctx context.Context, org store.Organization, pub []store.Project) (card.Data, error) {
	ids := make([]uuid.UUID, len(pub))
	for i, p := range pub {
		ids[i] = p.ID
	}
	cards, err := s.com.CardsOf(ctx, ids)
	if err != nil {
		return card.Data{}, err
	}
	agents, err := s.com.ActiveAgents(ctx, ids)
	if err != nil {
		return card.Data{}, err
	}
	changes, last, err := s.com.TrunkFigures(ctx, ids)
	if err != nil {
		return card.Data{}, err
	}
	var tested, green, red, stars int
	for _, c := range cards {
		if c.LastRunOK != nil {
			tested++
			switch {
			case !*c.LastRunOK:
				red++
			case !c.SinCubrir:
				green++
			}
		}
		stars += c.Stars
	}
	d := card.Data{Kicker: textos.TarjetaOrganizacion.T(ctx), Title: org.Name, Footer: s.shortHost("/" + org.Slug),
		Stats: drawn(append(trunkStats(ctx, agents, changes, last),
			countStat(ctx, len(pub), textos.TarjetaProyectos), countStat(ctx, stars, textos.TarjetaEstrellas))...)}
	switch {
	case red > 0 && len(pub) > 1:
		d.Kind, d.Headline = card.KindRed, textos.TarjetaRojos.T(ctx, red, len(pub))
	case red > 0:
		d.Kind, d.Headline = card.KindRed, textos.TarjetaRojo.T(ctx)
	case tested > 0 && green == tested:
		d.Kind, d.Headline = card.KindOK, textos.TarjetaVerde.T(ctx)
	}
	return d, nil
}

// orgCard: una organización privada y una que no existe responden el mismo 404, con o sin sesión.
func (s *Server) orgCard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || org.Private {
		s.notFound(w, r)
		return
	}
	pub, err := s.q.ListPublicProjectsOfOrg(ctx, org.ID)
	if err != nil {
		s.notFound(w, r)
		return
	}
	pub = slices.DeleteFunc(pub, func(p store.Project) bool { return !s.canView(ctx, p, nil) })
	d, err := s.orgCardData(ctx, org, pub)
	if err != nil {
		http.Error(w, textos.ErrorWebNoOrg.T(r.Context()), http.StatusInternalServerError)
		return
	}
	s.sendCard(w, r, d)
}

// siteCard es la tarjeta de todo lo que no es un proyecto, una cuenta ni una organización: la portada y Explorar. La marca ya
// dice «jighub», así que el título es el titular de la portada, una frase por renglón.
func (s *Server) siteCard(w http.ResponseWriter, r *http.Request) {
	s.sendCard(w, r, s.siteCardData(r.Context()))
}

func (s *Server) siteCardData(ctx context.Context) card.Data {
	first, second, _ := strings.Cut(textos.PortadaTitular.T(ctx), ". ")
	return card.Data{Title: first + ".", Title2: second, Description: textos.PortadaOrden.T(ctx), Footer: s.shortHost("")}
}
