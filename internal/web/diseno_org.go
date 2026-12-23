package web

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/diseno"
	"jighub/internal/espacio"
	"jighub/internal/imgproxy"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// El diseño propio de la página de una organización (/{org}). Es el mismo mecanismo que el del perfil (diseno.go): mismo
// limpiador, documento aparte en un marco aislado, mismas cabeceras y mismo trato de imágenes y enlaces. Lo editan sus dueños,
// lo ve quien ve la organización y se pinta como la ve alguien sin cuenta. Las rutas cuelgan de /orgs/{org}: bajo /{org}
// chocarían con los nombres de sus proyectos.

func (s *Server) registerOrgDesign(g *http.ServeMux) {
	g.HandleFunc("GET /orgs/{org}/diseno", s.needUser(s.orgDesignEditor))
	g.HandleFunc("POST /orgs/{org}/diseno", s.needUser(s.orgDesignPost))
	g.HandleFunc("GET /orgs/{org}/diseno-doc", s.orgDesignDoc)
	g.HandleFunc("GET /orgs/{org}/diseno-img/{hash}", s.orgDesignImage)
	g.HandleFunc("GET /orgs/{org}/diseno-web", s.orgDesignWeb)
	g.HandleFunc("GET /orgs/{org}/diseno-readme/{path...}", s.orgDesignReadme)
}

func defaultOrgDesign() savedDesign {
	p := diseno.OrgPresets[0]
	return savedDesign{Mode: "bloques", Theme: p.Theme, Blocks: slices.Clone(p.Blocks)}
}

func (s *Server) orgDesignRules() diseno.Rules {
	r := s.designRules()
	r.Blocks = diseno.OrgBlocks
	return r
}

// orgDesign lee borrador, publicado y anterior; sin fila devuelve pgx.ErrNoRows.
func (s *Server) orgDesign(ctx context.Context, org store.Organization) (draft, published *savedDesign, canUndo bool, updated time.Time, err error) {
	row, err := s.q.GetOrgDesign(ctx, org.ID)
	if err != nil {
		return nil, nil, false, time.Time{}, err
	}
	return readDesign(row.Draft), readDesign(row.Published), len(row.Previous) > 0, row.UpdatedAt.Time, nil
}

// canDesignOrg: solo los dueños.
func (s *Server) canDesignOrg(ctx context.Context, viewer *store.User, org store.Organization) bool {
	return viewer != nil && s.authz.Can(ctx, authz.ActorOf(*viewer), authz.OrgSettings, authz.OrgRes(org.ID))
}

// orgDesignSeen dice si viewer ve el diseño de org: las mismas reglas que su página y, si es privada, además la de haber
// entrado con SSO o con dos pasos cuando la organización lo exige.
func (s *Server) orgDesignSeen(ctx context.Context, org store.Organization, viewer *store.User) bool {
	if !s.orgShown(ctx, org, viewer) {
		return false
	}
	if !org.Private {
		return true
	}
	wall, err := s.needsLogin(ctx, org, actorOf(viewer))
	return err == nil && !wall
}

// orgHasDesign dice si hay un diseño publicado.
func (s *Server) orgHasDesign(ctx context.Context, org store.Organization) bool {
	_, pub, _, _, err := s.orgDesign(ctx, org)
	return err == nil && pub != nil
}

// orgDesignCookie recuerda que quien mira prefiere las organizaciones con el diseño normal.
const orgDesignCookie = "jighub_diseno_org"

// ---------- el documento del marco ----------

// OrgDesignDocVM es lo que los bloques enseñan de una organización: lo que ve alguien sin cuenta.
type OrgDesignDocVM struct {
	Org       store.Organization
	Intro     ProfileIntroVM
	Projects  []CardVM
	Members   []PersonRef
	Links     []community.Link
	Followers int
}

func (s *Server) anonOrg(ctx context.Context, org store.Organization) OrgDesignDocVM {
	vm := OrgDesignDocVM{Org: org, Intro: s.orgIntro(ctx, nil, org, false), Members: s.orgPeople(ctx, org)}
	vm.Links, _ = s.com.OrgLinks(ctx, org.ID)
	projects, _ := s.visibleProjects(ctx, nil)
	var ids []uuid.UUID
	for _, p := range projects {
		if p.OrgID == org.ID {
			ids = append(ids, p.ID)
		}
	}
	cards, _ := s.com.CardsOf(ctx, ids)
	vm.Projects = cardVMs(cards)
	if n, err := s.q.CountFollowersOfOrg(ctx, &org.ID); err == nil {
		vm.Followers = int(n)
	}
	return vm
}

// orgDesignDocument arma el documento del marco. viewer es quien lo pide (uuid.Nil: nadie): las imágenes que no son de
// cualquiera llevan su firma.
func (s *Server) orgDesignDocument(ctx context.Context, org store.Organization, d savedDesign, viewer uuid.UUID, draft bool) ([]byte, error) {
	// Como para alguien sin cuenta, también lo que mira el actor del contexto.
	ctx = authz.WithActor(ctx, authz.Anonymous)
	ctx, release, err := tope.Heavy.Reserve(ctx, designMemory)
	if err != nil {
		return nil, err
	}
	defer release()
	body, css := d.sourceFor(diseno.OrgBlocks)
	rules := s.orgDesignRules()
	page, err := diseno.Clean(ctx, body, css, rules)
	if err != nil {
		return nil, err
	}
	vm := s.anonOrg(ctx, org)
	base := "/orgs/" + org.Slug
	web := base + "/diseno-web?"
	if org.Private && viewer != uuid.Nil { // el proxy ignora «k»; la ruta lo comprueba antes de pasarle la petición
		web += "k=" + s.orgDesignPass(org.ID, viewer, orgWebPass, time.Now()) + "&"
	}
	moves := [][2]string{
		{imgproxy.Path + "?", web},
		{"/" + org.Slug + "/" + perfilProject + "/crudo/", base + "/diseno-readme/"}, // las relativas del README del proyecto «perfil»
	}
	out := page.Body
	for _, name := range page.Blocks {
		var b strings.Builder
		if err := orgDesignBlock(name, vm).Render(ctx, &b); err != nil {
			return nil, err
		}
		out = strings.Replace(out, diseno.Marker(name), diseno.Relink(b.String(), rules, moves...), 1)
	}
	styles := page.CSS
	if len(page.Images) > 0 {
		saved := map[string]string{}
		if rows, err := s.q.ListOrgDesignImages(ctx, org.ID); err == nil {
			for _, r := range rows {
				saved[r.Src] = base + "/diseno-img/" + r.Hash
				if (draft || org.Private) && viewer != uuid.Nil {
					saved[r.Src] += "?k=" + s.orgDesignPass(org.ID, viewer, r.Hash, time.Now())
				}
			}
		}
		out, styles = putImages(page.Images, saved, out, styles)
	}
	return s.designShell("Página de "+org.Name, d.Theme, styles, out), nil
}

// orgDesignDoc sirve el documento del marco; con ?borrador=1, el borrador a los dueños.
func (s *Server) orgDesignDoc(w http.ResponseWriter, r *http.Request) {
	// Solo para el marco, como el del perfil. Se redirige sin mirar nada: la respuesta no dice si la organización existe.
	if r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		w.Header().Set("Vary", "Sec-Fetch-Dest")
		http.Redirect(w, r, "/"+url.PathEscape(r.PathValue("org")), http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	var viewer *store.User
	id := uuid.Nil
	if u, logged := s.currentUser(r); logged {
		viewer, id = &u, u.ID
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgDesignSeen(ctx, org, viewer) {
		s.notFound(w, r)
		return
	}
	draft := r.URL.Query().Get("borrador") == "1"
	var d *savedDesign
	var updated time.Time
	if draft {
		if !s.canDesignOrg(ctx, viewer, org) {
			s.notFound(w, r)
			return
		}
		d, _, _, updated, err = s.orgDesign(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) {
			def := defaultOrgDesign()
			d, err = &def, nil
		}
	} else {
		_, d, _, updated, err = s.orgDesign(ctx, org)
	}
	if err != nil || d == nil {
		s.notFound(w, r)
		return
	}
	// Solo se guarda lo de una organización pública: el de una privada lleva la firma de quien lo pide.
	cached := !draft && !org.Private
	key := "o|" + org.ID.String() + "|" + strconv.FormatInt(updated.UnixNano(), 36)
	var body []byte
	if cached {
		body = designDocs.get(key)
	}
	if body == nil {
		if body, err = s.orgDesignDocument(ctx, org, *d, id, draft); err != nil {
			var mem *tope.MemoryError
			if errors.As(err, &mem) {
				mem.SetHeader(w.Header())
				http.Error(w, mem.UserMessage(), mem.Status())
				return
			}
			slog.ErrorContext(ctx, "no se pudo pintar el diseño de la organización", "organización", org.Slug, "error", err)
			body = []byte("<!DOCTYPE html><html lang=\"es\"><head><meta charset=\"utf-8\"><title>Diseño</title></head><body><p>No se pudo mostrar este diseño. Usa «Ver página normal».</p></body></html>")
		} else if cached {
			designDocs.put(key, body)
		}
	}
	h := w.Header()
	h.Set("Content-Security-Policy", s.designCSP("/orgs/"+org.Slug+"/"))
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-store")
	_, _ = w.Write(body)
}

// ---------- imágenes ----------

// El marco no manda cookies: lo que no es de cualquiera lleva una firma que caduca pronto, de esa organización, esa imagen y
// esa persona, y al servirla se vuelve a comprobar qué puede ver (con la red desde la que pide).

const orgWebPass = "web" // la firma de las imágenes externas, que no tienen huella propia

func (s *Server) orgDesignSign(org, viewer uuid.UUID, hash string, expires int64) string {
	m := hmac.New(sha256.New, s.designKey)
	m.Write([]byte("org\x00")) // para que no valga como firma de un perfil
	m.Write(org[:])
	m.Write(viewer[:])
	m.Write([]byte(hash + "." + strconv.FormatInt(expires, 10)))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

func (s *Server) orgDesignPass(org, viewer uuid.UUID, hash string, now time.Time) string {
	expires := now.Add(designPassTTL).Unix()
	return strconv.FormatInt(expires, 10) + "." + viewer.String() + "." + s.orgDesignSign(org, viewer, hash, expires)
}

func (s *Server) orgDesignPassViewer(org uuid.UUID, hash, pass string, now time.Time) (uuid.UUID, bool) {
	parts := strings.Split(pass, ".")
	if len(parts) != 3 {
		return uuid.Nil, false
	}
	expires, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || now.Unix() >= expires {
		return uuid.Nil, false
	}
	viewer, err := uuid.Parse(parts[1])
	if err != nil || !hmac.Equal([]byte(parts[2]), []byte(s.orgDesignSign(org, viewer, hash, expires))) {
		return uuid.Nil, false
	}
	return viewer, true
}

// orgFrameViewer es quien pide algo para el marco: su sesión o, sin ella, la firma del documento.
func (s *Server) orgFrameViewer(r *http.Request, org store.Organization, hash string) *store.User {
	if u, logged := s.currentUser(r); logged {
		return &u
	}
	id, ok := s.orgDesignPassViewer(org.ID, hash, r.URL.Query().Get("k"), time.Now())
	if !ok {
		return nil
	}
	u, err := s.q.GetUser(r.Context(), id)
	if err != nil || u.DisabledAt.Valid {
		return nil
	}
	return &u
}

// orgDesignImage sirve una imagen del diseño: la publicada, a quien vea la organización; las demás, solo a los dueños.
func (s *Server) orgDesignImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	hash := r.PathValue("hash")
	img, err := s.q.GetOrgDesignImage(ctx, store.GetOrgDesignImageParams{OrgID: org.ID, Hash: hash})
	if err != nil {
		http.NotFound(w, r)
		return
	}
	public := img.Public && !org.Private
	if !public {
		viewer := s.orgFrameViewer(r, org, hash)
		if !s.canDesignOrg(ctx, viewer, org) && (!img.Public || viewer == nil || !s.orgDesignSeen(ctx, org, viewer)) {
			http.NotFound(w, r)
			return
		}
	}
	h.Set("Content-Type", img.ContentType)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if public {
		h.Set("Cache-Control", "private, no-cache") // se vuelve a preguntar cada vez
		h.Set("ETag", `"`+hash+`"`)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(img.Data))
}

// orgDesignWeb sirve al marco las imágenes externas, por el proxy.
func (s *Server) orgDesignWeb(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err == nil {
		_, err = s.q.GetOrgDesign(ctx, org.ID)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if org.Private {
		viewer := s.orgFrameViewer(r, org, orgWebPass)
		if viewer == nil || !s.orgDesignSeen(ctx, org, viewer) {
			http.NotFound(w, r)
			return
		}
	}
	s.img.ServeHTTP(w, r) // solo direcciones firmadas por esta instalación
}

// orgDesignReadme sirve al marco las imágenes relativas del README del proyecto «perfil», solo lo que se lee sin cuenta y solo
// como imagen.
func (s *Server) orgDesignReadme(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "Sec-Fetch-Dest")
	if r.Header.Get("Sec-Fetch-Dest") != "image" {
		http.NotFound(w, r)
		return
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err == nil {
		_, err = s.q.GetOrgDesign(r.Context(), org.ID)
	}
	if err != nil || org.Private {
		http.NotFound(w, r)
		return
	}
	ctx := authz.WithActor(r.Context(), authz.Anonymous)
	s.designReadmeFile(w, r.WithContext(ctx), org, true)
}

// ---------- editor ----------

func (vm DesignVM) action() string {
	if vm.Org == "" {
		return "/ajustes/perfil/diseno"
	}
	return "/orgs/" + vm.Org + "/diseno"
}

func (vm DesignVM) preview() string {
	if vm.Org == "" {
		return "/u/" + vm.Handle + "/diseno-doc?borrador=1"
	}
	return "/orgs/" + vm.Org + "/diseno-doc?borrador=1"
}

func (vm DesignVM) allowed() []string {
	if vm.Org == "" {
		return diseno.Blocks
	}
	return diseno.OrgBlocks
}

func (vm DesignVM) presets() []diseno.Preset {
	if vm.Org == "" {
		return diseno.Presets
	}
	return diseno.OrgPresets
}

// examples: los ejemplos de HTML usan bloques de un perfil; una organización no tiene.
func (vm DesignVM) examples() []diseno.Example {
	if vm.Org == "" {
		return diseno.Examples()
	}
	return nil
}

func (vm DesignVM) prompt() string {
	if vm.Org == "" {
		return designPrompt(vm.Handle)
	}
	s := "Diseña la página de mi organización en jighub (" + vm.Org + "). Devuélveme dos archivos: perfil.html (solo el contenido del body) y perfil.css.\n" +
		"Reglas: sin JavaScript, sin formularios, sin @import ni @font-face. Las tipografías disponibles son Geist, Geist Mono y Bricolage Grotesque.\n" +
		"Coloca los bloques de jighub con estas etiquetas, cada una una sola vez y con su cierre:"
	for _, b := range diseno.OrgBlocks {
		s += " <jh-" + b + "></jh-" + b + ">"
	}
	return s + ".\nLos bloques usan las clases jh-readme, jh-fijados, jh-proyectos-todos, jh-proyectos, jh-proyecto, jh-miembros, jh-datos, jh-seguidores, jh-lista-limpia y jh-tenue, " +
		"y las variables --jh-fondo, --jh-texto, --jh-texto-2, --jh-linea, --jh-panel, --jh-acento, --jh-fuente, --jh-radio, --jh-borde y --jh-hueco. " +
		"Tiene que verse bien en un móvil y leerse bien (contraste 4,5:1).\nAntes de escribir, pregúntame qué queremos transmitir."
}

// orgDesignFor es la organización de la dirección si u es dueño. Quien no la ve recibe el 404 de una inventada; quien la ve
// pero no la dirige, el 403.
func (s *Server) orgDesignFor(w http.ResponseWriter, r *http.Request, u store.User) (store.Organization, bool) {
	ctx := r.Context()
	slug := r.PathValue("org")
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if err == nil && s.canDesignOrg(ctx, &u, org) {
		return org, true
	}
	if _, _, err := s.com.OrgTarget(ctx, authz.ActorOf(u), slug, community.TieNone); err != nil {
		s.targetFail(w, r, err)
	} else {
		s.fail(w, r, http.StatusForbidden, "Eso lo editan los dueños de la organización", "El diseño de la página de una organización lo cambian sus dueños.")
	}
	return store.Organization{}, false
}

func (s *Server) orgDesignEditor(w http.ResponseWriter, r *http.Request, u store.User) {
	if org, ok := s.orgDesignFor(w, r, u); ok {
		s.orgDesignRender(w, r, u, org, nil, "")
	}
}

func (s *Server) orgDesignRender(w http.ResponseWriter, r *http.Request, u store.User, org store.Organization, typed *savedDesign, alert string) {
	ctx := r.Context()
	vm := DesignVM{Page: s.pageFor(w, r, u, "Diseño de "+org.Name, "", Crumb{Label: org.Name, Href: "/" + org.Slug}, Crumb{Label: "Diseño"}),
		Handle: u.Handle, Org: org.Slug, OrgHidden: org.Private, Focus: r.URL.Query().Get("foco"), Design: defaultOrgDesign(), Public: true}
	draft, pub, undo, _, err := s.orgDesign(ctx, org)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el diseño", err.Error())
		return
	}
	if vm.Withdrawn, err = s.q.ModerationHoldsOrg(ctx, org.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el diseño", err.Error())
		return
	}
	s.designScreen(w, r, vm, s.orgDesignRules(), draft, pub, undo, typed, alert)
}

func (s *Server) orgDesignPost(w http.ResponseWriter, r *http.Request, u store.User) {
	org, ok := s.orgDesignFor(w, r, u)
	if !ok {
		return
	}
	t := s.orgDesignTarget(r.Context(), u, org)
	t.render = func(typed *savedDesign, alert string) { s.orgDesignRender(w, r, u, org, typed, alert) }
	s.designSubmit(w, r, t)
}

// orgDesignTarget es lo que se le puede hacer al diseño de la página de org (el formulario y la API: diseno_api.go).
func (s *Server) orgDesignTarget(ctx context.Context, u store.User, org store.Organization) designTarget {
	return designTarget{
		back: "/orgs/" + org.Slug + "/diseno", allowed: diseno.OrgBlocks, start: defaultOrgDesign(), presets: diseno.OrgPresets,
		draft: func() (*savedDesign, error) {
			d, _, _, _, err := s.orgDesign(ctx, org)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil
			}
			return d, err
		},
		undo: func() error {
			_, err := s.q.UndoOrgDraft(ctx, org.ID)
			return err
		},
		unpublish: func() error { return s.unpublishOrgDesign(ctx, org) },
		save: func(raw []byte) error {
			return s.q.SaveOrgDraft(ctx, store.SaveOrgDraftParams{OrgID: org.ID, Draft: raw})
		},
		fetch:   func(d savedDesign) ([]string, error) { return s.fetchOrgDesignImages(ctx, u, org, d) },
		publish: func(d savedDesign) error { return s.publishOrgDesign(ctx, org, d) },
		prune:   func() error { return s.pruneOrgDesignImages(ctx, org) },
		files: func() (string, string, error) {
			return s.designFiles(ctx, u, org, errors.New("No encontramos perfil.html en el proyecto «perfil» de la organización. Súbelo con jig y vuelve a intentarlo."))
		},
		imported:  "Traídos perfil.html y perfil.css del proyecto «perfil» de la organización.",
		normal:    "La página vuelve al diseño normal. El borrador sigue aquí.",
		published: "Publicado: ya se ve en la página de la organización.",
		held:      func() (bool, error) { return s.q.ModerationHoldsOrg(ctx, org.ID) },
		withdrawn: "La instalación retiró este diseño: no se ve, aunque lo publiques. El borrador quedó guardado.",
	}
}

// fetchOrgDesignImages trae las imágenes que faltan. El tope de descargas es de quien guarda; el espacio, de la organización.
func (s *Server) fetchOrgDesignImages(ctx context.Context, by store.User, org store.Organization, d savedDesign) ([]string, error) {
	body, css := d.sourceFor(diseno.OrgBlocks)
	page, err := diseno.Clean(ctx, body, css, s.orgDesignRules())
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListOrgDesignImages(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	have, total := map[string]bool{}, int64(0)
	for _, r := range rows {
		have[r.Src], total = true, total+int64(r.Size)
	}
	got, add, failed := s.downloadDesignImages(ctx, by.ID, org.ID, page.Images, have, total)
	if len(got) == 0 {
		return failed, nil
	}
	owner := func(ctx context.Context) (espacio.Owner, error) { return s.space.OwnerOf(ctx, org.ID) }
	return failed, s.storeDesignImages(ctx, owner, add, func(ctx context.Context, q store.Querier) error {
		for _, g := range got {
			if err := q.PutOrgDesignImage(ctx, store.PutOrgDesignImageParams{OrgID: org.ID, Hash: g.hash, Src: g.src, ContentType: g.ctype, Data: g.data}); err != nil {
				return err
			}
		}
		return nil
	})
}

// publishOrgDesign publica el borrador y deja a la vista solo sus imágenes. Si algo falla a medias, quedan privadas.
func (s *Server) publishOrgDesign(ctx context.Context, org store.Organization, d savedDesign) error {
	body, css := d.sourceFor(diseno.OrgBlocks)
	page, err := diseno.Clean(ctx, body, css, s.orgDesignRules())
	if err != nil {
		return err
	}
	if err := s.q.HideOrgDesignImages(ctx, org.ID); err != nil {
		return err
	}
	if _, err := s.q.PublishOrgDesign(ctx, org.ID); err != nil {
		return err
	}
	return s.q.ShowOrgDesignImages(ctx, store.ShowOrgDesignImagesParams{OrgID: org.ID, Shown: append([]string{}, page.Images...)})
}

// unpublishOrgDesign vuelve al diseño normal; las imágenes, primero.
func (s *Server) unpublishOrgDesign(ctx context.Context, org store.Organization) error {
	if err := s.q.HideOrgDesignImages(ctx, org.ID); err != nil {
		return err
	}
	return s.q.UnpublishOrgDesign(ctx, org.ID)
}

// pruneOrgDesignImages borra las imágenes que ya no usa el borrador, lo publicado ni el paso anterior.
func (s *Server) pruneOrgDesignImages(ctx context.Context, org store.Organization) error {
	row, err := s.q.GetOrgDesign(ctx, org.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	keep, err := usedImages(ctx, s.orgDesignRules(), diseno.OrgBlocks, row.Draft, row.Published, row.Previous)
	if err != nil {
		return err
	}
	return s.q.PruneOrgDesignImages(ctx, store.PruneOrgDesignImagesParams{OrgID: org.ID, Keep: keep})
}
