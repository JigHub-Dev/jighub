package web

// Quién revisa el archivo que se está viendo: la regla de CODEOWNERS que lo alcanza
// (docs/diseno/QUIEN-REVISA-UNA-RUTA.md).

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/codeowners"
	"jighub/internal/duenos"
	"jighub/internal/store"
)

// FileOwners es lo que la cabecera de un archivo dice de sus responsables.
type FileOwners struct {
	Names string // «@ana, @acme/web»
	Rule  string // qué regla lo decidió
}

// fileOwners es nil si CODEOWNERS no existe, no se leyó entero o no da responsable a la ruta.
func (s *Server) fileOwners(ctx context.Context, org store.Organization, p store.Project, tx uint64, rel string) *FileOwners {
	f := s.codeownersOf(ctx, p, tx)
	if f == nil || f.Cut {
		return nil
	}
	rule, found := f.Match(rel)
	if !found || len(rule.Owners) == 0 {
		return nil
	}
	groups := make([]codeowners.Group, len(rule.Owners))
	for i, o := range rule.Owners {
		groups[i] = codeowners.Group{Owner: o}
	}
	names := []string{}
	for _, g := range s.currentOwners(ctx, org, groups) {
		names = append(names, "@"+g.Owner)
	}
	return &FileOwners{Names: strings.Join(names, ", "), Rule: "CODEOWNERS, línea " + strconv.Itoa(rule.Line) + ": " + rule.Pattern}
}

// maxIdleRules son las reglas que no deciden nada que se listan en el aviso.
const maxIdleRules = 20

// idleRules son las reglas que no deciden nada: porque no alcanzan ningún archivo o porque otra de más abajo las tapa. Sin la
// lista entera de archivos, o si no dio tiempo a mirarla, no se afirma nada.
func (s *Server) idleRules(ctx context.Context, p store.Project, tx uint64, f *codeowners.File) []string {
	if f.Cut || len(f.Rules) == 0 {
		return nil
	}
	snap, done, err := s.textSnapshot(ctx, p, tx)
	if err != nil {
		slog.WarnContext(ctx, "codeowners: no se pudo leer la lista de archivos", "proyecto", p.Slug, "error", err)
		return nil
	}
	defer done()
	paths := make([]string, len(snap.Files))
	for i, file := range snap.Files {
		paths[i] = file.Path
	}
	coverage := f.Cover(paths)
	if coverage.Partial {
		return nil
	}
	var out []string
	for _, r := range coverage.Dead {
		out = append(out, "línea "+strconv.Itoa(r.Line)+": «"+r.Pattern+"» no alcanza ningún archivo: corrige la ruta o borra la línea")
	}
	for _, x := range coverage.Shadowed {
		out = append(out, "línea "+strconv.Itoa(x.Rule.Line)+": «"+x.Rule.Pattern+"» nunca decide, la tapa la línea "+strconv.Itoa(x.By)+": ponla debajo")
	}
	if len(out) > maxIdleRules {
		out = append(out[:maxIdleRules], "y "+strconv.Itoa(len(out)-maxIdleRules)+" reglas más así: jh codeowners las da todas")
	}
	return out
}

// ownersIssues es lo que de CODEOWNERS no hará lo que se espera: líneas descartadas y responsables que no existen.
func (s *Server) ownersIssues(ctx context.Context, org store.Organization, p store.Project, tx uint64) []string {
	f := s.codeownersOf(ctx, p, tx)
	if f == nil {
		return nil
	}
	out := slices.Clone(f.Warnings)
	out = append(out, s.idleRules(ctx, p, tx, f)...)
	unknown, err := duenos.Unknowns(ctx, s.q, org, f)
	if err != nil {
		return out // lo de las cuentas es un añadido: lo descartado se dice igual
	}
	for _, u := range unknown {
		lines := make([]string, len(u.Lines))
		for i, n := range u.Lines {
			lines[i] = strconv.Itoa(n)
		}
		out = append(out, "@"+u.Owner+" no es ninguna cuenta ni equipo (línea "+strings.Join(lines, ", ")+")")
	}
	return out
}
