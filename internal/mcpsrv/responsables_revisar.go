package mcpsrv

// check_codeowners: si el CODEOWNERS hará lo que se espera. Es GET …/codeowners, con sus permisos.

import (
	"context"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type checkCodeownersInput struct {
	textInput
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Ref       uint64 `json:"ref,omitempty" jsonschema:"N del cambio @N; sin él, la punta"`
	restInput        // corte.go
}

func registerCheckCodeowners(srv *mcp.Server, s *session) {
	add(srv, "check_codeowners", "Revisar CODEOWNERS", "Lo que de CODEOWNERS no hará lo esperado (líneas inútiles, responsables inexistentes, reglas sin archivos, archivos sin responsable; comprobar si pueden leer pide project.settings). Úsala tras editarlo.", true, s.checkCodeowners)
}

func (s *session) checkCodeowners(ctx context.Context, in checkCodeownersInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/codeowners?coverage=true"
	if in.Ref > 0 {
		path += "&ref=" + strconv.FormatUint(in.Ref, 10)
	}
	var d struct {
		Tx         uint64       `json:"tx"`
		Codeowners bool         `json:"has_codeowners"`
		Unread     string       `json:"unread_reason"`
		Rules      int          `json:"rules"`
		Ignored    []string     `json:"ignored"`
		Unknown    []ownerLines `json:"unknown_owners"`
		NoAccess   []ownerLines `json:"no_access"`
		Coverage   *struct {
			Files    int      `json:"files"`
			Unowned  int      `json:"unowned_files"`
			Examples []string `json:"unowned_examples"`
			Dead     []struct {
				Line    int    `json:"line"`
				Pattern string `json:"pattern"`
			} `json:"dead_rules"`
			Shadowed []struct {
				Line    int    `json:"line"`
				Pattern string `json:"pattern"`
				By      int    `json:"by_line"`
			} `json:"shadowed_rules"`
			Partial bool `json:"partial"`
		} `json:"coverage"`
		NoCoverage string `json:"coverage_unavailable"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if !d.Codeowners {
		t.line("En @%d el proyecto no tiene CODEOWNERS.", d.Tx)
		return t.finish(), nil
	}
	t.line("CODEOWNERS en @%d: %d regla(s).", d.Tx, d.Rules)
	if d.Unread != "" {
		t.line("No se leyó entero, así que no se usa para decir quién responde.")
	}
	cov := d.Coverage
	clean := len(d.Ignored) == 0 && len(d.Unknown) == 0 && len(d.NoAccess) == 0 && d.Unread == "" &&
		(cov == nil || len(cov.Dead) == 0 && len(cov.Shadowed) == 0)
	if clean {
		t.line("Sin problemas en las reglas.")
	}
	t.open()
	for _, w := range d.Ignored {
		t.line("- %s", t.inline(w, 300))
	}
	for _, u := range d.Unknown {
		t.line("- @%s no es ninguna cuenta ni equipo (línea %s): corrige el nombre o quítalo", t.inline(u.Owner, 120), u.lines())
	}
	for _, u := range d.NoAccess {
		t.line("- @%s no puede leer el proyecto (línea %s): dale acceso o nombra a otro", t.inline(u.Owner, 120), u.lines())
	}
	if cov != nil {
		for _, r := range cov.Dead {
			t.line("- línea %d: «%s» no alcanza ningún archivo: corrige la ruta o quítala", r.Line, t.inline(r.Pattern, 200))
		}
		for _, r := range cov.Shadowed {
			t.line("- línea %d: «%s» no decide nada, la línea %d gana en todo lo que alcanza", r.Line, t.inline(r.Pattern, 200), r.By)
		}
		if cov.Unowned > 0 {
			t.line("%d de %d archivo(s) sin responsable, por ejemplo:", cov.Unowned, cov.Files)
			for _, p := range cov.Examples {
				t.line("- %s", t.path(p))
			}
		} else if !cov.Partial {
			t.line("Los %d archivos tienen responsable.", cov.Files)
		}
	}
	t.close()
	if cov != nil && cov.Partial {
		t.line("Hay demasiado para mirarlo todo: el reparto es de una parte.")
	}
	if d.NoCoverage != "" {
		t.line("Sin reparto de archivos: %s.", t.inline(d.NoCoverage, 200))
	}
	return t.finish(), nil
}

// ownerLines es un responsable y las líneas que lo nombran.
type ownerLines struct {
	Owner string `json:"owner"`
	Lines []int  `json:"lines"`
}

func (o ownerLines) lines() string {
	out := make([]string, len(o.Lines))
	for i, n := range o.Lines {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}
