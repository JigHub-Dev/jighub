package mcpsrv

// El resumen de revisión (docs/diseno/RESUMEN-DE-REVISION.md) en texto corto: get_review, compare_changes y compare_projects con
// summary. Lo calcula /api/v1; aquí solo se pasa a texto, con lo que tiene señales delante.

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/resumenrev"
)

// digestOutput es a partir de cuánto texto se deja de listar archivos.
const digestOutput = 12000

var riskWords = map[string]string{resumenrev.RiskZone: "zona protegida", resumenrev.RiskPolicy: "cambia cómo se prueba o revisa",
	resumenrev.RiskNoTests: "sin pruebas", resumenrev.RiskTestRemoved: "quita pruebas", resumenrev.RiskHidden: "caracteres ocultos",
	resumenrev.RiskBinary: "binario", resumenrev.RiskLockfile: "candado de dependencias", resumenrev.RiskGenerated: "generado",
	resumenrev.RiskUnread: "sin mirar por dentro"}

// riskRank es la urgencia de la señal más urgente de un archivo; sin señales, el último.
func riskRank(risks []string) int {
	best := len(resumenrev.Risks)
	for _, r := range risks {
		if i := slices.Index(resumenrev.Risks, r); i >= 0 {
			best = min(best, i)
		}
	}
	return best
}

func (s *session) reviewSummary(ctx context.Context, route, what string, in textInput) (string, error) {
	var d resumenrev.ReviewDigest
	if err := s.get(ctx, route, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in)
	if d.Since > 0 {
		if d.Since == d.Version {
			t.line("Resumen de %s: no cambió nada, la versión %d es la actual.", what, d.Version)
			return t.finish(), nil
		}
		what += " (de la versión " + strconv.Itoa(d.Since) + " a la " + strconv.Itoa(d.Version) + ")"
	}
	var risks []string
	for _, r := range resumenrev.Risks {
		if n := d.Risks[r]; n > 0 {
			risks = append(risks, riskWords[r]+" "+strconv.Itoa(n))
		}
	}
	t.line("Resumen de %s: %d archivo(s), +%d -%d. Señales (archivos): %s.", what, d.FilesTotal, d.Added, d.Removed,
		cmp.Or(strings.Join(risks, ", "), "ninguna"))
	if d.ZonesUnknown != "" {
		t.line("Zonas sin saber: %s.", t.inline(d.ZonesUnknown, 200))
	}
	if d.OwnersUnknown != "" {
		t.line("Responsables sin saber: %s.", t.inline(d.OwnersUnknown, 200))
	}
	for _, why := range d.Truncated {
		t.line("Recortado: %s", t.inline(why, 400))
	}
	if len(d.Files) == 0 {
		return t.finish(), nil
	}
	files := slices.Clone(d.Files)
	slices.SortStableFunc(files, func(a, b resumenrev.DigestFile) int { return cmp.Compare(riskRank(a.Risks), riskRank(b.Risks)) })
	t.open()
	shown := 0
	for _, f := range files {
		if t.b.Len() >= digestOutput {
			break
		}
		shown++
		t.digestFile(f)
	}
	t.close()
	if rest := len(files) - shown + d.OmittedFiles; rest > 0 {
		t.line("Faltan %d archivo(s), los de menos señales primero en quedar fuera.", rest)
	}
	tool := "get_review con path (o compare_changes con path)"
	switch {
	case d.With != "":
		tool = "compare_projects con path"
	case d.Since > 0:
		tool = "get_review con since y path, desde esa versión"
	}
	t.line("El diff de un archivo: %s.", tool)
	return t.finish(), nil
}

func (t *text) digestFile(f resumenrev.DigestFile) {
	head := t.path(f.Path)
	if f.OldPath != "" {
		head = t.path(f.OldPath) + " -> " + head
	}
	head += " " + t.inline(f.Op, 20) + " +" + strconv.Itoa(f.Added) + " -" + strconv.Itoa(f.Removed)
	var marks []string
	for _, r := range f.Risks {
		mark := riskWords[r]
		switch {
		case r == resumenrev.RiskZone:
			mark += " " + t.inline(strings.Join(f.Zones, ", "), 200)
		case r == resumenrev.RiskHidden && f.Hidden != nil:
			var lines []string
			for _, n := range f.Hidden.Lines {
				lines = append(lines, strconv.Itoa(n))
			}
			if len(lines) > 0 {
				mark += " en línea(s) " + strings.Join(lines, ", ")
			}
		case r == resumenrev.RiskUnread:
			mark += ": " + t.inline(f.NotAnalyzed, 200)
		}
		marks = append(marks, mark)
	}
	if len(marks) > 0 {
		head += " [" + strings.Join(marks, "; ") + "]"
	}
	if f.Mixed {
		head += " (el tronco también lo cambió: puede traer líneas y definiciones que no son de quien propone)"
	}
	if len(f.Owners) > 0 {
		head += " responsables: " + t.inline(strings.Join(f.Owners, ", "), 200)
	}
	t.line("%s", head)
	var added, changed []string
	for _, x := range f.Definitions {
		name := x.Name
		if x.Scope != "" {
			name = x.Scope + "." + name
		}
		name = t.inline(name, 120)
		at := ":" + strconv.Itoa(cmp.Or(x.Line, x.OldLine))
		public := ""
		if x.Public {
			public = " (pública)"
		}
		switch x.What {
		case resumenrev.DefAdded:
			added = append(added, name+at)
		case resumenrev.DefChanged:
			if x.MovedTo != "" {
				at += " en " + t.path(x.MovedTo)
			}
			changed = append(changed, name+at)
		case resumenrev.DefRemoved:
			t.line("  quitada%s: %s (antes :%d) %s", public, name, x.OldLine, clip(t.path(x.Sig), searchLine))
		case resumenrev.DefMoved:
			t.line("  movida%s: %s a %s%s", public, name, t.path(x.MovedTo), at)
		case resumenrev.DefSignature:
			t.line("  firma%s: %s%s %s => %s", public, name, at, clip(t.path(x.Sig), searchLine), clip(t.path(x.NewSig), searchLine))
		}
	}
	if len(changed) > 0 {
		t.line("  cambiadas por dentro: %s", strings.Join(changed, ", "))
	}
	if len(added) > 0 {
		t.line("  añadidas: %s", strings.Join(added, ", "))
	}
	if f.MoreDefinitions > 0 {
		t.line("  … y %d definiciones más", f.MoreDefinitions)
	}
}
