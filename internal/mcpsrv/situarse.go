package mcpsrv

// Lo que get_project dice además de la ficha: el tronco, si ahora se puede entrar, qué hay que respetar y cuánto hay
// abierto. Son rutas de /api/v1 que ya existen; la parte que se niegue o falle se omite y se nombra al final.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"jighub/internal/authz"
)

// readPart pide una parte del proyecto; false si no se pudo, y queda apuntada.
type readPart func(what, path string, out any) bool

// guideFile dice si un archivo de la raíz explica cómo trabajar en el proyecto. La lista es cerrada: por eso su nombre puede
// ir fuera de las marcas de texto ajeno.
func guideFile(name string) bool {
	switch strings.ToLower(name) {
	case "claude.md", "agents.md", "readme", "readme.md", "readme.markdown", "readme.txt", "readme.rst", "readme.adoc", "readme.org",
		"contributing", "contributing.md", "contributing.txt", "contributing.rst", "codeowners", "jig.toml":
		return true
	}
	return false
}

// entryShown es cuántos motivos, congelaciones o sospechosos nombra get_project.
const entryShown = 10

// howMany cuenta lo abierto de una primera página; con más páginas es un mínimo.
func howMany(n int, more bool, one, many string) string {
	word := many
	if n == 1 && !more {
		word = one
	}
	if more {
		return fmt.Sprintf("al menos %d %s", n, word)
	}
	return fmt.Sprintf("%d %s", n, word)
}

// projectTrunk escribe la punta, el color del tronco y el incidente abierto.
func projectTrunk(t *text, read readPart) {
	var trunk struct {
		Tip        uint64  `json:"tip"`
		Green      *uint64 `json:"green"`
		Status     string  `json:"status"`
		Incident   bool    `json:"incident"`
		Unverified int     `json:"unverified"`
		Verifying  bool    `json:"verifying"`
		Agents     int     `json:"agents_working"`
	}
	if read("el estado del tronco", "/trunk", &trunk) && trunk.Tip > 0 {
		status := map[string]string{"green": "verde", "red": "rojo", "unverified": "sin verificar"}[trunk.Status]
		t.line("Tronco @%d %s (detalle: trunk_status). Último verde: %s. Sin verificar: %d. Agentes trabajando: %d.",
			trunk.Tip, status, at(trunk.Green), trunk.Unverified, trunk.Agents)
		if trunk.Verifying {
			t.line("Hay una corrida en marcha.")
		}
		if trunk.Incident {
			var v struct {
				Incident *struct {
					ID       int64    `json:"id"`
					Summary  string   `json:"summary"`
					Suspects []uint64 `json:"suspects"`
					Agent    string   `json:"responsible_agent"`
				} `json:"incident"`
			}
			if read("el detalle del incidente", "/verification", &v) && v.Incident != nil {
				i := v.Incident
				suspects, more := i.Suspects, ""
				if n := len(suspects) - entryShown; n > 0 {
					suspects, more = suspects[:entryShown], fmt.Sprintf(" y %d más", n)
				}
				t.line("Incidente #%d abierto (detalle: incidents, id=%d). Sospechosos: %s%s.", i.ID, i.ID, txs(suspects), more)
				t.open()
				t.line("Responsable: %s", orDash(t.inline(i.Agent, 80)))
				t.line("%s", t.inline(i.Summary, 200))
				t.close()
			} else {
				t.line("Hay un incidente abierto (mira incidents).")
			}
		}
	}
}

// projectEntry dice si quien pregunta puede entrar cambios ahora y por qué no. known es false si no se supo.
func projectEntry(t *text, read readPart) (canLand, known bool) {
	var land struct {
		CanLand bool `json:"can_land"`
		Reasons []struct {
			Reason string `json:"reason"`
		} `json:"reasons"`
		Until      *time.Time `json:"until"`
		TrunkRules []struct {
			Reason string `json:"reason"`
		} `json:"trunk_rules"`
		Freezes []struct {
			Trunk    string    `json:"trunk"`
			StartsAt time.Time `json:"starts_at"`
			EndsAt   time.Time `json:"ends_at"`
			Reason   string    `json:"reason"`
			Active   bool      `json:"active"`
		} `json:"freezes"`
	}
	known = read("si puedes entrar cambios", "/land-status", &land)
	if known {
		if land.CanLand {
			t.line("\nEntrar cambios ahora: sí.")
		} else {
			t.line("\nEntrar cambios ahora: no (leer sí).")
		}
		if total := len(land.Reasons) + len(land.TrunkRules); total > 0 {
			t.open()
			for _, r := range land.Reasons[:min(len(land.Reasons), entryShown)] {
				t.line("- %s", t.inline(r.Reason, 300))
			}
			for _, r := range land.TrunkRules[:min(len(land.TrunkRules), entryShown)] {
				t.line("- No en cualquier tronco: %s", t.inline(r.Reason, 300))
			}
			t.close()
			if n := total - min(len(land.Reasons), entryShown) - min(len(land.TrunkRules), entryShown); n > 0 {
				t.line("… y %d motivos más (can_land).", n)
			}
		}
		if !land.CanLand && land.Until != nil {
			t.line("Como pronto, a partir del %s.", land.Until.Format(time.RFC3339))
		}
		for _, f := range land.Freezes[:min(len(land.Freezes), entryShown)] {
			what, when := "todo el proyecto", "desde el "+f.StartsAt.UTC().Format(time.RFC3339)
			if f.Trunk != "" {
				what = "el tronco " + t.inline(f.Trunk, 80)
			}
			if f.Active {
				when = "rige ahora"
			}
			t.line("Congelación de %s: %s, hasta el %s. Motivo: %s", what, when, f.EndsAt.UTC().Format(time.RFC3339), t.inline(f.Reason, 300))
		}
		if n := len(land.Freezes) - entryShown; n > 0 {
			t.line("… y %d congelaciones más (list_freezes).", n)
		}
	}
	return land.CanLand, known
}

// projectRespect escribe las reglas, quién puede proponer y los marcadores protegidos.
func projectRespect(t *text, read readPart, can []string) {
	// El título sale con la primera línea: sin nada que decir, no hay sección.
	headed := false
	say := func(format string, args ...any) {
		if !headed {
			t.line("\nQué respetar:")
			headed = true
		}
		t.line(format, args...)
	}
	var rules struct {
		Effective struct {
			RequireReview bool `json:"require_review"`
			MaxTokenDays  *int `json:"max_token_days"`
		} `json:"effective"`
		Organization struct {
			MinApprovals int `json:"min_approvals"`
		} `json:"organization"`
	}
	if read("las reglas", "/rules", &rules) {
		if n := rules.Organization.MinApprovals; n > 0 {
			say("- La organización pide %d vistos buenos o más para unir una propuesta.", n)
		}
		if rules.Effective.RequireReview {
			say("- Revisión exigida por las reglas: al tronco principal solo entra una propuesta que une una persona que no puso nada en ella.")
		} else {
			say("- Las reglas no exigen revisión.")
		}
		if d := rules.Effective.MaxTokenDays; d != nil {
			say("- Aquí no sirve un token de más de %d días.", *d)
		}
	}
	// Los ajustes de revisión solo los lee quien puede cambiarlos: sin ese permiso no se piden.
	if slices.Contains(can, string(authz.ProjectSettings)) {
		var review reviewSettingsOut
		if read("los ajustes de revisión", "/proposals/settings", &review) {
			say("- %s", review.say())
		}
	}
	var contrib struct {
		ProposalsWho          string `json:"proposals_who"`
		RequiresAcceptedIssue bool   `json:"requires_accepted_issue"`
		Files                 []struct {
			Key string `json:"key"`
		} `json:"files"`
	}
	if read("cómo contribuir", "/contributing", &contrib) {
		issue := ""
		if contrib.RequiresAcceptedIssue {
			issue = "; una propuesta necesita un issue aceptado"
		}
		if contrib.ProposalsWho != "" {
			say("- Quién puede proponer: %s%s.", t.inline(contrib.ProposalsWho, 40), issue)
		}
		if len(contrib.Files) > 0 {
			keys := make([]string, len(contrib.Files))
			for i, f := range contrib.Files {
				keys[i] = f.Key
			}
			say("- Léelo con contributing antes de proponer; trae: %s.", t.inline(strings.Join(keys, ", "), 200))
		}
	}
	var markers struct {
		Patterns []string `json:"patterns"`
	}
	if read("los marcadores protegidos", "/protected-markers", &markers) && len(markers.Patterns) > 0 {
		say("- Marcadores protegidos (solo quien mantiene los crea, mueve o borra):")
		all := strings.Join(markers.Patterns, ", ")
		t.open()
		t.line("%s", t.inline(all, 600))
		t.close()
		if len([]rune(all)) > 600 {
			t.line("Cuáles de los marcadores lo están: list_markers.")
		}
	}
}

// projectOpen cuenta los issues, las propuestas y las preguntas sin responder.
func projectOpen(t *text, read readPart, issuesOff bool) {
	var open []string
	count := func(what, path, state, one, many string) {
		var pg page[struct {
			State string `json:"state"`
		}]
		if !read(what, path, &pg) {
			return
		}
		n := 0
		for _, x := range pg.Data {
			if state == "" || x.State == state {
				n++
			}
		}
		open = append(open, howMany(n, pg.Next != "", one, many))
	}
	if issuesOff {
		open = append(open, "issues apagados")
	} else {
		count("los issues", "/issues?limit=100", "", "issue", "issues")
	}
	count("las propuestas", "/proposals?limit=100", "", "propuesta", "propuestas")
	count("las preguntas", "/questions?limit=100", "waiting", "pregunta sin responder", "preguntas sin responder")
	if len(open) > 0 {
		t.line("\nAbiertos: %s.", strings.Join(open, ", "))
	}
}
