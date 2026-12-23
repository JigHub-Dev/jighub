package api

// Cómo se instala y se publica con la dirección de esta instalación: lo que un agente necesita sin abrir la web.

import (
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/packages"
	"jighub/internal/store"
)

type packageInstallJSON struct {
	Version string `json:"version"`
	NPMRC   string `json:"npmrc,omitempty"` // líneas de .npmrc (solo npm)
	Command string `json:"command"`
}

type packageSetupJSON struct {
	Project         string `json:"project"`
	Permission      string `json:"publish_permission"`
	CanPublish      bool   `json:"can_publish"` // con el token o la sesión de esta petición
	Blocked         string `json:"publish_blocked,omitempty"`
	NPMRC           string `json:"npmrc"`
	PackageJSON     string `json:"package_json"`
	NPMPublish      string `json:"npm_publish"`
	NPMInstall      string `json:"npm_install"`
	GenericPublish  string `json:"generic_publish"`
	GenericDownload string `json:"generic_download"`
	CICommand       string `json:"ci_command"`
	CINote          string `json:"ci_note"`
	Limits          string `json:"limits"`
}

func (a *API) pkgSetup(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.pkgProject(w, r, c)
	if !good {
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	file := packages.GenericURL(base, org.Slug, p.Slug, "NOMBRE", "VERSION", "ARCHIVO")
	out := packageSetupJSON{
		Project:     org.Slug + "/" + p.Slug,
		Permission:  string(authz.PackagePublish),
		NPMRC:       packages.NPMRC(base, org.Slug, true),
		PackageJSON: `{ "name": "@` + org.Slug + `/NOMBRE", "version": "1.0.0", "jighub": { "project": "` + p.Slug + `" } }`,
		NPMPublish:  "npm publish",
		NPMInstall:  "npm install @" + org.Slug + "/NOMBRE",
		GenericPublish: `curl --fail-with-body -X PUT -H "Authorization: Bearer $JIGHUB_TOKEN" --data-binary @ARCHIVO '` +
			file + "'",
		GenericDownload: `curl -fL -o ARCHIVO -H "Authorization: Bearer $JIGHUB_TOKEN" '` + file + "'",
		CICommand: "TOKEN=$(curl -sSf " + base + "/oauth/token \\\n" +
			"  -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \\\n" +
			"  -d subject_token_type=urn:ietf:params:oauth:token-type:jwt \\\n" +
			"  -d audience=" + base + "/registry \\\n" +
			"  -d jighub_org=" + org.Slug + " -d jighub_project=" + p.Slug + " \\\n" +
			"  --data-urlencode \"subject_token=$OIDC\" | jq -r .access_token)\n" +
			"export JIGHUB_TOKEN=\"$TOKEN\"",
		CINote: "$OIDC es el token del trabajo de tu CI, como en el ejemplo de la política de identidad de CI. Hace falta una política con «Publicar y retirar paquetes» para este proyecto (" +
			base + "/orgs/" + org.Slug + "/identidad-ci). El token que sale dura minutos y solo sirve para paquetes.",
		Limits: packages.Limits(),
	}
	if err := a.pkg.MayPublish(r.Context(), c.actor, p); err != nil {
		status, _, msg := packages.Classify(err)
		if status == http.StatusInternalServerError {
			pkgFail(w, err)
			return
		}
		out.Blocked = msg
	} else {
		out.CanPublish = true
	}
	ok(w, out)
}

// pkgInstall es la orden para instalar la versión de «latest» o, sin ella, la vigente más nueva; nil si no queda ninguna.
func (a *API) pkgInstall(org store.Organization, p store.Project, pkg packages.Package, vs []packages.Version) *packageInstallJSON {
	var chosen *packages.Version
	for i := range vs {
		v := &vs[i]
		if !v.Retracted.IsZero() || v.File == nil {
			continue
		}
		latest := false
		for _, t := range v.Tags {
			latest = latest || t == "latest"
		}
		if latest || chosen == nil {
			chosen = v
		}
		if latest {
			break
		}
	}
	if chosen == nil {
		return nil
	}
	private := p.Visibility != authz.VisPublic
	out := &packageInstallJSON{Version: chosen.Version}
	if pkg.Format == packages.NPM {
		out.NPMRC = packages.NPMRC(a.d.BaseURL, org.Slug, private)
		out.Command = "npm install @" + org.Slug + "/" + pkg.Name + "@" + chosen.Version
		return out
	}
	out.Command = packages.DownloadCommand(packages.GenericURL(a.d.BaseURL, org.Slug, p.Slug, pkg.Name, chosen.Version, chosen.File.Name),
		chosen.File.Name, chosen.File.SHA256, private)
	return out
}
