package api

// GET …/codeowners: si el CODEOWNERS del proyecto hará lo que su autor espera: líneas que se descartan, responsables que no
// existen o no pueden leer el proyecto (internal/duenos) y, con coverage=true, reglas que no alcanzan nada y archivos sin
// responsable (internal/codeowners).

import (
	"context"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/codesearch"
	"jighub/internal/duenos"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

type unknownOwnerJSON struct {
	Owner string `json:"owner"`
	Lines []int  `json:"lines"`
}

type deadRuleJSON struct {
	Line    int    `json:"line"`
	Pattern string `json:"pattern"`
}

type shadowedRuleJSON struct {
	Line    int    `json:"line"`
	Pattern string `json:"pattern"`
	By      int    `json:"by_line"`
}

type ownersCoverageJSON struct {
	Files    int                `json:"files"`
	Unowned  int                `json:"unowned_files"`
	Examples []string           `json:"unowned_examples"`
	Dead     []deadRuleJSON     `json:"dead_rules"`
	Shadowed []shadowedRuleJSON `json:"shadowed_rules"`
	// Partial: no se miraron todas las rutas; dead_rules y shadowed_rules pueden faltar.
	Partial bool `json:"partial"`
}

type codeownersCheckJSON struct {
	Tx         uint64             `json:"tx"`
	Codeowners bool               `json:"has_codeowners"`
	Unread     string             `json:"unread_reason,omitempty"`
	Rules      int                `json:"rules"`
	Ignored    []string           `json:"ignored"` // líneas que no hacen nada, con el porqué
	Unknown    []unknownOwnerJSON `json:"unknown_owners"`
	// AccessChecked: quien pregunta puede ver los accesos del proyecto, así que no_access se miró.
	AccessChecked bool               `json:"access_checked"`
	NoAccess      []unknownOwnerJSON `json:"no_access"`
	// Coverage solo va con coverage=true; sin la lista de archivos, coverage_unavailable dice por qué.
	Coverage            *ownersCoverageJSON `json:"coverage,omitempty"`
	CoverageUnavailable string              `json:"coverage_unavailable,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/codeowners"] = opDoc{Tag: tCodigo, Summary: "Revisar CODEOWNERS", Perm: authz.ProjectRead, Resp: codeownersCheckJSON{},
		Query: []Param{pRef, {Name: "coverage", In: "query", Type: "boolean", Desc: "Con `true`, cruza las reglas con los archivos: cuáles no alcanzan nada y qué archivos no tienen responsable."}},
		Desc:  "El `CODEOWNERS` de la raíz en `ref`: cuántas reglas valen, qué líneas se descartan y qué responsables no son ninguna cuenta ni equipo. A quien puede ver los accesos (`project.settings`) le dice además cuáles no pueden leer el proyecto."}
}

func (a *API) codeownersCheck(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	ctx := r.Context()
	if !fixed {
		tree, err := a.t.JD.Tree(ctx, p.JigdProject, 0, "")
		if err != nil {
			a.failJD(w, err)
			return
		}
		tx = tree.Tx
	}
	out := codeownersCheckJSON{Tx: tx, Ignored: []string{}, Unknown: []unknownOwnerJSON{}, NoAccess: []unknownOwnerJSON{}}
	b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, tx, "CODEOWNERS", maxOwnersFile)
	switch {
	case jigd.IsNotFound(err):
	case err != nil:
		a.failJD(w, err)
		return
	case int64(len(b)) < info.Size:
		out.Codeowners, out.Unread = true, "pesa demasiado o llegó incompleto"
	default:
		out.Codeowners = true
		file := codeowners.Parse(string(b))
		if file.Cut {
			out.Unread = file.CutWhy
		}
		out.Rules = len(file.Rules)
		out.Ignored = append(out.Ignored, file.Warnings...)
		unknown, err := duenos.Unknowns(ctx, a.d.Q, org, file)
		if err != nil {
			a.failProp(w, err)
			return
		}
		for _, u := range unknown {
			out.Unknown = append(out.Unknown, unknownOwnerJSON{Owner: u.Owner, Lines: u.Lines})
		}
		if a.can(ctx, c, authz.ProjectSettings, p) {
			shut, err := duenos.Shut(ctx, a.d.Q, org, file, func(ctx context.Context, u store.User) bool {
				return a.d.Authz.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p))
			})
			if err != nil {
				a.failProp(w, err)
				return
			}
			out.AccessChecked = true
			for _, u := range shut {
				out.NoAccess = append(out.NoAccess, unknownOwnerJSON{Owner: u.Owner, Lines: u.Lines})
			}
		}
		if r.URL.Query().Get("coverage") == "true" && !file.Cut {
			if !a.ownersCoverage(w, r, p, file, &out) {
				return
			}
		}
	}
	ok(w, out)
}

// ownersCoverage cruza las reglas con los archivos del @N. Sin poder leer la lista, el resto de la revisión sale igual; con
// falso ya contestó.
func (a *API) ownersCoverage(w http.ResponseWriter, r *http.Request, p store.Project, file *codeowners.File, out *codeownersCheckJSON) bool {
	ctx := codesearch.Enter(r.Context())
	defer codesearch.Leave(ctx)
	if codesearch.Refused(ctx) != nil {
		out.CoverageUnavailable = "el servidor está ocupado; vuelve a intentarlo en unos segundos"
		return true
	}
	held, good := a.heavy(w, r.WithContext(ctx), min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if !good {
		return false
	}
	snap, release, err := codesearch.Read(held.Context(), a.t.JD, p.ID, jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs), p.JigdProject, out.Tx)
	if err != nil {
		out.CoverageUnavailable = "no se pudo leer la lista de archivos (demasiados, o el servidor está ocupado)"
		return true
	}
	defer release()
	paths := make([]string, len(snap.Files))
	for i, f := range snap.Files {
		paths[i] = f.Path
	}
	c := file.Cover(paths)
	cov := &ownersCoverageJSON{Files: c.Files, Unowned: c.Unowned, Examples: append([]string{}, c.Examples...), Dead: []deadRuleJSON{}, Shadowed: []shadowedRuleJSON{}, Partial: c.Partial}
	for _, rule := range c.Dead {
		cov.Dead = append(cov.Dead, deadRuleJSON{Line: rule.Line, Pattern: rule.Pattern})
	}
	for _, s := range c.Shadowed {
		cov.Shadowed = append(cov.Shadowed, shadowedRuleJSON{Line: s.Rule.Line, Pattern: s.Rule.Pattern, By: s.By})
	}
	out.Coverage = cov
	return true
}
