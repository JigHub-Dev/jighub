package web

// El protocolo de Cargo (registro alternativo con índice disperso), bajo /registry/cargo/{org}/:
//
//	config.json · el índice (1/…, 2/…, 3/…, ab/cd/…) · api/v1/crates (publicar, buscar, bajar, yank y unyank)
//
// Cargo solo manda el token al leer si el registro entero dice `auth-required`, y eso no se puede decidir por crate. Por eso
// hay dos entradas: `…/{org}/`, sin token, para lo público, y `…/{org}/privado/`, que pide token para todo y enseña además lo
// privado que ese token pueda ver. `yank` es la papelera: quien ya lo tiene en su Cargo.lock lo sigue bajando.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/packages"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func cargoBodyLimit(path string) int64 {
	if strings.HasSuffix(path, "/api/v1/crates/new") {
		return packages.MaxCargoUpload
	}
	return 1 << 20
}

// cargoAt es la entrada por la que se pide.
type cargoAt struct {
	org     string
	private bool
}

func (s *Server) cargoRoute(w http.ResponseWriter, c regCall, rest string) {
	r := c.r
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	var at cargoAt
	at.org, rest, _ = strings.Cut(rest, "/")
	rest, at.private = strings.CutPrefix(rest, packages.CargoPrivate+"/")
	// Antes de mirar nada: la entrada privada contesta lo mismo a quien no trae token, exista o no la organización.
	if at.private && c.actor.IsAnonymous() {
		s.cargoNeedsToken(w, at)
		return
	}
	switch {
	case rest == "config.json" && read:
		base := packages.CargoBase(s.cfg.BaseURL, at.org, at.private)
		regJSON(w, http.StatusOK, map[string]any{"dl": base + "/api/v1/crates", "api": base, "auth-required": at.private})
		return
	case rest == "api/v1/crates" && read:
		s.cargoSearch(w, c, at)
		return
	case rest == "api/v1/crates/new" && r.Method == http.MethodPut:
		s.cargoPublish(w, c, at)
		return
	}
	if api, ok := strings.CutPrefix(rest, "api/v1/crates/"); ok {
		s.cargoCrate(w, c, at, strings.Split(api, "/"))
		return
	}
	name := rest[strings.LastIndexByte(rest, '/')+1:]
	if !read || !packages.ValidName(packages.Cargo, name) || rest != packages.CargoIndexPath(name) {
		regError(w, packages.ErrNotFound)
		return
	}
	s.cargoIndex(w, c, at, name)
}

func (s *Server) cargoNeedsToken(w http.ResponseWriter, at cargoAt) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
	regError(w, &packages.Error{Status: http.StatusUnauthorized, Msg: "Falta el token: ponlo en " + packages.CargoTokenVar(at.org) + // idioma: no, va al cliente de paquetes
		" (y `credential-provider = \"cargo:token\"` en el registro de .cargo/config.toml)."}) // idioma: no, va al cliente de paquetes
}

// cargoMissing dice, a quien no trae token, por dónde se lee lo privado: lo mismo exista o no.
func (s *Server) cargoMissing(c regCall, at cargoAt, err error) error {
	if c.actor.IsAnonymous() && errors.Is(err, packages.ErrNotFound) {
		return &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "No existe ese crate, o es privado: se lee con token por el índice sparse+" + // idioma: no, va al cliente de paquetes
			packages.CargoBase(s.cfg.BaseURL, at.org, true) + "/."}
	}
	return err
}

// cargoIndex es el archivo del índice de un crate.
func (s *Server) cargoIndex(w http.ResponseWriter, c regCall, at cargoAt, name string) {
	r, ctx := c.r, c.r.Context()
	found, err := s.visiblePackage(ctx, c.actor, at.org, packages.Cargo, name)
	if err != nil {
		regError(w, s.cargoMissing(c, at, err))
		return
	}
	// Toda escritura sube la revisión del paquete: sirve de ETag sin leer los manifiestos.
	etag := `"` + found.pkg.ID.String() + "-" + strconv.FormatInt(found.pkg.Rev, 10) + `"`
	h := w.Header()
	if r.Header.Get("If-None-Match") == etag {
		h.Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	size, err := s.pkgs.PackumentSize(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	slot, err := rawSlot(ctx, size)
	if err != nil {
		regError(w, err)
		return
	}
	defer slot()
	ctx, release, err := tope.Heavy.Reserve(ctx, packumentWeight(size))
	if err != nil {
		regError(w, err)
		return
	}
	defer release()
	vs, err := s.pkgs.VersionsWithManifest(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	body, err := packages.CargoIndex(found.pkg.Name, vs)
	if err == nil && len(body) == 0 {
		err = packages.ErrNotFound
	}
	if err != nil {
		regError(w, err)
		return
	}
	tope.Heavy.Yield(ctx, int64(len(body)))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeBudget))
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", etag)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// cargoCrate es api/v1/crates/{crate}/…: bajar, yank, unyank y los dueños, que no hay.
func (s *Server) cargoCrate(w http.ResponseWriter, c regCall, at cargoAt, segs []string) {
	r, ctx := c.r, c.r.Context()
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	var download, yank, unyank bool
	if len(segs) == 3 {
		download = segs[2] == "download" && read
		yank = segs[2] == "yank" && r.Method == http.MethodDelete
		unyank = segs[2] == "unyank" && r.Method == http.MethodPut
	}
	owners := len(segs) == 2 && segs[1] == "owners"
	if !download && !yank && !unyank && !owners {
		regError(w, packages.ErrNotFound)
		return
	}
	// Antes de buscar nada: que un anónimo no distinga lo que existe.
	if !download && c.actor.IsAnonymous() {
		s.cargoNeedsToken(w, at)
		return
	}
	if owners {
		regError(w, &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "Este registro no tiene dueños por crate: mandan los permisos del proyecto."}) // idioma: no, va al cliente de paquetes
		return
	}
	name, version := segs[0], segs[1]
	found, err := s.visiblePackage(ctx, c.actor, at.org, packages.Cargo, name)
	if err != nil {
		regError(w, s.cargoMissing(c, at, err))
		return
	}
	if !download {
		if err := s.mayRetract(ctx, c.actor, found.p); err != nil {
			regError(w, err)
			return
		}
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	v, ok := packages.Find(vs, version)
	if !ok || !v.Retracted.IsZero() {
		regError(w, packages.NoVersion(name, version))
		return
	}
	switch {
	case download:
		s.serveFile(w, r, v)
		return
	case yank:
		err = s.pkgs.Trash(ctx, found.p, found.pkg, version, c.actor.Handle)
	case !v.Trashed.IsZero():
		if err = s.pkgs.Untrash(ctx, found.p, found.pkg, version); err == nil {
			s.auditPackage(ctx, found.p, "package.restored", "@"+found.Org.Slug+"/"+name+"@"+version, map[string]any{"formato": packages.Cargo})
		}
	}
	if err != nil {
		regError(w, err)
		return
	}
	regJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// cargoSearch es `cargo search`: por nombre, entre lo que quien pide puede leer.
func (s *Server) cargoSearch(w http.ResponseWriter, c regCall, at cargoAt) {
	r, ctx := c.r, c.r.Context()
	type crate struct {
		Name        string `json:"name"`
		Max         string `json:"max_version"`
		Description string `json:"description"`
		id          uuid.UUID
	}
	hits, total := []crate{}, 0
	per, err := strconv.Atoi(r.URL.Query().Get("per_page"))
	if err != nil || per < 1 {
		per = 10
	}
	per = min(per, 100)
	q := packages.CargoCanonical(strings.ToLower(r.URL.Query().Get("q")))
	if org, err := s.q.GetOrgBySlug(ctx, at.org); err == nil {
		shut, err := s.authz.SSOShutsToken(ctx, c.actor, org.ID)
		if err == nil && shut {
			err = s.registrySSOError(org.Slug)
		}
		var list []packages.Package
		if err == nil {
			list, err = s.pkgs.List(ctx, org.ID, uuid.Nil)
		}
		if err != nil {
			regError(w, err)
			return
		}
		list = slices.DeleteFunc(list, func(p packages.Package) bool { return p.Format != packages.Cargo || p.Latest == "" })
		// Qué proyectos se ven se mira antes de filtrar por el texto: las consultas no dependen de lo que se busca.
		seen := map[uuid.UUID]bool{}
		for _, x := range list {
			if _, ok := seen[x.ProjectID]; !ok {
				seen[x.ProjectID] = s.cargoReadable(ctx, c.actor, x.ProjectID)
			}
		}
		for _, x := range list {
			if seen[x.ProjectID] && strings.Contains(packages.CargoCanonical(x.Name), q) {
				if total++; len(hits) < per {
					hits = append(hits, crate{Name: x.Name, Max: x.Latest, id: x.ID})
				}
			}
		}
		ids := make([]uuid.UUID, len(hits))
		for i, h := range hits {
			ids[i] = h.id
		}
		about, err := s.pkgs.CargoDescriptions(ctx, ids)
		if err != nil {
			regError(w, err)
			return
		}
		for i := range hits {
			hits[i].Description = about[hits[i].id]
		}
	}
	regJSON(w, http.StatusOK, map[string]any{"crates": hits, "meta": map[string]int{"total": total}})
}

// cargoReadable es la misma regla que visiblePackage, para una lista.
func (s *Server) cargoReadable(ctx context.Context, actor authz.Actor, project uuid.UUID) bool {
	p, err := s.q.GetProjectByID(ctx, project)
	return err == nil && p.JigdDoubtMs == nil && s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) && s.notSuspended(ctx, p) == nil
}

func (s *Server) cargoPublish(w http.ResponseWriter, c regCall, at cargoAt) {
	r, ctx := c.r, c.r.Context()
	if c.actor.IsAnonymous() {
		s.cargoNeedsToken(w, at)
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, at.org)
	if err != nil || !s.publishesSomewhere(ctx, c.actor, org.ID) {
		regError(w, noPublishThere(at.org))
		return
	}
	body, leave, err := receive(w, c, packages.MaxCargoUpload)
	if err != nil {
		regError(w, err)
		return
	}
	defer leave()
	bad := func(msg string) {
		regError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: msg})
	}
	meta, length, err := packages.ReadCargoPublish(body)
	if err != nil {
		regError(w, err)
		return
	}
	name, version := meta.Name, meta.Vers
	if !packages.ValidName(packages.Cargo, name) {
		regError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid_name", Msg: "Ese nombre de crate no vale aquí: minúsculas, números, - y _, " + // idioma: no, va al cliente de paquetes
			"que empiece por letra y de hasta 64. Cambia `name` en Cargo.toml."}) // idioma: no, va al cliente de paquetes
		return
	}
	if !packages.ValidVersion(packages.Cargo, version) {
		bad("La versión no es un número de versión válido.") // idioma: no, va al cliente de paquetes
		return
	}
	file, err := s.pkgs.Stage(ctx, org.ID, body, length, packages.MaxCrateFile)
	if err != nil {
		regError(w, err)
		return
	}
	defer file.Discard()
	if file.Size != length {
		bad("La publicación llegó cortada o con bytes de más.") // idioma: no, va al cliente de paquetes
		return
	}
	f, err := file.Open()
	if err != nil {
		regError(w, err)
		return
	}
	crate, err := packages.InspectCrate(f, name, version)
	_ = f.Close()
	if err != nil {
		regError(w, err)
		return
	}
	manifest, err := packages.CargoManifest(meta, crate)
	if err != nil {
		regError(w, err)
		return
	}
	p, err := s.cargoProject(ctx, c.actor, org, name, crate.Declared)
	if err != nil {
		regError(w, err)
		return
	}
	// El token y los permisos se miran otra vez: recibir el archivo puede tardar.
	again, ok := s.registryCaller(w, r)
	if !ok {
		return
	}
	u, err := s.mayPublish(ctx, again.actor, p)
	if err != nil {
		regError(w, err)
		return
	}
	declared, has := declaredTx(crate.Declared)
	tx, err := s.sourceTx(ctx, p, declared, has)
	if err != nil {
		regError(w, err)
		return
	}
	_, _, err = s.pkgs.PublishCargo(ctx, packages.Publication{
		Project: p, Format: packages.Cargo, Name: name, Version: version, Filename: name + "-" + version + ".crate",
		Tx: tx, TxDeclared: has, Manifest: manifest, Readme: crate.Readme, By: u.Handle, ByID: u.ID, ByAgent: u.Kind == "agent", File: file,
	})
	if err != nil {
		regError(w, err)
		return
	}
	other := []string{}
	if !at.private && p.Visibility != authz.VisPublic {
		other = append(other, "El proyecto "+p.Slug+" no es público: este crate solo se ve por el índice sparse+"+ // idioma: no, va al cliente de paquetes
			packages.CargoBase(s.cfg.BaseURL, org.Slug, true)+"/.")
	}
	regJSON(w, http.StatusOK, map[string]any{"warnings": map[string]any{"invalid_categories": []string{}, "invalid_badges": []string{}, "other": other}})
}

// cargoProject decide de qué proyecto es lo que se publica: el del crate si ya existe; si no, el que diga Cargo.toml
// (`repository` de esta instalación o `package.metadata.jighub.project`); y si no dice, el que se llame como el crate.
func (s *Server) cargoProject(ctx context.Context, actor authz.Actor, org store.Organization, name string, m map[string]any) (store.Project, error) {
	slug := declaredProject(m, s.cfg.BaseURL, org.Slug)
	pkg, err := s.pkgs.Get(ctx, org.ID, packages.Cargo, name)
	switch {
	case err == nil:
		p, err := s.q.GetProjectByID(ctx, pkg.ProjectID)
		if err != nil {
			return p, err
		}
		res := authz.ProjectRes(p)
		publishes := s.authz.Can(ctx, actor, authz.PackagePublish, res)
		if publishes && (slug == "" || slug == p.Slug) {
			return p, nil
		}
		// De quién es solo lo sabe quien ya ve ese proyecto.
		switch {
		case !publishes && !s.authz.Can(ctx, actor, authz.PackageRead, res):
			return p, packages.ErrTaken
		case !publishes:
			return p, &packages.Error{Status: http.StatusForbidden, Msg: "El crate «" + name + "» es del proyecto " + org.Slug + "/" + p.Slug + // idioma: no, va al cliente de paquetes
				" y este token no publica ahí: usa uno con package.publish para ese proyecto, o publica con otro nombre."} // idioma: no, va al cliente de paquetes
		}
		return p, &packages.Error{Status: http.StatusConflict, Code: "name_taken", Msg: "El crate «" + name + "» ya es del proyecto " + org.Slug + "/" + p.Slug + // idioma: no, va al cliente de paquetes
			" y el Cargo.toml nombra otro: corrige `repository`, o publica con otro nombre."} // idioma: no, va al cliente de paquetes
	case !errors.Is(err, packages.ErrNotFound):
		return store.Project{}, err
	}
	if slug == "" {
		slug = name
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if err != nil || !s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) {
		return p, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "no_project", Msg: "No se sabe de qué proyecto es el crate: pon en Cargo.toml " + // idioma: no, va al cliente de paquetes
			"repository = \"" + strings.TrimRight(s.cfg.BaseURL, "/") + "/" + org.Slug + "/nombre-del-proyecto\", con un proyecto donde puedas publicar."} // idioma: no, va al cliente de paquetes
	}
	return p, nil
}
