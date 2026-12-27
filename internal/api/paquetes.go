package api

// API de Paquetes: leer, etiquetar, retirar. Publicar e instalar van por los registros (internal/web/paquetes_registro.go),
// que son los que hablan las herramientas.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/packages"
	"jighub/internal/store"
)

// PackageTools es lo que la web ya sabe hacer con los paquetes; se conecta con SetPackages.
type PackageTools struct {
	Pkgs *packages.Service
	// MayPublish y MayRetract deciden y explican (*packages.Error).
	MayPublish func(ctx context.Context, actor authz.Actor, p store.Project) error
	MayRetract func(ctx context.Context, actor authz.Actor, p store.Project) error
	// Audit anota lo hecho sobre un paquete.
	Audit func(ctx context.Context, p store.Project, action, id string, detail map[string]any)
}

// SetPackages registra las rutas de paquetes.
func (a *API) SetPackages(t PackageTools) {
	a.pkg = t
	b := "/api/v1/projects/{org}/{project}/packages"
	one := b + "/{format}/{name}"
	a.handle("GET "+b, a.any(a.pkgList))
	a.handle("GET "+b+"/setup", a.any(a.pkgSetup))
	a.handle("GET /api/v1/orgs/{org}/packages", a.any(a.pkgOrgList))
	a.handle("GET "+one, a.any(a.pkgGet))
	a.handle("PATCH "+one, a.need(a.pkgSettings))
	a.handle("DELETE "+one+"/versions/{version}", a.need(a.pkgRetract))
	a.handle("PUT "+one+"/tags/{label}", a.need(a.pkgTag))
	a.handle("DELETE "+one+"/tags/{label}", a.need(a.pkgUntag))
}

type packageJSON struct {
	Name          string    `json:"name"` // @organización/paquete
	Format        string    `json:"format"`
	Project       string    `json:"project"`
	LatestVersion string    `json:"latest_version,omitempty"`
	Downloads     int64     `json:"downloads"`
	KeepVersions  int       `json:"keep_versions"` // 0: todas
	UpdatedAt     time.Time `json:"updated_at"`
}

type packageVersionJSON struct {
	Version     string     `json:"version"`
	Tx          uint64     `json:"tx"`
	TxDeclared  bool       `json:"tx_declared"` // false: era la punta al publicar
	Tags        []string   `json:"tags"`
	PublishedBy string     `json:"published_by"`
	PublishedAt time.Time  `json:"published_at"`
	RetractedAt *time.Time `json:"retracted_at,omitempty"` // con fecha: ya no hay contenido
	TrashedAt   *time.Time `json:"trashed_at,omitempty"`   // con fecha: en la papelera del proyecto, aún se baja
	Downloads   int64      `json:"downloads"`
	File        string     `json:"file,omitempty"`
	Size        int64      `json:"size,omitempty"`
	SHA256      string     `json:"sha256,omitempty"`
	DownloadURL string     `json:"download_url,omitempty"`
	// Los demás archivos de la versión (PyPI: ruedas y sdist).
	MoreFiles []packageFileJSON `json:"more_files,omitempty"`
}

type packageFileJSON struct {
	File        string `json:"file"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"download_url"`
}

type packageDetailJSON struct {
	packageJSON
	Versions []packageVersionJSON `json:"versions"`
	Install  *packageInstallJSON  `json:"install,omitempty"` // cómo instalar la de latest en esta instalación
}

type packagePatch struct {
	KeepVersions *int `json:"keep_versions"`
}

type packageTagIn struct {
	Version string `json:"version"`
}

func pkgFail(w http.ResponseWriter, err error) {
	status, code, msg := packages.Classify(err)
	fail(w, status, code, msg)
}

// pkgProject resuelve el proyecto de la dirección pidiendo `package.read` (un token de solo instalar no lee el código).
func (a *API) pkgProject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err == nil {
		var p store.Project
		if p, err = a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")}); err == nil &&
			p.JigdDoubtMs == nil && a.can(r.Context(), c, authz.PackageRead, p) {
			closed, err := a.pkg.Pkgs.Suspended(r.Context(), p)
			if err != nil {
				pkgFail(w, err)
				return org, p, false
			}
			if closed {
				pkgFail(w, packages.ErrSuspended)
				return org, p, false
			}
			return org, p, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
	return org, store.Project{}, false
}

func (a *API) pkgOne(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, packages.Package, bool) {
	org, p, ok := a.pkgProject(w, r, c)
	if !ok {
		return org, p, packages.Package{}, false
	}
	pkg, err := a.pkg.Pkgs.Get(r.Context(), org.ID, r.PathValue("format"), r.PathValue("name"))
	if err == nil && pkg.ProjectID != p.ID {
		err = packages.ErrNotFound
	}
	if err != nil {
		pkgFail(w, err)
		return org, p, pkg, false
	}
	return org, p, pkg, true
}

func packageToJSON(org store.Organization, p store.Project, x packages.Package) packageJSON {
	return packageJSON{Name: "@" + org.Slug + "/" + x.Name, Format: x.Format, Project: p.Slug, LatestVersion: x.Latest,
		Downloads: x.Downloads, KeepVersions: x.Keep, UpdatedAt: x.Updated}
}

func (a *API) writePackages(w http.ResponseWriter, r *http.Request, out []packageJSON) {
	key := func(j packageJSON) string { return j.Name + " " + j.Format }
	// La base ordena con su intercalación; el cursor compara bytes.
	slices.SortFunc(out, func(x, y packageJSON) int { return strings.Compare(key(x), key(y)) })
	if page, good := paginate(w, r, out, key, ascKey); good {
		ok(w, page)
	}
}

func (a *API) pkgList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.pkgProject(w, r, c)
	if !good {
		return
	}
	list, err := a.pkg.Pkgs.List(r.Context(), org.ID, p.ID)
	if err != nil {
		pkgFail(w, err)
		return
	}
	out := []packageJSON{}
	for _, x := range list {
		out = append(out, packageToJSON(org, p, x))
	}
	a.writePackages(w, r, out)
}

func (a *API) pkgOrgList(w http.ResponseWriter, r *http.Request, c caller) {
	hidden := func() {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		hidden()
		return
	}
	list, err := a.pkg.Pkgs.List(r.Context(), org.ID, uuid.Nil)
	if err != nil {
		pkgFail(w, err)
		return
	}
	readable := map[uuid.UUID]*store.Project{}
	out := []packageJSON{}
	for _, x := range list {
		p, seen := readable[x.ProjectID]
		if !seen {
			if got, err := a.d.Q.GetProjectByID(r.Context(), x.ProjectID); err == nil && got.JigdDoubtMs == nil && a.can(r.Context(), c, authz.PackageRead, got) {
				closed, err := a.pkg.Pkgs.Suspended(r.Context(), got)
				if err != nil {
					pkgFail(w, err)
					return
				}
				if !closed {
					p = &got
				}
			}
			readable[x.ProjectID] = p
		}
		if p != nil {
			out = append(out, packageToJSON(org, *p, x))
		}
	}
	// Sin nada que enseñar, a quien no es de la organización se le responde como si no existiera.
	if len(out) == 0 {
		role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID)
		if err != nil || role == authz.RoleNone {
			hidden()
			return
		}
	}
	a.writePackages(w, r, out)
}

func (a *API) writePackage(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, pkg packages.Package) {
	vs, err := a.pkg.Pkgs.VersionsToShow(r.Context(), pkg)
	if err != nil {
		pkgFail(w, err)
		return
	}
	out := packageDetailJSON{packageJSON: packageToJSON(org, p, pkg), Versions: []packageVersionJSON{}}
	base := strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug + "/paquetes/" + pkg.Format + "/" + pkg.Name + "/descargar/"
	for _, v := range vs {
		j := packageVersionJSON{Version: v.Version, Tx: v.Tx, TxDeclared: v.TxDeclared, Tags: v.Tags, PublishedBy: v.PublishedBy,
			PublishedAt: v.Published, Downloads: v.Downloads}
		out.Downloads += v.Downloads
		if !v.Retracted.IsZero() {
			j.RetractedAt = &v.Retracted
		} else if v.File != nil {
			j.File, j.Size, j.SHA256, j.DownloadURL = v.File.Name, v.File.Size, v.File.SHA256, base+v.Version
			for _, f := range v.Files[1:] {
				j.MoreFiles = append(j.MoreFiles, packageFileJSON{File: f.Name, Size: f.Size, SHA256: f.SHA256,
					DownloadURL: base + v.Version + "?archivo=" + url.QueryEscape(f.Name)})
			}
		}
		if !v.Trashed.IsZero() {
			j.TrashedAt = &v.Trashed
		}
		for _, t := range v.Tags {
			if t == "latest" {
				out.LatestVersion = v.Version
			}
		}
		out.Versions = append(out.Versions, j)
	}
	out.Install = a.pkgInstall(org, p, pkg, vs)
	ok(w, out)
}

func (a *API) pkgGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, pkg, good := a.pkgOne(w, r, c)
	if good {
		a.writePackage(w, r, org, p, pkg)
	}
}

func (a *API) pkgSettings(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, pkg, good := a.pkgOne(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "package", pkg.ID.String())
		return
	}
	// Bajar el número saca versiones (una persona, para siempre): pide lo mismo que retirar (publicar, mantener, proyecto abierto).
	if err := a.pkg.MayRetract(r.Context(), c.actor, p); err != nil {
		pkgFail(w, err)
		return
	}
	var in packagePatch
	if !readBody(w, r, &in, bodyRules{max: 1 << 10}) {
		return
	}
	if in.KeepVersions == nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Manda `keep_versions`.")
		return
	}
	if err := a.pkg.Pkgs.SetKeep(r.Context(), p, pkg, *in.KeepVersions, c.actor); err != nil {
		pkgFail(w, err)
		return
	}
	a.pkg.Audit(r.Context(), p, "package.settings", "@"+org.Slug+"/"+pkg.Name, map[string]any{"conservar": *in.KeepVersions})
	pkg.Keep = *in.KeepVersions
	a.writePackage(w, r, org, p, pkg)
}

func (a *API) pkgRetract(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, pkg, good := a.pkgOne(w, r, c)
	if !good {
		return
	}
	err := a.pkg.MayRetract(r.Context(), c.actor, p)
	if err == nil {
		err = a.pkg.Pkgs.Retract(r.Context(), p, pkg, r.PathValue("version"), c.actor)
	}
	if err != nil {
		pkgFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) pkgTag(w http.ResponseWriter, r *http.Request, c caller) {
	var in packageTagIn
	a.retag(w, r, c, func(ctx context.Context, pkg packages.Package, tag string) error {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
		pos := &posReader{r: r.Body}
		if err := json.NewDecoder(pos).Decode(&in); err != nil {
			status, code, msg, _ := explainBody(r, &in, err, bodyRules{}, pos)
			return &packages.Error{Status: status, Code: code, Msg: msg}
		}
		if in.Version == "" {
			return &packages.Error{Status: http.StatusBadRequest, Code: "invalid_request", Msg: "Manda `version`."}
		}
		return a.pkg.Pkgs.SetTag(ctx, pkg, tag, in.Version, c.actor)
	})
}

func (a *API) pkgUntag(w http.ResponseWriter, r *http.Request, c caller) {
	a.retag(w, r, c, func(ctx context.Context, pkg packages.Package, tag string) error {
		return a.pkg.Pkgs.DeleteTag(ctx, pkg, tag, c.actor)
	})
}

func (a *API) retag(w http.ResponseWriter, r *http.Request, c caller, do func(context.Context, packages.Package, string) error) {
	org, p, pkg, good := a.pkgOne(w, r, c)
	if !good {
		return
	}
	err := a.pkg.MayPublish(r.Context(), c.actor, p)
	if err == nil {
		err = do(r.Context(), pkg, r.PathValue("label"))
	}
	if err != nil {
		pkgFail(w, err)
		return
	}
	a.pkg.Audit(r.Context(), p, "package.tagged", "@"+org.Slug+"/"+pkg.Name, map[string]any{"etiqueta": r.PathValue("label")})
	w.WriteHeader(http.StatusNoContent)
}
