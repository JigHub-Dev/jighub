package web

import (
	"context"
	"encoding/xml"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Descarga con token, feed Atom y «última versión»: las tres cosas que un programa (o un lector de feeds) pide a Versiones sin
// pasar por la web con cookie. La API JSON está en internal/api/versiones.go.

type ctxActorKey struct{}

// ctxActor es el actor que una petición con token fijó para esa petición (con el alcance del token); s.can lo prefiere a la cuenta.
func ctxActor(ctx context.Context) (authz.Actor, bool) {
	a, ok := ctx.Value(ctxActorKey{}).(authz.Actor)
	return a, ok
}

// bearerActor lee `Authorization: Bearer`. found dice que había cabecera; ok, que el token es bueno. Un token en la dirección se ignora.
func (s *Server) bearerActor(r *http.Request) (actor authz.Actor, found, ok bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return authz.Anonymous(), false, false
	}
	scheme, raw, cut := strings.Cut(h, " ")
	if !cut || !strings.EqualFold(scheme, "Bearer") {
		return authz.Anonymous(), true, false
	}
	pr, err := s.tokens.Authenticate(r.Context(), strings.TrimSpace(raw), clientIP(r))
	if err != nil {
		return authz.Anonymous(), true, false
	}
	return pr.Actor, true, true
}

// projectBearer es s.project para las rutas que también sirven a programas: quien manda `Authorization: Bearer` entra con el alcance
// de su token (un token de solo lectura no ve borradores aunque su titular sea mantenedor); sin cabecera, igual que s.project. Un
// token malo es 401 y un proyecto que el token no ve es 404, nunca una redirección al formulario de entrada.
func (s *Server) projectBearer(h func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User)) http.HandlerFunc {
	return s.projectBearerFor(authz.ProjectRead, h)
}

// projectBearerFor es projectBearer para una ruta que con token pide otro permiso (bajar un paquete con uno de instalar).
func (s *Server) projectBearerFor(need authz.Action, h func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User)) http.HandlerFunc {
	inner := s.project(h)
	return func(w http.ResponseWriter, r *http.Request) {
		actor, found, good := s.bearerActor(r)
		// El trabajo de CI baja con el mismo token con el que instala (el único con puntos, como en registryCaller).
		if scheme, raw, _ := strings.Cut(r.Header.Get("Authorization"), " "); !good && need == authz.PackageRead &&
			strings.EqualFold(scheme, "Bearer") && strings.Count(raw, ".") == 2 {
			if ci, err := s.exch.PackageActor(r.Context(), strings.TrimSpace(raw)); err == nil {
				actor, good = ci, true
			}
		}
		if !found {
			inner(w, r)
			return
		}
		if !good {
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub", error="invalid_token"`)
			http.Error(w, "El token no es válido, venció o se revocó.", http.StatusUnauthorized) // idioma: no (lo recibe el lector del canal)
			return
		}
		org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
		if err != nil {
			s.notFound(w, r)
			return
		}
		p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
		if errors.Is(err, pgx.ErrNoRows) && s.movedProject(w, r, org, actor) {
			return
		}
		// En duda no se sirve nada, tampoco a su dueño con un token: el nombre de jig puede ser hoy otro proyecto.
		if err != nil || p.JigdDoubtMs != nil || !s.authz.Can(r.Context(), actor, need, authz.ProjectRes(p)) {
			s.notFound(w, r)
			return
		}
		u, err := s.q.GetUser(r.Context(), actor.ID)
		if err != nil {
			s.notFound(w, r)
			return
		}
		ctx := authz.WithActor(context.WithValue(r.Context(), ctxActorKey{}, actor), func() authz.Actor { return actor })
		h(w, r.WithContext(ctx), vbase.ProjectRef{Org: org, Project: p}, &u)
	}
}

func (s *Server) registerVersionesFeed(p *http.ServeMux) {
	const v = "/{org}/{proj}/versiones"
	p.HandleFunc("GET "+v+".atom", s.projectBearer(s.relAtom))
	p.HandleFunc("GET "+v+"/ultima", s.projectBearer(s.relLast))
	p.HandleFunc("GET "+v+"/ultima/descargar/{name}", sinCopia(s.projectBearer(s.relLastDownload)))
}

// relSourceAlias son los nombres del código en la dirección fija: el archivo generado lleva la etiqueta en su nombre y quien
// escribe un guion no puede saberla.
var relSourceAlias = map[string]string{"codigo.tar.gz": "tar.gz", "codigo.zip": "zip"}

// relLastDownload lleva al archivo `name` (o a su `.sha256`) de la última versión publicada que no es preliminar. Solo redirige:
// los permisos, la caché, la cuenta de descargas y los bytes son los de la descarga de la versión. A `Location` llega el nombre
// guardado en la versión, nunca lo escrito en la dirección.
func (s *Server) relLastDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	ctx := r.Context()
	rel, err := s.rels.Latest(ctx, ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoLeimos.T(r.Context()), err.Error())
		return
	}
	if rel == nil {
		s.notFound(w, r)
		return
	}
	name, sum := strings.CutSuffix(r.PathValue("name"), ".sha256")
	stored, err := s.relFileName(ctx, rel.ID, name)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoLeimos.T(r.Context()), err.Error())
		return
	}
	if stored == "" {
		s.notFound(w, r)
		return
	}
	to := ref.Base() + "/versiones/" + url.PathEscape(rel.Tag) + "/descargar/" + url.PathEscape(stored)
	if sum {
		to += ".sha256"
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// relFileName es el nombre con el que la versión guarda `name`, o "" si no lo tiene. Un adjunto gana a `codigo.zip` y
// `codigo.tar.gz`: quien sube uno con ese nombre quiere que se baje ese.
func (s *Server) relFileName(ctx context.Context, relID uuid.UUID, name string) (string, error) {
	attached, err := s.rels.Attachments(ctx, relID)
	if err != nil {
		return "", err
	}
	for _, a := range attached {
		if strings.EqualFold(a.Name, name) {
			return a.Name, nil
		}
	}
	assets, err := s.rels.Assets(ctx, relID)
	if err != nil {
		return "", err
	}
	for _, a := range assets {
		if a.Name == name || a.Format == relSourceAlias[name] {
			return a.Name, nil
		}
	}
	if name == vcodigo.RelSumsName {
		return vcodigo.RelSumsName, nil
	}
	return "", nil
}

// relLast lleva a la última versión publicada que no es preliminar.
func (s *Server) relLast(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	rel, err := s.rels.Latest(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoLeimos.T(r.Context()), err.Error())
		return
	}
	if rel == nil {
		s.notFound(w, r)
		return
	}
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusFound)
}

// ---------- Atom ----------

const atomEntries = 30

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

type atomEntry struct {
	ID        string   `xml:"id"`
	Title     string   `xml:"title"`
	Updated   string   `xml:"updated"`
	Published string   `xml:"published"`
	Author    atomName `xml:"author"`
	Link      atomLink `xml:"link"`
	Category  *atomCat `xml:"category,omitempty"`
	Summary   string   `xml:"summary"`
	Content   atomText `xml:"content"`
}

type atomName struct {
	Name string `xml:"name"`
}

type atomCat struct {
	Term string `xml:"term,attr"`
}

type atomFeed struct {
	XMLName  xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Lang     string      `xml:"xml:lang,attr"`
	ID       string      `xml:"id"`
	Title    string      `xml:"title"`
	Subtitle string      `xml:"subtitle"`
	Updated  string      `xml:"updated"`
	Links    []atomLink  `xml:"link"`
	Entries  []atomEntry `xml:"entry"`
}

func atomTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func (s *Server) relAtom(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	ctx := r.Context()
	rels, err := s.rels.Newest(ctx, ref.Project.ID, atomEntries)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoLeimos.T(r.Context()), err.Error())
		return
	}
	site := strings.TrimRight(s.cfg.BaseURL, "/")
	base := site + ref.Base()
	feed := atomFeed{
		Lang: string(idioma.Actual(r.Context())), ID: base + "/versiones", Title: textos.EntregaCVerVersionesDe.T(r.Context(), ref.Org.Slug+"/"+ref.Project.Slug),
		Subtitle: textos.EntregaCVerCadaPublicada.T(r.Context()),
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: base + "/versiones.atom"}, {Rel: "alternate", Type: "text/html", Href: base + "/versiones"}},
	}
	var newest time.Time
	paint, cancel := context.WithTimeout(r.Context(), 3*time.Second) // entre todas las notas: el feed no se queda parado
	defer cancel()
	for _, rel := range rels {
		for _, at := range []time.Time{rel.Published, rel.Withdrawn} { // retirar también cambia el canal
			if at.After(newest) {
				newest = at
			}
		}
		feed.Entries = append(feed.Entries, s.atomEntryOf(paint, base, rel))
	}
	if newest.IsZero() {
		newest = ref.Project.CreatedAt.Time
	}
	w.Header().Set("Vary", "Authorization, Cookie, Accept-Language")
	writeAtom(w, r, feed, newest, ref.Project.Visibility != "public")
}

func (s *Server) atomEntryOf(ctx context.Context, base string, rel releases.Release) atomEntry {
	href := base + "/versiones/" + rel.Tag
	html, err := md.RenderReadme([]byte(rel.NotesMD), md.HTMLOptions{Ctx: ctx, NoMath: true})
	if (err != nil && !errors.Is(err, md.ErrBusy)) || md.Waiting(html) { // un lector no puede volver a pedirlo: solo el resumen
		html = ""
	}
	sum := textos.EntregaCVerCambioRef.T(ctx, rel.Ref()) + ": " + textos.EntregaFNCambios.T(ctx, rel.Summary.Total)
	if rel.PrevTag != "" {
		sum += " " + textos.EntregaCVerDesde.T(ctx, rel.PrevTag)
	}
	e := atomEntry{
		ID: href, Title: rel.Title, Updated: atomTime(rel.Published), Published: atomTime(rel.Published),
		Author: atomName{Name: rel.CreatedBy}, Link: atomLink{Rel: "alternate", Type: "text/html", Href: href},
		Summary: sum + ".", Content: atomText{Type: "html", Body: "<p>" + sum + ".</p>" + html},
	}
	if rel.Prerelease {
		e.Category = &atomCat{Term: "preliminar"}
	}
	if !rel.Withdrawn.IsZero() { // quien sigue el canal tiene que enterarse: cambia el título y la fecha de la entrada
		why := textos.EntregaCVerRetiradaPor.T(ctx, rel.WithdrawnReason)
		e.Title, e.Updated, e.Category = textos.EntregaCVerMarcaRetirada.T(ctx, e.Title), atomTime(rel.Withdrawn), &atomCat{Term: "retirada"}
		e.Summary = why + ". " + e.Summary
		e.Content.Body = "<p><strong>" + template.HTMLEscapeString(why) + "</strong></p>" + e.Content.Body
	}
	return e
}

// ---------- descarga: caché según quién puede verla ----------

// relCache pone la caché de lo que se descarga de una versión (archivos generados, adjuntos y sus sumas). Pública solo si
// cualquiera podría pedirlo, y 5 minutos: si el proyecto pasa a privado, una caché compartida (hay un CDN delante) no puede
// seguir sirviéndolo. Lo privado y los borradores no se guardan: quien pierde el permiso no depende de una copia.
func relCache(h http.Header, p store.Project, draft bool) {
	h.Add("Vary", "Authorization, Cookie")
	if p.Visibility == "public" && !draft {
		h.Set("Cache-Control", "public, max-age=300")
		return
	}
	h.Set("Cache-Control", "private, no-store")
}

// cacheInmutable es la caché de un @N o un marcador fijo en el navegador: un año sin preguntar.
const cacheInmutable = "private, max-age=31536000, immutable"

// cacheSoloPublico deja la caché larga a los proyectos públicos. En los demás no se guarda, como los adjuntos: quien
// cierra sesión o pierde el acceso en un equipo compartido no puede seguir recibiendo la copia del navegador.
func cacheSoloPublico(p store.Project, larga string) string {
	if p.Visibility == "public" {
		return larga
	}
	return "private, no-store"
}

// sinCopia pone `no-store` antes de mirar nada: así ni los 404 ni los 409 de la ruta se guardan. Lo que se entrega pone la suya.
func sinCopia(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}
