package proposals

// Etiquetas automáticas por ruta: el proyecto dice «patrón = etiqueta» (una por línea, con la sintaxis de rutas de CODEOWNERS)
// y al abrir una propuesta o subirle una versión se le ponen las de las rutas que toca. Aquí valen todas las reglas que
// alcancen, no solo la última. Solo pone, nunca quita, y cada etiqueta una vez por propuesta: si alguien la quita, no vuelve.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/codeowners"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Topes de las reglas de un proyecto.
const (
	maxLabelRules     = 50
	maxLabelRulesText = 4000
)

// ErrAgentPathRules: un agente intentó cambiar una regla por ruta.
var ErrAgentPathRules = errors.New("las reglas por ruta de las propuestas las cambia una persona que mantenga el proyecto: un agente puede leerlas. No se cambió nada")

type labelRule struct {
	Line    int
	Pattern string
	Label   string
	match   func(string) bool
}

var badLabelRules = campoerr.Dato{Field: "label_rules", Expected: "una regla «patrón = etiqueta» por línea, con etiquetas del proyecto", Max: maxLabelRulesText}

// parseLabelRules lee las reglas; el error dice la línea que no se entiende. Las vacías y las que empiezan por «#» no cuentan.
func parseLabelRules(text string) ([]labelRule, error) {
	if len(text) > maxLabelRulesText {
		return nil, badField(badLabelRules, "Las reglas de etiquetas admiten hasta %d caracteres. No se cambió nada.", maxLabelRulesText)
	}
	var out []labelRule
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		bad := func(why string) error {
			return badField(badLabelRules, "Regla de etiquetas, línea %s: %s. No se cambió nada.", strconv.Itoa(i+1), why)
		}
		pattern, label, found := strings.Cut(line, "=")
		pattern, label = strings.TrimSpace(pattern), strings.TrimSpace(label)
		if !found || pattern == "" || label == "" {
			return nil, bad("se escribe «patrón = etiqueta»")
		}
		match, ok := codeowners.Pattern(pattern)
		if !ok || strings.ContainsAny(pattern, " \t") {
			return nil, bad("el patrón no se puede leer")
		}
		if len(out) == maxLabelRules {
			return nil, bad("son demasiadas reglas, el máximo es " + strconv.Itoa(maxLabelRules))
		}
		out = append(out, labelRule{Line: i + 1, Pattern: pattern, Label: label, match: match})
	}
	return out, nil
}

// findLabel es la etiqueta que se llama name, hoy o antes de renombrarla.
func findLabel(all []labels.Label, name string) (labels.Label, bool) {
	for _, l := range all {
		if strings.EqualFold(l.Name, name) {
			return l, true
		}
	}
	for _, l := range all {
		if slices.ContainsFunc(l.Formerly, func(old string) bool { return strings.EqualFold(old, name) }) {
			return l, true
		}
	}
	return labels.Label{}, false
}

// LabelRules es el texto de las reglas de etiquetas del proyecto ("" si no hay).
func (s *Service) LabelRules(ctx context.Context, p store.Project) (string, error) {
	r, err := s.q.GetProposalSettings(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return r.LabelRules, err
}

// SetLabelRules guarda las reglas. Solo una persona que mantenga el proyecto, y solo con etiquetas que existan.
func (s *Service) SetLabelRules(ctx context.Context, p store.Project, u store.User, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	before, err := s.LabelRules(ctx, p)
	if err != nil || before == text {
		return err
	}
	if actorFor(ctx, u).Kind == "agent" {
		return ErrAgentPathRules
	}
	if err := s.still(ctx, u.ID, authz.ProjectSettings, authz.ProjectRes(p)); err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return fail("El proyecto está archivado: es de solo lectura. No se cambió nada.")
	}
	rules, err := parseLabelRules(text)
	if err != nil {
		return err
	}
	if len(rules) > 0 {
		if s.labels == nil {
			return badField(badLabelRules, "Este proyecto no tiene etiquetas. No se cambió nada.")
		}
		all, err := s.labels.Effective(ctx, s.cp(ctx, p))
		if err != nil {
			return err
		}
		for _, r := range rules {
			if _, ok := findLabel(all, r.Label); !ok {
				return badField(badLabelRules, "Regla de etiquetas, línea %d: no hay ninguna etiqueta «%s». Créala antes. No se cambió nada.", r.Line, r.Label)
			}
		}
	}
	return s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		if err := q.SetProposalLabelRules(tx, store.SetProposalLabelRulesParams{ProjectID: p.ID, LabelRules: text}); err != nil {
			return err
		}
		ev := audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRulesChanged, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
			Detail: map[string]any{"antes": map[string]any{"etiquetas_por_ruta": before}, "después": map[string]any{"etiquetas_por_ruta": text}}}.By(actorFor(ctx, u))
		return audit.Write(tx, q, ev)
	})
}

// applyPathLabels pone las etiquetas de las rutas que toca la propuesta. Es un añadido: si falla, la propuesta queda igual y
// se anota.
func (s *Service) applyPathLabels(ctx context.Context, p store.Project, number int) {
	if err := s.labelByPath(ctx, p, number); err != nil {
		slog.Warn("propuestas: no se pusieron las etiquetas por ruta", "proyecto", p.ID, "número", number, "error", err)
	}
}

func (s *Service) labelByPath(ctx context.Context, p store.Project, number int) error {
	if s.labels == nil {
		return nil
	}
	text, err := s.LabelRules(ctx, p)
	if err != nil || text == "" {
		return err
	}
	rules, err := parseLabelRules(text)
	if err != nil {
		return err
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil || pr.State != StateOpen {
		return err
	}
	files, err := s.Files(ctx, pr, pr.Rev)
	if err != nil {
		return err
	}
	cp := s.cp(ctx, p)
	all, err := s.labels.Effective(ctx, cp)
	if err != nil {
		return err
	}
	done := map[uuid.UUID]bool{}
	for _, r := range rules {
		l, ok := findLabel(all, r.Label)
		if !ok || done[l.ID] || !slices.ContainsFunc(files, func(c Change) bool { return r.match(c.Path) || c.OldPath != "" && r.match(c.OldPath) }) {
			continue
		}
		done[l.ID] = true
		n, err := s.q.InsertProposalAutoLabel(ctx, store.InsertProposalAutoLabelParams{ProjectID: p.ID, Number: int32(number), LabelID: l.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if _, err := s.labels.ApplyMissing(ctx, Subject(cp, number), l.ID, systemActor); err != nil {
			// Sin etiqueta puesta no queda apuntada: la siguiente versión lo vuelve a intentar.
			return errors.Join(err, s.q.DeleteProposalAutoLabel(context.WithoutCancel(ctx),
				store.DeleteProposalAutoLabelParams{ProjectID: p.ID, Number: int32(number), LabelID: l.ID}))
		}
	}
	return nil
}
