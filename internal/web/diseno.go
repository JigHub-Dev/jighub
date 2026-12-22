package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/a-h/templ"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/diseno"
	"jighub/internal/imgproxy"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/static"
)

// El diseño propio de un perfil (HTML y CSS de la persona, o temas y bloques que se mueven).
//
// El perfil sigue siendo una página de jighub: nombre de usuario, seguir, denunciar, bloquear, insignias y la vuelta al diseño
// normal quedan fuera. Lo de la persona va en un <iframe sandbox> que carga /u/{handle}/diseno-doc, un documento sin scripts,
// sin formularios y de origen opaco, con una CSP que solo deja pedir sus imágenes y las tipografías de jighub. Se pinta
// siempre como para alguien sin cuenta: nada de lo que solo ve quien mira puede acabar dentro.

const (
	designSandbox  = "allow-top-navigation-by-user-activation"
	designCacheTTL = 15 * time.Second
	designMemory   = 8 << 20
)

// savedDesign es lo que se guarda: con «bloques», el HTML y el CSS salen de tema y bloques al pintar.
type savedDesign struct {
	Mode   string         `json:"modo"` // bloques | codigo
	HTML   string         `json:"html,omitempty"`
	CSS    string         `json:"css,omitempty"`
	Theme  diseno.Theme   `json:"tema"`
	Blocks []diseno.Block `json:"bloques,omitempty"`
}

func defaultDesign() savedDesign {
	return savedDesign{Mode: "bloques", Theme: diseno.Presets[0].Theme, Blocks: diseno.DefaultBlocks()}
}

func (d savedDesign) source() (string, string) {
	if d.Mode == "codigo" {
		return d.HTML, d.CSS
	}
	return diseno.Generate(d.Theme, d.Blocks)
}

// profileDesign lee borrador, publicado y anterior; sin fila devuelve pgx.ErrNoRows.
func (s *Server) profileDesign(ctx context.Context, who store.User) (draft, published *savedDesign, canUndo bool, updated time.Time, err error) {
	row, err := s.q.GetProfileDesign(ctx, who.ID)
	if err != nil {
		return nil, nil, false, time.Time{}, err
	}
	read := func(b []byte) *savedDesign {
		var d savedDesign
		if len(b) == 0 || json.Unmarshal(b, &d) != nil {
			return nil
		}
		return &d
	}
	return read(row.Draft), read(row.Published), len(row.Previous) > 0, row.UpdatedAt.Time, nil
}

// designShown dice si el perfil de who enseña su diseño propio: publicado, de una persona, y su perfil visible sin cuenta.
func (s *Server) designShown(ctx context.Context, who store.User) bool {
	if who.Kind == "agent" || who.DisabledAt.Valid || !s.com.CanSeeProfile(ctx, authz.Anonymous(), who) {
		return false
	}
	_, pub, _, _, err := s.profileDesign(ctx, who)
	return err == nil && pub != nil
}

// designCookie recuerda que quien mira prefiere los perfiles con el diseño normal.
const designCookie = "jighub_diseno"

// wantsDesign lee «?normal=1» (y «?normal=0» para volver) o la cookie. Vale aunque un diseño cuelgue la pestaña.
func (s *Server) wantsDesign(w http.ResponseWriter, r *http.Request) bool {
	set := func(value string, age int) {
		http.SetCookie(w, &http.Cookie{Name: designCookie, Value: value, Path: "/u/", MaxAge: age, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
	}
	switch r.URL.Query().Get("normal") {
	case "1":
		set("normal", 365*24*3600)
		return false
	case "0":
		set("", -1)
		return true
	}
	// Un navegador que no dice para qué pide (muy antiguo, o sin https) no podría llenar el marco: ve el diseño normal.
	c, err := r.Cookie(designCookie)
	return r.Header.Get("Sec-Fetch-Dest") != "" && (err != nil || c.Value != "normal")
}

// designRules son los enlaces que un diseño puede llevar.
func (s *Server) designRules() diseno.Rules {
	host := ""
	if u, err := url.Parse(s.origin); err == nil {
		host = u.Host
	}
	return diseno.Rules{Host: host, Reserved: designReserved()}
}

// designReserved son las rutas reservadas a las que un diseño no enlaza, calculadas una vez y en orden: van en las opciones
// del pintor, y con otro orden en cada llamada su caché no acertaría nunca. «u» sí se enlaza: es donde están los perfiles.
var designReserved = sync.OnceValue(func() []string {
	var names []string
	for k := range reserved {
		if k != "" && k != "u" {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return names
})

// anonProfile es lo que alguien sin cuenta ve del perfil de who.
func (s *Server) anonProfile(ctx context.Context, who store.User) (PublicProfileVM, error) {
	vm := PublicProfileVM{Who: who, IsAgent: who.Kind == "agent", Tab: "resumen"}
	projects, ids := s.visibleProjects(ctx, nil)
	byID := map[uuid.UUID]store.Project{}
	for _, p := range projects {
		byID[p.ID] = p
	}
	s.loadProfileExtras(ctx, &vm, who)
	if n, err := s.q.CountFollowersOfUser(ctx, &who.ID); err == nil {
		vm.Followers = int(n)
	}
	if n, err := s.q.CountFollowingOfUser(ctx, who.ID); err == nil {
		vm.Following = int(n)
	}
	fam, err := s.com.Family(ctx, who.ID)
	if err != nil {
		return vm, err
	}
	vm.PhotoHash = s.photosNow(ctx)[strings.ToLower(who.Handle)].Hash
	vm.Joined = desde(who.CreatedAt.Time)
	s.profileIdentity(ctx, &vm, nil, who, fam, ids)
	vm.Intro = s.accountIntro(ctx, nil, who)
	s.profileSummary(ctx, &vm, who, fam, community.Handles(fam), ids, byID)
	vm.Logros = s.logrosOf(ctx, who, fam, projects, ids)
	vm.Logros = slices.DeleteFunc(vm.Logros, func(l LogroVM) bool { return l.Key == "cuenta-desde" })
	vm.Agents = s.withStatus(ctx, vm.Agents)
	return vm, nil
}

// designDocument arma el documento del marco.
func (s *Server) designDocument(ctx context.Context, who store.User, d savedDesign, draft bool) ([]byte, error) {
	// Como para alguien sin cuenta, también lo que mira el actor del contexto.
	ctx = authz.WithActor(ctx, authz.Anonymous)
	ctx, release, err := tope.Heavy.Reserve(ctx, designMemory)
	if err != nil {
		return nil, err
	}
	defer release()
	body, css := d.source()
	rules := s.designRules()
	page, err := diseno.Clean(ctx, body, css, rules)
	if err != nil {
		return nil, err
	}
	vm, err := s.anonProfile(ctx, who)
	if err != nil {
		return nil, err
	}
	base := "/u/" + who.Handle
	moves := [][2]string{{imgproxy.Path + "?", base + "/diseno-web?"}}
	if org, ok := s.ownOrg(ctx, who); ok { // las imágenes relativas del README del proyecto «perfil»
		moves = append(moves, [2]string{"/" + org.Slug + "/" + perfilProject + "/crudo/", base + "/diseno-readme/"})
	}
	out := page.Body
	for _, name := range page.Blocks {
		var b strings.Builder
		if err := designBlock(name, vm).Render(ctx, &b); err != nil {
			return nil, err
		}
		out = strings.Replace(out, diseno.Marker(name), diseno.Relink(b.String(), rules, moves...), 1)
	}
	out, styles := s.placeImages(ctx, who, page, out, draft)

	var doc strings.Builder
	doc.WriteString("<!DOCTYPE html>\n<html lang=\"es\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><meta name=\"robots\" content=\"noindex\"><title>")
	doc.WriteString(templ.EscapeString("Perfil de @" + who.Handle))
	// La primera capa declarada gana entre reglas !important; con un nombre al azar la persona no puede escribir en ella.
	n := make([]byte, 8)
	_, _ = rand.Read(n)
	layer := "jh" + hex.EncodeToString(n)
	doc.WriteString("</title><style>@layer " + layer + ",jhbase;\n@layer " + layer + "{@media (prefers-reduced-motion:reduce){*,*::before,*::after{animation:none!important;transition:none!important;scroll-behavior:auto!important}}}\n")
	for _, f := range [][2]string{{"Geist", "fonts/geist.woff2"}, {"Geist Mono", "fonts/geist-mono.woff2"}, {"Bricolage Grotesque", "fonts/bricolage.woff2"}} {
		doc.WriteString("@font-face{font-family:'" + f[0] + "';font-weight:100 900;font-display:swap;src:url(\"" + s.origin + static.URL(f[1]) + "\") format(\"woff2\")}\n")
	}
	doc.WriteString("</style><style>" + diseno.Base + "</style><style>")
	theme, _ := diseno.Valid(d.Theme, nil)
	doc.WriteString(theme.Variables())
	doc.WriteString("</style><style>" + styles + "</style></head><body>\n")
	doc.WriteString(out)
	doc.WriteString("\n</body></html>\n")
	return []byte(doc.String()), nil
}

// placeImages pone en el sitio de cada «jh-img:N~» la dirección de la imagen guardada; las que no se guardaron quedan vacías.
func (s *Server) placeImages(ctx context.Context, who store.User, page diseno.Page, body string, draft bool) (string, string) {
	css := page.CSS
	if len(page.Images) == 0 {
		return body, css
	}
	saved := map[string]string{}
	if rows, err := s.q.ListProfileDesignImages(ctx, who.ID); err == nil {
		for _, r := range rows {
			saved[r.Src] = "/u/" + who.Handle + "/diseno-img/" + r.Hash
			if draft {
				saved[r.Src] += "?k=" + s.designPass(who.ID, r.Hash, time.Now())
			}
		}
	}
	var pairs []string
	for i, src := range page.Images {
		pairs = append(pairs, "jh-img:"+strconv.Itoa(i)+"~", saved[src])
	}
	r := strings.NewReplacer(pairs...)
	return r.Replace(body), r.Replace(css)
}

// designCache guarda unos segundos los documentos publicados: los pide cualquiera sin cuenta. Poco tiempo, para que lo que
// deja de ser público salga enseguida.
type designCache struct {
	mu    sync.Mutex
	items map[string]designCached
	size  int
}

type designCached struct {
	body  []byte
	until time.Time
}

func (c *designCache) get(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok && time.Now().Before(e.until) {
		return e.body
	}
	return nil
}

func (c *designCache) put(key string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil || c.size+len(body) > designCacheSize {
		c.items, c.size = map[string]designCached{}, 0
	}
	c.size += len(body) - len(c.items[key].body)
	c.items[key] = designCached{body, time.Now().Add(designCacheTTL)}
}

var designCacheSize = int(tope.OwnCaches.Designs)

var designDocs designCache

// designDoc sirve el documento del marco; con ?borrador=1, el borrador a su dueña.
func (s *Server) designDoc(w http.ResponseWriter, r *http.Request) {
	// El documento es solo para el marco: abierto como página se vería a pantalla completa, con la dirección de jighub y sin la
	// barra que dice de quién es. Sin la cabecera tampoco se entrega.
	if r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		w.Header().Set("Vary", "Sec-Fetch-Dest")
		http.Redirect(w, r, "/u/"+url.PathEscape(r.PathValue("handle")), http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || who.Kind == "agent" {
		s.notFound(w, r)
		return
	}
	viewer, logged := s.currentUser(r)
	draft := r.URL.Query().Get("borrador") == "1"
	var d *savedDesign
	var updated time.Time
	if draft {
		if !logged || viewer.ID != who.ID {
			s.notFound(w, r)
			return
		}
		d, _, _, updated, err = s.profileDesign(ctx, who)
		if errors.Is(err, pgx.ErrNoRows) {
			def := defaultDesign()
			d, err = &def, nil
		}
	} else {
		if !s.com.CanSeeProfile(ctx, authz.Anonymous(), who) || who.DisabledAt.Valid {
			s.notFound(w, r)
			return
		}
		_, d, _, updated, err = s.profileDesign(ctx, who)
	}
	if err != nil || d == nil {
		s.notFound(w, r)
		return
	}
	key := who.ID.String() + "|" + strconv.FormatInt(updated.UnixNano(), 36)
	var body []byte
	if !draft {
		body = designDocs.get(key)
	}
	if body == nil {
		if body, err = s.designDocument(ctx, who, *d, draft); err != nil {
			var mem *tope.MemoryError
			if errors.As(err, &mem) {
				mem.SetHeader(w.Header())
				http.Error(w, mem.UserMessage(), mem.Status())
				return
			}
			slog.ErrorContext(ctx, "no se pudo pintar el diseño del perfil", "cuenta", who.Handle, "error", err)
			body = []byte("<!DOCTYPE html><html lang=\"es\"><head><meta charset=\"utf-8\"><title>Diseño</title></head><body><p>No se pudo mostrar este diseño. Usa «Ver con el diseño normal».</p></body></html>")
		} else if !draft {
			designDocs.put(key, body)
		}
	}
	h := w.Header()
	h.Set("Content-Security-Policy", s.designCSP(who.Handle))
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-store")
	_, _ = w.Write(body)
}

// designCSP: nada salvo estilos en línea, las imágenes de este perfil y las tipografías propias. «sandbox» también aquí, para
// quien abra la dirección a mano.
func (s *Server) designCSP(handle string) string {
	return "sandbox " + designSandbox + "; default-src 'none'; style-src 'unsafe-inline'; img-src " + s.origin + "/u/" + handle + "/; font-src " +
		s.origin + static.URL("fonts/geist.woff2") + " " + s.origin + static.URL("fonts/geist-mono.woff2") + " " + s.origin + static.URL("fonts/bricolage.woff2") +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
}

// isDesignImage son las rutas de imágenes que pide el marco, sin cookies y desde un origen opaco.
func isDesignImage(path string) bool {
	p := strings.Split(path, "/") // "", "u", handle, "diseno-…"
	return len(p) >= 4 && p[1] == "u" && (p[3] == "diseno-img" || p[3] == "diseno-foto" || p[3] == "diseno-web" || p[3] == "diseno-readme")
}

// designOwner es la cuenta de la foto y de las imágenes del README en el marco, si tiene un diseño y su perfil se ve sin
// cuenta: las dos son ya públicas fuera de él.
func (s *Server) designOwner(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	who, err := s.userByHandle(r.Context(), r.PathValue("handle"))
	if err == nil && who.Kind != "agent" && s.com.CanSeeProfile(r.Context(), authz.Anonymous(), who) && !who.DisabledAt.Valid {
		if _, err = s.q.GetProfileDesign(r.Context(), who.ID); err == nil {
			return who, true
		}
	}
	http.NotFound(w, r)
	return store.User{}, false
}

// designImage sirve una imagen del diseño: la publicada, a cualquiera que vea el perfil; las demás, solo a su dueña (su
// sesión o la firma del borrador). Nada en cachés compartidas, para que al despublicar deje de verse.
func (s *Server) designImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || who.Kind == "agent" {
		http.NotFound(w, r)
		return
	}
	hash := r.PathValue("hash")
	img, err := s.q.GetProfileDesignImage(ctx, store.GetProfileDesignImageParams{UserID: who.ID, Hash: hash})
	if err != nil {
		http.NotFound(w, r)
		return
	}
	viewer, logged := s.currentUser(r)
	owner := (logged && viewer.ID == who.ID) || s.designPassOK(who.ID, hash, r.URL.Query().Get("k"), time.Now())
	public := img.Public && s.com.CanSeeProfile(ctx, authz.Anonymous(), who)
	if !owner && !public {
		http.NotFound(w, r)
		return
	}
	h.Set("Content-Type", img.ContentType)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if public {
		h.Set("Cache-Control", "private, no-cache") // se vuelve a preguntar cada vez
		h.Set("ETag", `"`+hash+`"`)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(img.Data))
}

// designPhoto y designWeb sirven al marco la foto y las imágenes del README, que fuera tienen ruta propia.
func (s *Server) designPhoto(w http.ResponseWriter, r *http.Request) {
	who, ok := s.designOwner(w, r)
	if !ok {
		return
	}
	hash := s.photosNow(r.Context())[strings.ToLower(who.Handle)].Hash
	if hash == "" {
		http.NotFound(w, r)
		return
	}
	img, err := s.q.GetAvatar(r.Context(), hash)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", img.ContentType)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "public, max-age=600")
	_, _ = w.Write(img.Large)
}

func (s *Server) designWeb(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.designOwner(w, r); ok {
		s.img.ServeHTTP(w, r) // solo direcciones firmadas por esta instalación
	}
}

// designReadme sirve al marco las imágenes relativas del README del proyecto «perfil», solo lo que se lee sin cuenta. Solo como
// imagen: un SVG abierto como página sería una pantalla falsa con la dirección de jighub.
func (s *Server) designReadme(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "Sec-Fetch-Dest")
	if r.Header.Get("Sec-Fetch-Dest") != "image" {
		http.NotFound(w, r)
		return
	}
	who, ok := s.designOwner(w, r)
	if !ok {
		return
	}
	ctx := authz.WithActor(r.Context(), authz.Anonymous)
	org, ok := s.ownOrg(ctx, who)
	cr, parsed := parseCodeRef(r.PathValue("path"))
	rel, err := cleanPath(cr.Rest)
	ctype := imageExt[strings.ToLower(path.Ext(rel))]
	if !ok || !parsed || !cr.HasRef || cr.Trunk != "" || err != nil || ctype == "" {
		http.NotFound(w, r)
		return
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: perfilProject})
	if err != nil || !s.canView(ctx, p, nil) {
		http.NotFound(w, r)
		return
	}
	f, _, release, err := s.openRaw(ctx, r, p, cr.Tx, rel, false)
	if err != nil {
		var mem *tope.MemoryError
		if errors.As(err, &mem) {
			s.jigdFail(w, r, err)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	defer release()
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	serveRaw(w, r, "", f)
}

// ---------- editor ----------

// DesignVM es la pantalla donde se diseña el perfil propio.
type DesignVM struct {
	Page      Page
	Handle    string
	Design    savedDesign
	Published bool
	Changed   bool // el borrador no es lo publicado
	CanUndo   bool
	Public    bool // el perfil se ve sin cuenta: sin eso el diseño no se enseña
	Notes     []string
	Hidden    []string // bloques sin colocar
	Focus     string   // el botón que recibe el foco: «subir:fijados»
}

// designNote es el porqué de un diseño que no se pudo revisar o guardar; `ours` si el fallo es nuestro.
func designNote(ctx context.Context, err error, ours string) string {
	var mem *tope.MemoryError
	switch {
	case errors.Is(err, diseno.ErrTooBig):
		return err.Error()
	case errors.As(err, &mem):
		return mem.UserMessage()
	}
	return messageFor(ctx, err, ours)
}

func (s *Server) designEditor(w http.ResponseWriter, r *http.Request, u store.User) {
	s.designRender(w, r, u, nil, "")
}

// designRender pinta el editor; con typed, el formulario vuelve con lo enviado y el aviso de por qué no se hizo.
func (s *Server) designRender(w http.ResponseWriter, r *http.Request, u store.User, typed *savedDesign, alert string) {
	ctx := r.Context()
	vm := DesignVM{Page: s.pageFor(w, r, u, "Diseño del perfil", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Diseño del perfil"}),
		Handle: u.Handle, Focus: r.URL.Query().Get("foco"), Design: defaultDesign(), Public: s.com.CanSeeProfile(ctx, authz.Anonymous(), u)}
	draft, pub, undo, _, err := s.profileDesign(ctx, u)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu diseño", err.Error())
		return
	}
	if draft != nil {
		vm.Design = *draft
	}
	vm.CanUndo, vm.Published = undo, pub != nil
	if pub != nil && draft != nil {
		a, _ := json.Marshal(draft)
		b, _ := json.Marshal(pub)
		vm.Changed = string(a) != string(b)
	}
	status := http.StatusOK
	if typed != nil {
		vm.Design, status = *typed, http.StatusUnprocessableEntity
		vm.Page.FlashKind, vm.Page.Flash = "peligro", alert
	}
	placed := map[string]bool{}
	for _, b := range vm.Design.Blocks {
		placed[b.ID] = true
	}
	for _, id := range diseno.Blocks {
		if !placed[id] {
			vm.Hidden = append(vm.Hidden, id)
		}
	}
	body, css := vm.Design.source()
	if page, err := diseno.Clean(ctx, body, css, s.designRules()); err != nil {
		vm.Notes = []string{designNote(ctx, err, "No pudimos revisar tu diseño. Recarga la página.")}
	} else {
		vm.Notes = page.Removed
	}
	s.render(w, r, status, designPage(vm))
}

// designForm lee el formulario sobre el borrador que había.
func designForm(r *http.Request, d savedDesign) savedDesign {
	if m := r.PostFormValue("modo"); m == "codigo" || m == "bloques" {
		d.Mode = m
	}
	// El formulario manda los saltos de línea como CR LF.
	lines := func(k string) string { return strings.ReplaceAll(r.PostFormValue(k), "\r\n", "\n") }
	if _, ok := r.PostForm["html"]; ok {
		d.HTML, d.CSS = lines("html"), lines("css")
	}
	if _, ok := r.PostForm["fuente"]; ok {
		t := diseno.Theme{Font: r.PostFormValue("fuente"), Corners: r.PostFormValue("esquinas"), Borders: r.PostFormValue("bordes"), Density: r.PostFormValue("densidad")}
		if r.PostFormValue("fondo_propio") != "" {
			t.Background = r.PostFormValue("fondo")
		}
		if r.PostFormValue("acento_propio") != "" {
			t.Accent = r.PostFormValue("acento")
		}
		d.Theme = t
		for i, b := range d.Blocks {
			d.Blocks[i].Variant = r.PostFormValue("v_" + b.ID)
			d.Blocks[i].Boxed = r.PostFormValue("c_"+b.ID) != ""
		}
	}
	d.Theme, d.Blocks = diseno.Valid(d.Theme, d.Blocks)
	if d.Mode == "codigo" && d.HTML == "" && d.CSS == "" { // al pasar a código se parte de lo que ya se veía
		d.HTML, d.CSS = diseno.Generate(d.Theme, d.Blocks)
	}
	return d
}

// moveBlock sube, baja, cambia de columna, quita o pone un bloque.
func moveBlock(blocks []diseno.Block, verb, id string) []diseno.Block {
	i := slices.IndexFunc(blocks, func(b diseno.Block) bool { return b.ID == id })
	if verb == "poner" {
		if i < 0 && slices.Contains(diseno.Blocks, id) {
			return append(blocks, diseno.Block{ID: id})
		}
		return blocks
	}
	if i < 0 {
		return blocks
	}
	// El vecino de su misma columna.
	near := func(step int) int {
		for j := i + step; j >= 0 && j < len(blocks); j += step {
			if blocks[j].Narrow == blocks[i].Narrow {
				return j
			}
		}
		return -1
	}
	switch verb {
	case "subir", "bajar":
		step := 1
		if verb == "subir" {
			step = -1
		}
		if j := near(step); j >= 0 {
			blocks[i], blocks[j] = blocks[j], blocks[i]
		}
	case "pasar":
		blocks[i].Narrow = !blocks[i].Narrow
	case "quitar":
		blocks = slices.Delete(blocks, i, i+1)
	}
	return blocks
}

func (s *Server) designPost(w http.ResponseWriter, r *http.Request, u store.User) {
	const back = "/ajustes/perfil/diseno"
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.finish(w, r, back, errors.New("No se pudo leer el formulario."), "")
		return
	}
	d := defaultDesign()
	draft, _, _, _, err := s.profileDesign(ctx, u)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.finish(w, r, back, err, "")
		return
	}
	if draft != nil {
		d = *draft
	}
	verb, arg, _ := strings.Cut(r.PostFormValue("accion"), ":")
	switch verb {
	case "deshacer":
		_, err = s.q.UndoProfileDraft(ctx, u.ID)
		s.finish(w, r, back, err, "Deshecho.")
		return
	case "normal":
		s.finish(w, r, back, s.unpublishDesign(ctx, u), "Tu perfil vuelve al diseño normal. El borrador sigue aquí.")
		return
	}
	d = designForm(r, d)
	ok := "Borrador guardado. Así se ve abajo."
	switch verb {
	case "subir", "bajar", "pasar", "quitar", "poner":
		d.Blocks = moveBlock(d.Blocks, verb, arg)
	case "tema":
		for _, p := range diseno.Presets {
			if p.ID == arg {
				d.Mode, d.Theme, d.Blocks = "bloques", p.Theme, slices.Clone(p.Blocks)
			}
		}
	case "ejemplo":
		for _, e := range diseno.Examples() {
			if e.ID == arg {
				d.Mode, d.HTML, d.CSS = "codigo", e.HTML, e.CSS
			}
		}
	case "partir": // del modo sin código al código que genera, para seguir a mano
		d.HTML, d.CSS = diseno.Generate(d.Theme, d.Blocks)
		d.Mode = "codigo"
	case "importar":
		h, c, err := s.designFromProject(ctx, u)
		if err != nil {
			s.designRender(w, r, u, &d, keptText(designNote(ctx, err, formNotSaved)))
			return
		}
		d.Mode, d.HTML, d.CSS = "codigo", h, c
		ok = "Traídos perfil.html y perfil.css de tu proyecto «perfil»."
	}
	if len(d.HTML)+len(d.CSS) > diseno.MaxSource {
		s.designRender(w, r, u, &d, keptText(diseno.ErrTooBig.Error()))
		return
	}
	raw, err := json.Marshal(d)
	if err != nil {
		s.designRender(w, r, u, &d, keptText(designNote(ctx, err, formNotSaved)))
		return
	}
	// Primero las imágenes: si el diseño no se puede pintar, no se guarda.
	_, failed, err := s.fetchDesignImages(ctx, u, d)
	if err != nil {
		s.designRender(w, r, u, &d, keptText(designNote(ctx, err, formNotSaved)))
		return
	}
	if err := s.q.SaveProfileDraft(ctx, store.SaveProfileDraftParams{UserID: u.ID, Draft: raw}); err != nil {
		s.designRender(w, r, u, &d, keptText(designNote(ctx, err, formNotSaved)))
		return
	}
	if verb == "publicar" {
		if err := s.publishDesign(ctx, u, d); err != nil {
			s.designRender(w, r, u, &d, designNote(ctx, err, "No pudimos publicarlo. Es un fallo nuestro; inténtalo de nuevo.")+" El borrador sí quedó guardado.")
			return
		}
		ok = "Publicado: ya se ve en tu perfil."
	}
	if err := s.pruneDesignImages(ctx, u); err != nil {
		slog.ErrorContext(ctx, "no se pudieron borrar imágenes sin uso", "error", err)
	}
	// El aviso viaja en una cookie y por encima de 400 bytes no se enseña: el primero y cuántos quedan.
	if len(failed) > 0 {
		ok += " " + failed[0] + "."
		if len(failed) > 1 {
			ok += " Otros avisos: " + strconv.Itoa(len(failed)-1) + "."
		}
	}
	to := back
	switch verb {
	case "subir", "bajar", "pasar": // con teclado, el foco vuelve al mismo botón
		to += "?foco=" + url.QueryEscape(verb+":"+arg)
	case "": // un control que se aplica al cambiarlo
		if id := r.PostFormValue("foco"); id != "" {
			to += "?foco=" + url.QueryEscape("campo:"+id)
		}
	}
	s.finish(w, r, to, nil, ok)
}

// pruneDesignImages borra las imágenes que ya no usa ni el borrador, ni lo publicado, ni lo que «Deshacer» devolvería.
func (s *Server) pruneDesignImages(ctx context.Context, who store.User) error {
	row, err := s.q.GetProfileDesign(ctx, who.ID)
	if err != nil {
		return err
	}
	keep := []string{}
	for _, raw := range [][]byte{row.Draft, row.Published, row.Previous} {
		var d savedDesign
		if len(raw) == 0 || json.Unmarshal(raw, &d) != nil {
			continue
		}
		body, css := d.source()
		page, err := diseno.Clean(ctx, body, css, s.designRules())
		if err != nil {
			return err
		}
		keep = append(keep, page.Images...)
	}
	return s.q.PruneProfileDesignImages(ctx, store.PruneProfileDesignImagesParams{UserID: who.ID, Keep: keep})
}

// designFromProject lee perfil.html y perfil.css de la raíz del proyecto «perfil», el mismo del README del perfil: así se
// puede subir con jig y traerlo aquí.
func (s *Server) designFromProject(ctx context.Context, u store.User) (string, string, error) {
	missing := errors.New("No encontramos perfil.html en tu proyecto «perfil». Súbelo con jig y vuelve a intentarlo.")
	org, ok := s.ownOrg(ctx, u)
	if !ok {
		return "", "", missing
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: perfilProject})
	if err != nil || !s.canView(ctx, p, &u) {
		return "", "", missing
	}
	st, err := s.loadStatus(ctx, p)
	if err != nil || st.Tip == 0 {
		return "", "", missing
	}
	read := func(name string) (string, error) {
		b, _, err := s.jd.ReadFile(ctx, p.JigdProject, st.Tip, name, diseno.MaxSource+1)
		if err != nil {
			return "", err
		}
		if len(b) > diseno.MaxSource {
			return "", diseno.ErrTooBig
		}
		if !utf8.Valid(b) {
			return "", errors.New(name + " no es texto.")
		}
		return string(b), nil
	}
	h, err := read("perfil.html")
	if err != nil {
		return "", "", missing
	}
	css, err := read("perfil.css")
	if errors.Is(err, diseno.ErrTooBig) {
		return "", "", err
	}
	return h, css, nil
}

func orValue(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// ---------- salida a otro sitio ----------

// outLink enseña adónde lleva un enlace de fuera antes de ir: no redirige solo.
func (s *Server) outLink(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("u")
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2000 || strings.ContainsRune(raw, '\\') || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		s.notFound(w, r)
		return
	}
	// Se enseña en punycode. Con el nombre de jighub, en el puerto que sea, no es salir: no se ofrece.
	if ours, valid := diseno.Site(u, s.designRules().Host); !valid || ours {
		s.notFound(w, r)
		return
	}
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	// La consulta saldría tal cual: lo que no sea ASCII se escapa, para que nada le dé la vuelta al texto (U+202E).
	u.RawQuery = asciiOnly(u.RawQuery)
	// Si el nombre lleva letras de otro alfabeto, también como se leería: verlas juntas delata una imitación.
	read, err := idna.ToUnicode(u.Hostname())
	if err != nil || read == u.Hostname() {
		read = ""
	}
	s.render(w, r, http.StatusOK, outLinkPage(s.liteUser(w, r, up, "", "Vas a salir de jighub"), u.String(), u.Host, read))
}

// asciiOnly escapa los espacios y los bytes fuera de ASCII de una consulta; lo demás queda como venía.
func asciiOnly(q string) string {
	var b strings.Builder
	for i := range len(q) {
		if c := q[i]; c == ' ' || c >= 0x80 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
