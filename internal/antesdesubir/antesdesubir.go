// Package antesdesubir dice qué hay que mirar antes de poner un tramo del tronco en un sitio: las migraciones que trae, los
// ajustes nuevos, lo que cambia de cómo se levanta y los cambios marcados como incompatibles. Mira nombres de archivo y, de las
// migraciones SQL y los ejemplos de variables, su texto. No demuestra que no haya nada más.
package antesdesubir

import (
	"context"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/migcheck"
	"jighub/internal/releases"
	"jighub/internal/textos"
)

// Jig es lo que se lee del tronco (*jigd.Client).
type Jig interface {
	DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Topes: cuántos archivos se nombran de cada clase, cuántos se abren y cuánto texto de cada uno.
const (
	maxListed = 50
	maxRead   = 20
	maxSize   = 256 << 10
)

// Migration es una migración que llega, cambia o desaparece en el tramo.
type Migration struct {
	Path   string `json:"path"`
	Change string `json:"change"` // nueva | cambiada | borrada
	// Warnings es lo que la versión puesta puede no soportar (solo de las nuevas en SQL).
	Warnings []string `json:"warnings,omitempty"`
}

// Setting es un archivo de ejemplo de configuración que cambia. De los de variables se nombran las que entran y salen, nunca sus
// valores.
type Setting struct {
	Path    string   `json:"path"`
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// Breaking es un cambio marcado como incompatible.
type Breaking struct {
	Tx     uint64 `json:"tx"`
	Trunk  string `json:"trunk,omitempty"`
	Motive string `json:"motive"`
}

// Notes es lo que conviene mirar antes de subir.
type Notes struct {
	Migrations []Migration `json:"migrations"`
	Settings   []Setting   `json:"settings"`
	// RunFiles son los archivos que dicen cómo se levanta: Dockerfile, compose, valores de Helm…
	RunFiles []string   `json:"run_files"`
	Breaking []Breaking `json:"breaking"`
	// Partial: no se pudo mirar todo, así que puede faltar algo.
	Partial bool `json:"partial,omitempty"`
	// Text es lo mismo en Markdown, para quien solo lo enseña (`jh`, MCP).
	Text string `json:"text,omitempty"`
}

// Empty dice que no se vio nada de lo que se mira.
func (n Notes) Empty() bool {
	return len(n.Migrations) == 0 && len(n.Settings) == 0 && len(n.RunFiles) == 0 && len(n.Breaking) == 0
}

// Unknown es Notes cuando no se puede mirar.
func Unknown() Notes {
	return Notes{Migrations: []Migration{}, Settings: []Setting{}, RunFiles: []string{}, Breaking: []Breaking{}, Partial: true}
}

// Look mira (from, to] del tronco que lleve ctx. tasks son los cambios que salen, de donde sale lo incompatible. Desde @0 todo es
// nuevo y no se dice nada de los archivos.
func Look(ctx context.Context, jig Jig, project string, from, to uint64, tasks []releases.TaskGroup) Notes {
	out := Unknown()
	out.Partial = false
	for _, g := range tasks {
		for _, it := range g.Items {
			if len(out.Breaking) < maxListed && !it.Reverted && releases.Incompatible(it.Labels, it.Motive) {
				out.Breaking = append(out.Breaking, Breaking{Tx: it.Tx, Trunk: it.Trunk, Motive: mensaje.Titulo(it.Motive)})
			}
		}
	}
	if from == 0 || to <= from {
		return out
	}
	if jig == nil {
		out.Partial = true
		return out
	}
	d, err := jig.DiffRange(ctx, project, from, to, "", true)
	if err != nil {
		slog.WarnContext(ctx, "antes de subir: no se pudo leer qué archivos cambian", "proyecto", project, "error", err)
		out.Partial = true
		return out
	}
	files := slices.Clone(d.Files)
	// En orden de nombre, que es el de aplicar las migraciones: lo que crea una no lo conoce la versión puesta.
	slices.SortFunc(files, func(a, b jigd.FileDiff) int { return strings.Compare(a.Path, b.Path) })
	check := migcheck.Suelto()
	read := 0
	text := func(tx uint64, file string) (string, bool) {
		if read >= maxRead*3 {
			out.Partial = true
			return "", false
		}
		read++
		b, _, err := jig.ReadFile(ctx, project, tx, file, maxSize)
		if err != nil {
			out.Partial = true
			return "", false
		}
		return string(b), true
	}
	for _, f := range files {
		if ignored(f.Path) {
			continue
		}
		switch {
		case isMigration(f.Path):
			if len(out.Migrations) >= maxListed {
				out.Partial = true
				continue
			}
			m := Migration{Path: f.Path, Change: "cambiada"}
			switch {
			case f.Op == "add":
				m.Change = "nueva"
			case f.Op == "delete":
				m.Change = "borrada"
			}
			if m.Change == "nueva" && strings.HasSuffix(strings.ToLower(f.Path), ".sql") {
				if src, ok := text(to, f.Path); ok {
					for _, h := range check.Peligros(f.Path, src) {
						if !slices.Contains(m.Warnings, h.Detalle) && len(m.Warnings) < 8 {
							m.Warnings = append(m.Warnings, h.Detalle)
						}
					}
				}
			}
			out.Migrations = append(out.Migrations, m)
		case isEnvExample(f.Path):
			if len(out.Settings) >= maxRead {
				out.Partial = true
				continue
			}
			var before, after string
			okBefore, okAfter := true, true
			if f.Op != "add" {
				was := f.Path
				if f.OldPath != "" {
					was = f.OldPath
				}
				before, okBefore = text(from, was)
			}
			if f.Op != "delete" {
				after, okAfter = text(to, f.Path)
			}
			if !okBefore || !okAfter {
				out.Settings = append(out.Settings, Setting{Path: f.Path})
				continue
			}
			added, removed := diffNames(envNames(before), envNames(after))
			if len(added) > 0 || len(removed) > 0 {
				out.Settings = append(out.Settings, Setting{Path: f.Path, Added: added, Removed: removed})
			}
		case isConfigExample(f.Path):
			if len(out.Settings) >= maxRead {
				out.Partial = true
				continue
			}
			out.Settings = append(out.Settings, Setting{Path: f.Path})
		case isRunFile(f.Path):
			if len(out.RunFiles) < maxListed {
				out.RunFiles = append(out.RunFiles, f.Path)
			}
		}
	}
	return out
}

// ignored es lo que no se despliega: pruebas y dependencias copiadas.
func ignored(p string) bool {
	dirs := strings.Split(strings.ToLower(p), "/")
	base := dirs[len(dirs)-1]
	for _, d := range dirs[:len(dirs)-1] {
		if d == "testdata" || d == "node_modules" || d == "vendor" || d == "test" || d == "tests" || d == "fixtures" {
			return true
		}
	}
	return strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.")
}

func isMigration(p string) bool {
	parts := strings.Split(strings.ToLower(p), "/")
	base, dirs := parts[len(parts)-1], parts[:len(parts)-1]
	switch path.Ext(base) {
	case ".sql", ".py", ".rb", ".js", ".ts", ".php", ".exs", ".go", ".xml", ".yaml", ".yml":
	default:
		return false
	}
	if base == "__init__.py" || strings.HasSuffix(base, ".down.sql") {
		return false
	}
	for i, d := range dirs {
		if d == "migrations" || i > 0 && (d == "migrate" && dirs[i-1] == "db" || d == "versions" && dirs[i-1] == "alembic") {
			return true
		}
	}
	return false
}

func isEnvExample(p string) bool {
	base := strings.ToLower(path.Base(p))
	for _, end := range []string{"env.example", "env.sample", "env.template", "env.dist"} {
		if base == end || strings.HasSuffix(base, "."+end) {
			return true
		}
	}
	return false
}

func isConfigExample(p string) bool {
	base := strings.ToLower(path.Base(p))
	ext := func(name string) bool {
		switch path.Ext(name) {
		case ".toml", ".yaml", ".yml", ".json", ".ini", ".conf", ".properties":
			return true
		}
		return false
	}
	for _, mark := range []string{".example", ".sample"} {
		if rest, found := strings.CutSuffix(base, mark); found && ext(rest) {
			return true
		}
		if strings.Contains(base, mark+".") && ext(base) {
			return true
		}
	}
	return false
}

func isRunFile(p string) bool {
	low := strings.ToLower(p)
	base := path.Base(low)
	yaml := strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")
	switch {
	case base == "dockerfile" || base == "procfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasSuffix(base, ".dockerfile"):
		return true
	case yaml && (strings.HasPrefix(base, "docker-compose") || strings.HasPrefix(base, "compose.")):
		return true
	}
	return base == "values.yaml" && (strings.Contains(low, "helm/") || strings.Contains(low, "chart"))
}

// envLineRE admite también la variable comentada, que es como se escribe una opcional.
var envLineRE = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:#[ \t]*([A-Z][A-Z0-9_]+)|([A-Za-z_][A-Za-z0-9_]*))[ \t]*=`)

// envNames son los nombres de las variables; los valores no se guardan.
func envNames(src string) map[string]bool {
	out := map[string]bool{}
	for _, m := range envLineRE.FindAllStringSubmatch(src, -1) {
		out[m[1]+m[2]] = true
	}
	return out
}

func diffNames(before, after map[string]bool) (added, removed []string) {
	for name := range after {
		if !before[name] {
			added = append(added, name)
		}
	}
	for name := range before {
		if !after[name] {
			removed = append(removed, name)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	return added[:min(len(added), maxListed)], removed[:min(len(removed), maxListed)]
}

// Markdown es lo mismo para pegarlo debajo del texto de la subida; vacío si no hay nada que decir. back: se va a un @N anterior.
func (n Notes) Markdown(back bool) string {
	if n.Empty() && !n.Partial {
		return ""
	}
	var b strings.Builder
	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if back {
		b.WriteString("\n### Antes de volver atrás\n\nPoner el código anterior no deshace las migraciones ya aplicadas.\n") // idioma: no (Markdown lo recibe la API)
	} else {
		b.WriteString("\n### Antes de subir\n") // idioma: no (Markdown lo recibe la API)
	}
	if len(n.Migrations) > 0 {
		b.WriteString("\nMigraciones:\n") // idioma: no (Markdown lo recibe la API)
		for _, m := range n.Migrations {
			b.WriteString("- " + line(m.Path) + " (" + m.Change + ")\n")
			for _, w := range m.Warnings {
				b.WriteString("  - " + line(w) + "\n")
			}
		}
	}
	if len(n.Settings) > 0 {
		b.WriteString("\nAjustes:\n") // idioma: no (Markdown lo recibe la API)
		for _, s := range n.Settings {
			b.WriteString("- " + line(s.Path) + ": " + s.Said() + "\n")
		}
	}
	if len(n.RunFiles) > 0 {
		b.WriteString("\nCambia cómo se levanta:\n") // idioma: no (Markdown lo recibe la API)
		for _, f := range n.RunFiles {
			b.WriteString("- " + line(f) + "\n")
		}
	}
	if len(n.Breaking) > 0 {
		b.WriteString("\nMarcado como incompatible:\n") // idioma: no (Markdown lo recibe la API)
		for _, c := range n.Breaking {
			b.WriteString("- " + line(c.Trunk) + "@" + strconv.FormatUint(c.Tx, 10) + " " + line(c.Motive) + "\n")
		}
	}
	if n.Partial {
		b.WriteString("\nNo se pudo mirar todo: puede faltar algo.\n") // idioma: no (Markdown lo recibe la API)
	}
	return b.String()
}

// Said es lo que le pasa a un archivo de ajustes, en una frase, en español: es lo que reciben los programas.
func (s Setting) Said() string { return s.SaidIn(textos.EntregaAES()) }

// SaidIn es Said en el idioma de ctx.
func (s Setting) SaidIn(ctx context.Context) string {
	var said []string
	if len(s.Added) > 0 {
		said = append(said, textos.EntregaAClavesNuevas.T(ctx, strings.Join(s.Added, ", ")))
	}
	if len(s.Removed) > 0 {
		said = append(said, textos.EntregaAClavesQuitadas.T(ctx, strings.Join(s.Removed, ", ")))
	}
	if len(said) == 0 {
		return textos.EntregaAAjusteCambia.T(ctx)
	}
	return strings.Join(said, "; ")
}
