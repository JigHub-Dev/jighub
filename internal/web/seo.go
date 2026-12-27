package web

import (
	"context"
	"encoding/xml"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/card"
	"jighub/internal/community"
	"jighub/internal/politica"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// SEO y tarjetas sociales de lo público (COMUNIDAD.md §5). La regla de fondo: una página solo lleva metadatos de buscador si la ve
// cualquiera y ahora la pide alguien sin sesión. Sin Meta el shell pone `noindex` y nada más, así que lo privado, lo que lleva
// sesión y las páginas nuevas que nadie marcó nunca filtran nada.

// abs convierte una ruta en la URL pública (JIGHUB_BASE_URL).
func (s *Server) abs(path string) string { return strings.TrimRight(s.cfg.BaseURL, "/") + path }

// clip deja un texto de una línea, sin marcas de markdown, de a lo sumo n letras.
var mdNoise = strings.NewReplacer("`", "", "*", "", "#", "", ">", "", "\r", " ", "\n", " ", "\t", " ")

func clip(s string, n int) string { return clipTitle(mdNoise.Replace(s), n) }

// clipTitle es clip para un título: es texto llano, así que no se le quita nada («C#», «a > b», «<nombre>»).
func clipTitle(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	rs := []rune(s)[:n-1]
	return strings.TrimRight(string(rs), " .,;:") + "…"
}

// cardURL es la dirección de una tarjeta con su versión: quien guarda la imagen por su dirección (Discord, X) pide la nueva
// cuando cambia. La versión sale de lo que la página ya leyó, sin consultas; el día renueva las cifras que no conoce.
func (s *Server) cardURL(path string, d card.Data) string {
	d.Title, d.Description = tapado.Texto(d.Title), tapado.Texto(d.Description)
	d.Day = ui.Ahora().UTC().Format(time.DateOnly)
	return s.abs(path) + "?v=" + d.Key()
}

// coverURL es la dirección de la tarjeta de un proyecto con imagen propia, con la versión de esa imagen.
func (s *Server) coverURL(ref vbase.ProjectRef, fingerprint string) string {
	return s.abs(ref.Base()+"/tarjeta.png") + "?v=" + card.Data{Headline: fingerprint}.Key()
}

// projectCardVersion es lo estable de la tarjeta de un proyecto que sabe cualquier página suya.
func projectCardVersion(ctx context.Context, ref vbase.ProjectRef) card.Data {
	return card.Data{Kicker: textos.TarjetaProyecto.T(ctx), Prefix: ref.Org.Slug + "/", Title: ref.Project.Slug,
		Description: ref.Project.Description, Footer: ref.Base()}
}

// metaProject son los metadatos de una página pública de un proyecto. Devuelve nil (solo noindex) si quien mira tiene sesión o si
// el proyecto no es público. pathq es la ruta canónica con su consulta, si la lleva.
func (s *Server) metaProject(ctx context.Context, ref vbase.ProjectRef, u *store.User, typ, title, desc, pathq string) *ui.Meta {
	p := ref.Project
	if u != nil || p.Visibility != authz.VisPublic {
		return nil
	}
	return &ui.Meta{
		Title: title, Description: clip(desc, 200), URL: s.abs(pathq), Type: typ,
		Image:    s.cardURL(ref.Base()+"/tarjeta.png", projectCardVersion(ctx, ref)),
		ImageAlt: textos.TarjetaAlt.T(ctx, ui.FullName(ref.Org.Slug, p.Slug)),
	}
}

// projectDesc es la descripción de un proyecto, o una por defecto.
func projectDesc(ctx context.Context, ref vbase.ProjectRef) string {
	if d := strings.TrimSpace(ref.Project.Description); d != "" {
		return d
	}
	return textos.TarjetaSinDescripcion.T(ctx, ref.Org.Name)
}

// metaCode son los de la portada de un proyecto (rel vacío) o de una carpeta de su tronco. cover es la imagen subida, si hay.
func (s *Server) metaCode(ref vbase.ProjectRef, u *store.User, rel string, tx uint64, social *vbase.SocialVM, cover string, r *http.Request) *ui.Meta {
	ctx, full := r.Context(), ui.FullName(ref.Org.Slug, ref.Project.Slug)
	at := "@" + strconv.FormatUint(tx, 10)
	if rel != "" {
		return s.metaProject(ctx, ref, u, "article", path.Base(rel)+" · "+full, textos.TarjetaCarpeta.T(ctx, rel, full, at)+" "+projectDesc(ctx, ref), r.URL.Path)
	}
	title, pathq := full, ref.Base()+"/"
	if social == nil { // la raíz del árbol; la portada es Inicio
		title, pathq = textos.TarjetaTituloCodigo.T(ctx, full), ref.Base()+"/arbol/"
	}
	m := s.metaProject(ctx, ref, u, "website", title, "", pathq)
	if m == nil {
		return nil
	}
	m.Description = clipTitle(projectDesc(ctx, ref), 300) // la del dueño, tal cual
	// Con una imagen propia la versión sale de su huella: cambia solo cuando cambia ella.
	if cover != "" {
		m.Image = s.coverURL(ref, cover)
		return m
	}
	if rc, err := s.readmeCoverAt(ctx, ref.Project, tx); err != nil {
		slog.WarnContext(ctx, "no se pudo mirar la portada del README", "error", err)
	} else if rc.Hash != "" {
		if _, dataOnly, err := s.coverChoice(ctx, ref.Project.ID); err == nil && !dataOnly {
			m.Image = s.coverURL(ref, rc.Hash)
			if rc.Alt != "" {
				m.ImageAlt = tapado.Texto(clipTitle(rc.Alt, 200))
			}
			return m
		}
	}
	version := projectCardVersion(ctx, ref)
	version.Stats = []card.Stat{{Value: at}}
	if social != nil {
		version.Kind = social.GreenKind
		if !social.CountsUnread {
			version.Stats = append(version.Stats, card.Stat{Value: strconv.Itoa(social.Stars)})
		}
	}
	m.Image = s.cardURL(ref.Base()+"/tarjeta.png", version)
	return m
}

// metaFile son los de un archivo del tronco.
func (s *Server) metaFile(ref vbase.ProjectRef, u *store.User, rel string, tx uint64, r *http.Request) *ui.Meta {
	ctx, full := r.Context(), ui.FullName(ref.Org.Slug, ref.Project.Slug)
	desc := textos.TarjetaArchivo.T(ctx, rel, full, "@"+strconv.FormatUint(tx, 10)) + " " + projectDesc(ctx, ref)
	return s.metaProject(ctx, ref, u, "article", path.Base(rel)+" · "+full, desc, r.URL.Path)
}

// metaChange son los de un cambio @N: su motivo y su nota.
func (s *Server) metaChange(ctx context.Context, ref vbase.ProjectRef, u *store.User, tx uint64, c vbase.Change) *ui.Meta {
	full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
	n := "@" + strconv.FormatUint(tx, 10)
	desc := c.NotesRaw
	if strings.TrimSpace(desc) == "" {
		desc = c.Show.Motive
	}
	if strings.TrimSpace(desc) == "" {
		desc = textos.TarjetaCambioDelTronco.T(ctx, n, full)
	}
	return s.metaProject(ctx, ref, u, "article", n+" "+clip(c.Show.Motive, 80)+" · "+full, desc, ref.Base()+"/cambio/"+strconv.FormatUint(tx, 10))
}

// metaSite son los metadatos de las páginas de todos que no son de un proyecto: Explorar y las organizaciones.
func (s *Server) metaSite(ctx context.Context, u *store.User, title, desc, pathq string, noindex bool) *ui.Meta {
	if u != nil {
		return nil
	}
	return &ui.Meta{
		Title: title, Description: clip(desc, 200), URL: s.abs(pathq), Type: "website",
		Image: s.cardURL("/tarjeta.png", s.siteCardData(ctx)), ImageAlt: "jighub: " + textos.PortadaTitular.T(ctx), NoIndex: noindex,
	}
}

// metaProfile son los de una cuenta con perfil público.
func (s *Server) metaProfile(ctx context.Context, u *store.User, who store.User, desc string, st community.PersonStats) *ui.Meta {
	if u != nil {
		return nil
	}
	version := card.Data{Kicker: textos.TarjetaPersona.T(ctx), Title: who.DisplayName, Footer: who.Handle, Stats: []card.Stat{
		{Value: strconv.Itoa(st.Kept)}, {Value: strconv.Itoa(st.Projects)}, {Value: strconv.Itoa(st.Reverted)}, {Value: strconv.Itoa(st.Green)}}}
	return &ui.Meta{
		Title: textos.ComunidadGenteEnJighub.T(ctx, who.DisplayName+" (@"+who.Handle+")"), Description: clip(desc, 200), URL: s.abs("/u/" + who.Handle), Type: "profile",
		Image: s.cardURL("/u/"+who.Handle+"/tarjeta.png", version), ImageAlt: textos.TarjetaAlt.T(ctx, who.DisplayName),
		NoIndex: !community.ProfileIndexable(who.CreatedAt.Time, st.Kept),
	}
}

// ---------- dirección canónica de las listas ----------

// canonicalLists son las listas de un proyecto que se filtran o se paginan y no siempre llevan Meta.
var canonicalLists = map[string]bool{
	"GET /{org}/{proj}/issues": true, "GET /{org}/{proj}/propuestas": true, "GET /{org}/{proj}/tronco": true,
	"GET /{org}/{proj}/versiones": true, "GET /{org}/{proj}/discusiones": true, "GET /{org}/{proj}/wiki": true,
}

// listCanonical es la dirección canónica de una lista: con solo la página, ella misma; con filtros u orden, la lista entera.
// «tronco» elige qué se mira, así que se conserva.
func listCanonical(path string, q url.Values) string {
	keep := url.Values{}
	filtered := false
	for k := range q {
		if k != "tronco" && k != "pagina" && k != "hasta" && q.Get(k) != "" {
			filtered = true
		}
	}
	if t := q.Get("tronco"); t != "" {
		keep.Set("tronco", t)
	}
	if !filtered {
		if n, err := strconv.Atoi(q.Get("pagina")); err == nil && n > 1 {
			keep.Set("pagina", strconv.Itoa(n))
		}
		if n, err := strconv.ParseUint(q.Get("hasta"), 10, 64); err == nil && n > 0 {
			keep.Set("hasta", strconv.FormatUint(n, 10))
		}
	}
	if len(keep) == 0 {
		return path
	}
	return path + "?" + keep.Encode()
}

// linkCanonical dice en una cabecera cuál es la dirección canónica, sin tocar lo que la página pone para compartir. Quien
// llama ya comprobó que la página la ve cualquiera y que la pide alguien sin sesión.
func (s *Server) linkCanonical(w http.ResponseWriter, pathq string) {
	w.Header().Set("Link", "<"+s.abs(pathq)+`>; rel="canonical"`)
}

// ---------- robots.txt y mapa del sitio ----------

// openToVisitors dice si la instalación admite visitas sin cuenta. Con el modo privado o con un tope de visibilidad no hay nada
// público que enseñar a un buscador: se apagan el mapa del sitio y las visitas de robots.
func (s *Server) openToVisitors(r *http.Request) (bool, error) {
	private, err := politica.PrivateMode(r.Context(), s.q)
	if err != nil || private {
		return false, err
	}
	most, err := politica.MaxVisibility(r.Context(), s.q)
	return err == nil && most == politica.Public, err
}

// robotsTxt permite lo público y cierra lo que no tiene sentido indexar: cuentas, ajustes, API, oauth, escrituras y las vistas pesadas de
// un proyecto. Las páginas privadas se protegen con noindex y con el acceso, no con este archivo. En una instalación sin visitas
// sin cuenta se cierra entero.
func (s *Server) robotsTxt(w http.ResponseWriter, r *http.Request) {
	open, err := s.openToVisitors(r)
	if err != nil { // sin saberlo no se invita a nadie: un 503 hace que el robot vuelva más tarde
		s.logErr(r, err)
		http.Error(w, textos.ErrorWebNoInstalacion.T(r.Context()), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if !open {
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
		return
	}
	var b strings.Builder
	b.WriteString("User-agent: *\nAllow: /\n")
	for _, d := range []string{
		"/ajustes", "/api/", "/oauth/", "/entrar", "/registro", "/recuperar", "/salir", "/invitacion/", "/avisos",
		"/proyectos", "/orgs/", "/moderacion", "/reportar", "/buscar", "/paleta", "/metrics", "/salud", "/listo",
		// Dentro de un proyecto o de un perfil: ajustes, escrituras, vistas sin contenido propio y las que cuestan mucho.
		"/*/*/ajustes", "/*/*/crudo/", "/*/*/historia", "/*/*/comparar", "/*/*/diff-rango/", "/*/*/buscar", "/*/*/estado$", "/*/*/ir$",
		"/*/*/derivar", "/*/*/reportar", "/*/*/moderacion", "/*/*/discusiones/nueva", "/*/*/estrella", "/*/*/observar", "/*/*/comentarios/", "/*/*/vista-previa",
		"/*/*/cambio/*/comentarios", "/*/*/cambio/*/vivo", "/*/*/cambio/*/diff.json", "/*/*/cambio/*/resumen.json", "/*/*/cambio/*/analisis.json", "/*/*/propuestas/*/analisis/", "/*/*/cambio/*/motivo.json", "/*/*/propuestas/*/motivo.json", "/*/*/propuestas/*.patch", "/*/*/propuestas/*.diff", "/*/*/cambio/*/revision", "/*/*/cambio/*/archivos",
		"/u/*/seguir", "/u/*/bloquear", "/u/*/reportar", "/colecciones/nueva", "/colecciones/*/editar",
	} {
		b.WriteString("Disallow: " + d + "\n")
	}
	b.WriteString("\nSitemap: " + s.abs("/sitemap.xml") + "\n")
	_, _ = w.Write([]byte(b.String()))
}

// ---------- sitemap.xml ----------

// sitemapMax es el tope de direcciones por archivo que fija el protocolo (50 000) rebajado a 5000: más de eso es un índice.
var sitemapMax = 5000

type smURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

type smURLSet struct {
	XMLName xml.Name `xml:"urlset"`
	NS      string   `xml:"xmlns,attr"`
	URLs    []smURL  `xml:"url"`
}

type smIndex struct {
	XMLName  xml.Name `xml:"sitemapindex"`
	NS       string   `xml:"xmlns,attr"`
	Sitemaps []smURL  `xml:"sitemap"`
}

const smNS = "http://www.sitemaps.org/schemas/sitemap/0.9"

func smTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// sitemapURLs junta, en orden estable, Explorar con sus colecciones y temas, la documentación, las organizaciones, los proyectos, sus
// discusiones, sus páginas de wiki y los perfiles públicos. Los cambios @N y los archivos se llegan desde la portada y no se
// listan (son demasiados e inmutables). Se arma en cada petición, sin copia: lo que deja de ser público sale al momento.
func (s *Server) sitemapURLs(r *http.Request) ([]smURL, error) {
	data, err := s.com.SitemapData(r.Context())
	if err != nil {
		return nil, err
	}
	orgMod := map[string]time.Time{}
	var latest time.Time
	for _, p := range data.Projects {
		if !p.OrgHidden && p.LastMod.After(orgMod[p.Org]) {
			orgMod[p.Org] = p.LastMod
		}
		if p.LastMod.After(latest) {
			latest = p.LastMod
		}
	}
	out := []smURL{{Loc: s.abs("/"), LastMod: lastmod(latest)}}
	// La documentación está incrustada en el binario: sin lastmod, porque cambia con cada versión de jighub.
	out = append(out, smURL{Loc: s.abs("/ayuda")})
	for _, p := range helpDocs().Pages {
		out = append(out, smURL{Loc: s.abs("/ayuda/" + p.Slug)})
	}
	// Colecciones y temas de Explorar: sin lastmod, porque no guardan cuándo cambió su contenido.
	if cols := s.visibleCollections(r.Context(), nil); len(cols) > 0 {
		out = append(out, smURL{Loc: s.abs("/colecciones")})
		for _, c := range cols {
			out = append(out, smURL{Loc: s.abs(c.Href)})
		}
	}
	if ts, err := s.com.Topics(r.Context(), 2000); err == nil {
		names := make([]string, 0, len(ts))
		for _, t := range ts {
			names = append(names, t.Topic)
		}
		sort.Strings(names)
		if len(names) > 0 {
			out = append(out, smURL{Loc: s.abs("/temas")})
		}
		for _, n := range names {
			out = append(out, smURL{Loc: s.abs("/?tema=" + url.QueryEscape(n))})
		}
	}
	orgs := make([]string, 0, len(orgMod))
	for o := range orgMod {
		orgs = append(orgs, o)
	}
	sort.Strings(orgs)
	for _, o := range orgs {
		out = append(out, smURL{Loc: s.abs("/" + o), LastMod: smTime(orgMod[o])})
	}
	for _, p := range data.Projects {
		out = append(out, smURL{Loc: s.abs("/" + p.Org + "/" + p.Slug + "/"), LastMod: smTime(p.LastMod)})
	}
	for _, d := range data.Discussions {
		out = append(out, smURL{Loc: s.abs("/" + d.Org + "/" + d.Slug + "/discusiones/" + strconv.Itoa(int(d.Number))), LastMod: smTime(d.LastMod)})
	}
	for _, p := range data.Wiki {
		out = append(out, smURL{Loc: s.abs("/" + p.Org + "/" + p.Slug + "/wiki/" + p.Page), LastMod: smTime(p.LastMod)})
	}
	for _, p := range data.People {
		out = append(out, smURL{Loc: s.abs("/u/" + p.Handle), LastMod: smTime(p.LastMod)})
	}
	return out, nil
}

func lastmod(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return smTime(t)
}

func (s *Server) writeXML(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", " ")
	_ = enc.Encode(v)
}

// sitemap responde /sitemap.xml: el listado entero si cabe en un archivo y, si no, un índice de /sitemap/N.xml.
func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	if !s.sitemapOn(w, r) {
		return
	}
	urls, err := s.sitemapURLs(r)
	if err != nil {
		http.Error(w, textos.ErrorWebNoMapa.T(r.Context()), http.StatusInternalServerError)
		return
	}
	if len(urls) <= sitemapMax {
		s.writeXML(w, smURLSet{NS: smNS, URLs: urls})
		return
	}
	idx := smIndex{NS: smNS}
	for i := 0; i*sitemapMax < len(urls); i++ {
		chunk := urls[i*sitemapMax : min((i+1)*sitemapMax, len(urls))]
		idx.Sitemaps = append(idx.Sitemaps, smURL{Loc: s.abs("/sitemap/" + strconv.Itoa(i+1) + ".xml"), LastMod: newest(chunk)})
	}
	s.writeXML(w, idx)
}

// sitemapOn contesta 404 en una instalación sin visitas sin cuenta.
func (s *Server) sitemapOn(w http.ResponseWriter, r *http.Request) bool {
	open, err := s.openToVisitors(r)
	if err != nil {
		s.logErr(r, err)
		http.Error(w, textos.ErrorWebNoMapa.T(r.Context()), http.StatusServiceUnavailable)
		return false
	}
	if !open {
		s.notFound(w, r)
	}
	return open
}

// newest es el lastmod más reciente de un grupo (las fechas van en RFC 3339 UTC: comparan como texto).
func newest(us []smURL) string {
	m := ""
	for _, u := range us {
		if u.LastMod > m {
			m = u.LastMod
		}
	}
	return m
}

// sitemapPart responde /sitemap/N.xml.
func (s *Server) sitemapPart(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("file"), ".xml"))
	if err != nil || n < 1 || !strings.HasSuffix(r.PathValue("file"), ".xml") {
		s.notFound(w, r)
		return
	}
	if !s.sitemapOn(w, r) {
		return
	}
	urls, err := s.sitemapURLs(r)
	if err != nil {
		http.Error(w, textos.ErrorWebNoMapa.T(r.Context()), http.StatusInternalServerError)
		return
	}
	if (n-1)*sitemapMax >= len(urls) || len(urls) <= sitemapMax {
		s.notFound(w, r)
		return
	}
	s.writeXML(w, smURLSet{NS: smNS, URLs: urls[(n-1)*sitemapMax : min(n*sitemapMax, len(urls))]})
}

// registerSEO cuelga robots, sitemap, tarjetas e insignia. Los segmentos sitemap.xml, sitemap y tarjeta.png están en `reserved`.
func (s *Server) registerSEO(g, p *http.ServeMux) {
	g.HandleFunc("GET /robots.txt", s.robotsTxt)
	g.HandleFunc("GET /sitemap.xml", s.visitorTurn(http.HandlerFunc(s.sitemap))) // sin copia: cada petición lo arma
	g.HandleFunc("GET /sitemap/{file}", s.visitorTurn(http.HandlerFunc(s.sitemapPart)))
	g.HandleFunc("GET /tarjeta.png", s.siteCard)
	g.HandleFunc("GET /u/{handle}/tarjeta.png", s.visitorTurn(http.HandlerFunc(s.profileCard))) // se cuenta en cada petición
	p.HandleFunc("GET /{org}/tarjeta.png", s.visitorTurn(http.HandlerFunc(s.orgCard)))
	p.HandleFunc("GET /{org}/{proj}/tarjeta.png", s.projectCard)
}
