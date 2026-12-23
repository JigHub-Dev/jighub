package api

// GET …/card: la ficha de un proyecto para quien llega a trabajar en él, en una llamada: estructura, lenguajes, guías,
// licencia, cómo probar, responsables y zonas protegidas. Sale de la lista de archivos y de unos pocos archivos; no ejecuta
// nada del proyecto (internal/fichaproyecto).

import (
	"math"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/fichaproyecto"
	"jighub/internal/jigd"
	"jighub/internal/lenguajes"
)

const (
	// maxCardRules son las reglas de CODEOWNERS que se dan: las últimas, que son las que mandan.
	maxCardRules     = 40
	maxCardLanguages = 10
)

type cardRuleJSON struct {
	Pattern string   `json:"pattern"`
	Owners  []string `json:"owners"`
}

type cardZoneJSON struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}

type projectCardViewJSON struct {
	Org         string         `json:"org"`
	Project     string         `json:"project"`
	Visibility  string         `json:"visibility"`
	Description string         `json:"description"`
	Tx          uint64         `json:"tx"`
	Languages   []languageJSON `json:"languages"`
	fichaproyecto.ProjectCard
	// Owners son las reglas de CODEOWNERS, en su orden (gana la última que alcanza la ruta).
	Owners          []cardRuleJSON `json:"owner_rules"`
	OwnersTruncated bool           `json:"owner_rules_truncated,omitempty"`
	// Zones son las zonas protegidas de principal hoy; zones_unknown, que no se pudo saber.
	Zones        []cardZoneJSON `json:"protected_zones"`
	ZonesUnknown bool           `json:"zones_unknown,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/card"] = opDoc{Tag: tCodigo, Summary: "Ficha del proyecto para trabajar en él", Perm: authz.ProjectRead, Resp: projectCardViewJSON{},
		Query: []Param{pRef},
		Desc:  "Carpetas de la raíz con su peso, lenguajes, guías (AGENTS.md, CLAUDE.md, README, CONTRIBUTING…), licencia, órdenes para probar y construir (las de `jig.toml` con `declared`; las demás se deducen de los manifiestos), reglas de `CODEOWNERS` y zonas protegidas. jighub no ejecuta ninguna de esas órdenes: son del proyecto, léelas antes de correrlas."}
}

func (a *API) projectCard(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, _, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	snap, held, done, good := a.fileList(w, r, p, tx)
	if !good {
		return
	}
	defer done()
	ctx := held.Context()
	read := func(path string, max int) ([]byte, bool) {
		b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, snap.Tx, path, int64(max))
		if err != nil {
			return nil, false
		}
		return b, int64(len(b)) >= info.Size
	}
	out := projectCardViewJSON{Org: org.Slug, Project: p.Slug, Visibility: p.Visibility, Description: p.Description, Tx: snap.Tx,
		Languages: []languageJSON{}, Owners: []cardRuleJSON{}, Zones: []cardZoneJSON{}}
	sum, _ := breakdown(snap.Files, "", a.attributesAt(ctx, p, snap))
	for _, x := range lenguajes.Partes(sum, maxCardLanguages) {
		out.Languages = append(out.Languages, languageJSON{Name: x.Nombre, Bytes: x.Bytes, Files: x.Archivos, Percent: math.Round(x.Porcentaje*10) / 10})
	}
	files := make([]fichaproyecto.File, len(snap.Files))
	for i, f := range snap.Files {
		files[i] = fichaproyecto.File{Path: f.Path, Size: f.Size}
	}
	out.ProjectCard = fichaproyecto.Build(files, read)
	if b, ok := read("CODEOWNERS", maxOwnersFile); ok {
		if file := codeowners.Parse(string(b)); !file.Cut {
			rules := file.Rules
			if len(rules) > maxCardRules {
				rules, out.OwnersTruncated = rules[len(rules)-maxCardRules:], true
			}
			for _, rule := range rules {
				out.Owners = append(out.Owners, cardRuleJSON{Pattern: rule.Pattern, Owners: append([]string{}, rule.Owners...)})
			}
		}
	}
	if jigd.TrunkOf(ctx) == "" {
		pol, err := a.t.JD.ApprovalPolicy(ctx, p.JigdProject)
		switch {
		case err != nil:
			out.ZonesUnknown = true
		case pol.Enabled:
			for _, z := range pol.Zones {
				out.Zones = append(out.Zones, cardZoneJSON{Name: z.Name, Paths: append([]string{}, z.Paths...)})
			}
		}
	}
	ok(w, out)
}
