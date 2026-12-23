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
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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

// when dice «hace 3 h», «ayer» o «el 3 ene» según cómo devuelva ui.Rel el momento.
func when(t time.Time) string {
	r := ui.Rel(t)
	if strings.HasPrefix(r, "hace") || r == "ayer" || r == "ahora" {
		return r
	}
	return "el " + r
}

// projectCardData arma lo que se dibuja de un proyecto: nombre, descripción, temas y el estado del tronco (verde, agentes, lands).
func (s *Server) projectCardData(ctx context.Context, ref vbase.ProjectRef) (card.Data, error) {
	cs, err := s.com.CardsOf(ctx, []uuid.UUID{ref.Project.ID})
	if err != nil {
		return card.Data{}, err
	}
	p := ref.Project
	d := card.Data{
		Kicker: "Proyecto público", Prefix: ref.Org.Slug + "/", Title: p.Slug, Description: strings.TrimSpace(p.Description),
		Topics: p.Topics, Kind: card.KindNeutro, Headline: "Sin pruebas todavía", Footer: s.shortHost(ref.Base()),
	}
	if d.Description == "" {
		d.Description = "Proyecto de jig alojado en jighub, con su tronco, su historia y la autoría de cada línea."
	}
	if len(cs) == 0 {
		return d, nil
	}
	c := cs[0]
	switch {
	case c.LastRunOK != nil && *c.LastRunOK && c.LastOKAt != nil:
		d.Kind, d.Headline = card.KindOK, "Tronco en verde "+when(*c.LastOKAt)
	case c.LastRunOK != nil && !*c.LastRunOK:
		d.Kind, d.Headline = card.KindRed, "Tronco en rojo"
		if c.LastOKAt != nil {
			d.Facts = append(d.Facts, "último verde "+when(*c.LastOKAt))
		}
	}
	if d.Kind == card.KindOK {
		if st, err := s.loadStatus(ctx, p); err == nil && st.PendienteSinRunner() {
			d.Kind, d.Headline = card.KindNeutro, "Sin probar, sin runner"
			if st.SinConexion {
				d.Headline = "Sin probar"
			}
		}
	}
	if d.Kind == card.KindOK && c.SinCubrir {
		d.Kind, d.Headline = card.KindNeutro, "Lo último, sin probar"
		d.Facts = append(d.Facts, "último verde "+when(*c.LastOKAt))
	}
	if c.Agents24h > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(c.Agents24h, "agente trabajando", "agentes trabajando"))
	}
	if kept := max(c.Lands-c.Reverts, 0); kept > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(kept, "land sigue", "lands siguen"))
	}
	if c.Stars > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(c.Stars, "estrella", "estrellas"))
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
		http.Error(w, "no pudimos dibujar la tarjeta", http.StatusInternalServerError)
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
	if !ok || s.ownCard(w, r, ref) {
		return
	}
	d, err := s.projectCardData(r.Context(), ref)
	if err != nil {
		http.Error(w, "no pudimos leer el proyecto", http.StatusInternalServerError)
		return
	}
	s.sendCard(w, r, d)
}

// profileCardData arma la tarjeta de una cuenta con sus cifras honestas, solo sobre proyectos públicos.
func (s *Server) profileCardData(ctx context.Context, who store.User) (card.Data, error) {
	_, ids := s.visibleProjects(ctx, nil)
	fam := []store.User{who}
	if who.Kind != "agent" {
		var err error
		if fam, err = s.com.Family(ctx, who.ID); err != nil {
			return card.Data{}, err
		}
	}
	st, err := s.com.Stats(ctx, s.com.JigNames(ctx, fam), ids)
	if err != nil {
		return card.Data{}, err
	}
	d := card.Data{Kicker: "Persona", Title: who.DisplayName, Description: strings.TrimSpace(who.Bio), Kind: card.KindNeutro, Footer: s.shortHost("/u/" + who.Handle)}
	if who.Kind == "agent" {
		d.Kicker = "Agente"
	}
	if d.Description == "" {
		d.Description = "@" + who.Handle + " en jighub: lands que siguen en el tronco y proyectos donde trabaja."
	}
	d.Headline = vbase.NumPlural(st.Kept, "land sigue en el tronco", "lands siguen en el tronco")
	if pct, ok := st.GreenPct(); ok {
		d.Facts = append(d.Facts, strconv.Itoa(pct)+" % en verde")
		if pct >= 80 {
			d.Kind = card.KindOK
		}
	}
	if st.Reverted > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(st.Reverted, "revertido", "revertidos"))
	}
	if st.Projects > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(st.Projects, "proyecto", "proyectos"))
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
		http.Error(w, "no pudimos leer ese perfil", http.StatusInternalServerError)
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
	d := card.Data{Kicker: "Organización", Title: org.Name, Description: strings.TrimSpace(org.Description), Kind: card.KindNeutro,
		Headline: "Sin pruebas todavía", Footer: s.shortHost("/" + org.Slug)}
	if d.Description == "" {
		d.Description = "Proyectos públicos de " + org.Name + " en jighub, con su tronco, su historia y la autoría de cada línea."
	}
	var green, red, kept, stars int
	for _, c := range cards {
		if c.LastRunOK != nil {
			switch {
			case !*c.LastRunOK:
				red++
			case !c.SinCubrir:
				green++
			}
		}
		kept += max(c.Lands-c.Reverts, 0)
		stars += c.Stars
	}
	total := vbase.NumPlural(len(pub), "tronco", "troncos")
	switch {
	case len(pub) == 0:
		d.Headline = "Todavía sin proyectos públicos"
	case red > 0:
		d.Kind, d.Headline = card.KindRed, strconv.Itoa(red)+" de "+total+" en rojo"
	case green > 0:
		d.Kind, d.Headline = card.KindOK, strconv.Itoa(green)+" de "+total+" en verde"
	}
	if len(pub) > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(len(pub), "proyecto público", "proyectos públicos"))
	}
	if agents > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(agents, "agente trabajando", "agentes trabajando"))
	}
	if kept > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(kept, "land sigue", "lands siguen"))
	}
	if stars > 0 {
		d.Facts = append(d.Facts, vbase.NumPlural(stars, "estrella", "estrellas"))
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
		http.Error(w, "no pudimos leer la organización", http.StatusInternalServerError)
		return
	}
	s.sendCard(w, r, d)
}

// siteCard es la tarjeta de todo lo que no es un proyecto, una cuenta ni una organización: la portada y Explorar. La marca ya
// dice «jighub», así que el título es el titular de la portada, una frase por renglón.
func (s *Server) siteCard(w http.ResponseWriter, r *http.Request) {
	first, second, _ := strings.Cut(vcodigo.PortadaTitular, ". ")
	s.sendCard(w, r, card.Data{
		Title: first + ".", Title2: second, Description: vcodigo.PortadaOrden,
		Footer: s.shortHost(""),
	})
}
