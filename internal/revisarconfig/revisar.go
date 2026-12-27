// Package revisarconfig dice qué de los archivos de configuración que jighub lee de un proyecto no va a funcionar como espera
// quien los escribió, y qué hacer: `.jighub/`, `.editorconfig` y CODEOWNERS. No ejecuta nada ni mira cuentas; jig.toml lo lee
// jig (lo añade quien llama).
package revisarconfig

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/blame"
	"jighub/internal/codeowners"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/lenguajes"
	"jighub/internal/textos"
)

const (
	// maxProblems es cuántos problemas se dan: el árbol lo escribe cualquiera.
	maxProblems = 200
	// maxEditorconfigs es cuántos .editorconfig se leen.
	maxEditorconfigs = 20
	// lo que el editor de la web lee de un .editorconfig (web/src/islands/editorconfig.js)
	maxEditorconfig = 32 << 10
	maxSections     = 100
	maxSectionGlob  = 200
	maxOwnersBytes  = 256 << 10
	// cuántas líneas malas se citan de un mismo archivo
	maxPerFile = 20
)

// ConfigProblem es algo que no hará lo que se espera. Message dice qué pasa y qué hacer; Line es 0 si es del archivo entero.
type ConfigProblem struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
	// said es Message en el idioma de quien lo lee (MessageIn); nil si no hay traducción.
	said func(context.Context) string
}

// MessageIn es Message en el idioma de ctx.
func (p ConfigProblem) MessageIn(ctx context.Context) string {
	if p.said == nil {
		return p.Message
	}
	return p.said(ctx)
}

// ConfigReport es lo que se miró y lo que hay que arreglar. Truncated: hay más problemas de los que se dan.
type ConfigReport struct {
	Checked   []string        `json:"checked"`
	Problems  []ConfigProblem `json:"problems"`
	Truncated bool            `json:"truncated,omitempty"`
}

// Add apunta un problema, hasta maxProblems.
func (r *ConfigReport) Add(path string, line int, message string) {
	if len(r.Problems) >= maxProblems {
		r.Truncated = true
		return
	}
	r.Problems = append(r.Problems, ConfigProblem{Path: path, Line: line, Message: message})
}

// say es Add de un aviso que la web dice en el idioma de quien mira; Message queda en español, que es lo que lee la API.
func (r *ConfigReport) say(path string, line int, said func(context.Context) string) {
	n := len(r.Problems)
	r.Add(path, line, said(idioma.Con(context.Background(), "es")))
	if len(r.Problems) > n {
		r.Problems[n].said = said
	}
}

// Saw apunta un archivo mirado, sin repetir.
func (r *ConfigReport) Saw(path string) {
	if !slices.Contains(r.Checked, path) && len(r.Checked) < maxProblems {
		r.Checked = append(r.Checked, path)
	}
}

// Input es lo que se sabe del proyecto en un @N.
type Input struct {
	// Paths son todos los archivos del árbol.
	Paths []string
	// Read devuelve el contenido entero; false si no se puede o pasa de max.
	Read func(path string, max int) ([]byte, bool)
	// Tip es el último @N que existe.
	Tip uint64
	// Categories son las categorías de discusiones; nil si no se miran.
	Categories []string
}

// Check revisa la configuración. Lo devuelto va por archivo y línea.
func Check(in Input) ConfigReport {
	r := ConfigReport{Checked: []string{}, Problems: []ConfigProblem{}}
	paths := slices.Clone(in.Paths)
	sort.Strings(paths)
	root := map[string]string{} // en minúsculas, como lo busca jighub
	for _, p := range paths {
		root[strings.ToLower(p)] = p
	}
	text := func(path string, max int) (string, bool) {
		b, ok := in.Read(path, max)
		if !ok || !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
			return "", false
		}
		return string(b), true
	}
	checkPlaces(&r, paths, root)
	checkIssueTemplates(&r, in, paths)
	checkDiscussionTemplates(&r, in, root, text)
	checkProposalTemplates(&r, root, text)
	checkIgnore(&r, in, root, text)
	checkEditorconfigs(&r, paths, text)
	checkOwners(&r, root, text)
	checkAttributes(&r, root, text)
	sort.SliceStable(r.Problems, func(i, j int) bool {
		a, b := r.Problems[i], r.Problems[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	sort.Strings(r.Checked)
	return r
}

// Lo que jighub lee dentro de .jighub/.
var (
	knownFiles = []string{"autoria-ignorar", "bienvenida.md", "code_of_conduct.md", "contributing.md", "politica-de-agentes.md", "propuesta.md", "security.md", "support.md"}
	// otros nombres que se prueban y no se leen
	misnamed = map[string]string{
		"bienvenida": "bienvenida.md", "welcome.md": "bienvenida.md", "autoria-ignorar.txt": "autoria-ignorar", ".git-blame-ignore-revs": "autoria-ignorar",
		"pull_request_template.md": "propuesta.md", "agents.md": "politica-de-agentes.md", "codigo-de-conducta.md": "code_of_conduct.md",
		"seguridad.md": "security.md", "soporte.md": "support.md", "contribuir.md": "contributing.md",
		"issue_templates/": "ISSUE_TEMPLATE/", "discussion_templates/": "DISCUSSION_TEMPLATE/", "propuesta_templates/": "PROPUESTA_TEMPLATE/",
		"pull_request_template/": "PROPUESTA_TEMPLATE/", "plantillas/": "ISSUE_TEMPLATE/",
	}
)

// checkPlaces mira que lo de configuración esté donde jighub lo busca y con su nombre.
func checkPlaces(r *ConfigReport, paths []string, root map[string]string) {
	hasOwn := func(prefix string) bool {
		for low := range root {
			if strings.HasPrefix(low, prefix) {
				return true
			}
		}
		return false
	}
	_, ownersAtRoot := root["codeowners"]
	ownTemplates := hasOwn(".jighub/issue_template/")
	for _, p := range paths {
		low := strings.ToLower(p)
		if (low == ".github/codeowners" || low == "docs/codeowners") && !ownersAtRoot {
			r.say(p, 0, textos.RevisionTroncoCfgOwnersRaiz.T)
			continue
		}
		if strings.HasPrefix(low, ".github/issue_template/") && !ownTemplates {
			r.say(p, 0, textos.RevisionTroncoCfgPlantillasGitHub.T)
			continue
		}
		rest, in := strings.CutPrefix(low, ".jighub/")
		if !in {
			continue
		}
		orig := p[len(".jighub/"):]
		if dir, name, sub := strings.Cut(rest, "/"); sub {
			switch {
			case dir != "issue_template" && dir != "discussion_template" && dir != "propuesta_template":
				if to, found := misnamed[dir+"/"]; found {
					r.say(p, 0, func(ctx context.Context) string { return textos.RevisionTroncoCfgCarpetaSeLlama.T(ctx, to) })
				} else {
					r.say(p, 0, textos.RevisionTroncoCfgCarpetaNoSeLee.T)
				}
			case strings.Contains(name, "/"):
				r.say(p, 0, textos.RevisionTroncoCfgSubcarpeta.T)
			case dir == "issue_template" && (!strings.HasPrefix(p, ".jighub/ISSUE_TEMPLATE/")):
				r.say(p, 0, textos.RevisionTroncoCfgCarpetaMayusculas.T)
			}
			continue
		}
		switch {
		case rest == "readme.md" || slices.Contains(knownFiles, rest):
			if rest == "autoria-ignorar" && p != blame.IgnoreFile {
				r.say(p, 0, func(ctx context.Context) string { return textos.RevisionTroncoCfgNombreExacto.T(ctx, blame.IgnoreFile) })
			}
		case rest == "codeowners":
			r.say(p, 0, textos.RevisionTroncoCfgOwnersRaiz.T)
		case misnamed[rest] != "":
			r.say(p, 0, func(ctx context.Context) string { return textos.RevisionTroncoCfgArchivoSeLlama.T(ctx, misnamed[rest]) })
		default:
			r.say(p, 0, func(ctx context.Context) string {
				return textos.RevisionTroncoCfgArchivoNoSeLee.T(ctx, orig, strings.Join(knownFiles, ", "))
			})
		}
	}
}

func checkIssueTemplates(r *ConfigReport, in Input, paths []string) {
	const dir = ".jighub/ISSUE_TEMPLATE/"
	var here []string
	for _, p := range paths {
		if name, ok := strings.CutPrefix(p, dir); ok && !strings.Contains(name, "/") {
			here = append(here, p)
			r.Saw(p)
		}
	}
	for _, w := range issues.CheckTemplates(here, func(p string) ([]byte, bool) { return in.Read(p, issues.MaxTemplateFile) }) {
		for _, problem := range w.Problems {
			r.Add(w.Source, 0, problem)
		}
	}
}

func checkDiscussionTemplates(r *ConfigReport, in Input, root map[string]string, text func(string, int) (string, bool)) {
	for low, p := range root {
		if strings.HasPrefix(low, community.DiscussionTemplateDir) {
			r.Saw(p)
		}
	}
	list, warnings := community.DiscussionTemplates(root, func(p string) (string, bool) { return text(p, issues.MaxTemplateFile) })
	for _, w := range warnings {
		for _, problem := range w.Problems {
			r.Add(w.Source, 0, problem)
		}
	}
	if in.Categories == nil {
		return
	}
	for _, t := range list {
		if !slices.Contains(in.Categories, t.Category) {
			r.say(t.Path, 0, func(ctx context.Context) string {
				return textos.RevisionTroncoCfgSinCategoria.T(ctx, t.Category, strings.Join(in.Categories, ", "))
			})
		}
	}
}

func checkProposalTemplates(r *ConfigReport, root map[string]string, text func(string, int) (string, bool)) {
	count := 0
	var lows []string
	for low := range root {
		lows = append(lows, low)
	}
	sort.Strings(lows)
	for _, low := range lows {
		p := root[low]
		name, in := strings.CutPrefix(low, community.ProposalTemplateDirs[0])
		if !in || strings.Contains(name, "/") || strings.HasPrefix(name, ".") {
			continue
		}
		r.Saw(p)
		slug, isMD := strings.CutSuffix(name, ".md")
		switch {
		case !isMD:
			r.say(p, 0, textos.RevisionTroncoCfgPlantillaNoMd.T)
			continue
		case slug == community.NoProposalTemplate || slug == community.DefaultProposalTemplate:
			r.say(p, 0, func(ctx context.Context) string { return textos.RevisionTroncoCfgPlantillaReservada.T(ctx, slug) })
			continue
		case len(slug) > 80:
			r.say(p, 0, textos.RevisionTroncoCfgNombreLargo.T)
			continue
		}
		if count++; count > community.MaxProposalTemplates {
			r.say(p, 0, func(ctx context.Context) string {
				return textos.RevisionTroncoCfgDemasiadasPlantillas.T(ctx, community.MaxProposalTemplates)
			})
			return
		}
		if _, ok := text(p, community.MaxProposalTemplateBytes); !ok {
			r.say(p, 0, func(ctx context.Context) string {
				return textos.RevisionTroncoCfgNoSeLee.T(ctx, community.MaxProposalTemplateBytes>>10)
			})
		}
	}
}

func checkIgnore(r *ConfigReport, in Input, root map[string]string, text func(string, int) (string, bool)) {
	p, found := root[strings.ToLower(blame.IgnoreFile)]
	if !found || p != blame.IgnoreFile {
		return
	}
	r.Saw(p)
	body, ok := text(p, blame.MaxIgnoreBytes)
	if !ok {
		r.say(p, 0, func(ctx context.Context) string {
			return textos.RevisionTroncoCfgNoSeLee.T(ctx, blame.MaxIgnoreBytes>>10)
		})
		return
	}
	bad, count := 0, 0
	for i, line := range strings.Split(body, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		var problem func(context.Context) string
		n, err := strconv.ParseUint(strings.TrimPrefix(f[0], "@"), 10, 64)
		switch {
		case err != nil || n == 0:
			problem = textos.RevisionTroncoCfgSinNumero.T
		case in.Tip > 0 && n > in.Tip:
			problem = func(ctx context.Context) string { return textos.RevisionTroncoCfgNumeroFuturo.T(ctx, n, in.Tip) }
		default:
			count++
		}
		if problem != nil && bad < maxPerFile {
			bad++
			r.say(p, i+1, problem)
		}
	}
	if count > blame.MaxIgnored {
		r.say(p, 0, func(ctx context.Context) string {
			return textos.RevisionTroncoCfgDemasiadosCambios.T(ctx, count, blame.MaxIgnored)
		})
	}
}

func checkEditorconfigs(r *ConfigReport, paths []string, text func(string, int) (string, bool)) {
	seen := 0
	for _, p := range paths {
		if p != ".editorconfig" && !strings.HasSuffix(p, "/.editorconfig") {
			continue
		}
		if seen++; seen > maxEditorconfigs {
			return
		}
		r.Saw(p)
		body, ok := text(p, maxEditorconfig)
		if !ok {
			r.say(p, 0, func(ctx context.Context) string {
				return textos.RevisionTroncoCfgEditorNoLee.T(ctx, maxEditorconfig>>10)
			})
			continue
		}
		editorconfig(r, p, body)
	}
}

// editorconfig revisa las líneas: la forma y, en las claves de sangría, que el valor sea de los que el editor entiende.
func editorconfig(r *ConfigReport, path, body string) {
	sections, bad := 0, 0
	add := func(line int, said func(context.Context) string) {
		if bad < maxPerFile {
			bad++
			r.say(path, line, said)
		}
	}
	width := func(v string) bool { n, err := strconv.Atoi(v); return err == nil && n >= 1 && n <= 8 }
	for i, raw := range strings.Split(body, "\n") {
		n, l := i+1, strings.TrimSpace(raw)
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if l[0] == '[' {
			switch {
			case !strings.HasSuffix(l, "]"):
				add(n, textos.RevisionTroncoCfgSeccionSinCierre.T)
			case len(l)-2 > maxSectionGlob:
				add(n, func(ctx context.Context) string { return textos.RevisionTroncoCfgPatronLargo.T(ctx, maxSectionGlob) })
			}
			if sections++; sections == maxSections+1 {
				add(n, func(ctx context.Context) string {
					return textos.RevisionTroncoCfgDemasiadasSecciones.T(ctx, maxSections)
				})
			}
			continue
		}
		key, value, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(key) == "" {
			add(n, textos.RevisionTroncoCfgLineaRara.T)
			continue
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.ToLower(strings.TrimSpace(value))
		if value == "unset" {
			continue
		}
		switch key {
		case "indent_style":
			if value != "tab" && value != "space" {
				add(n, textos.RevisionTroncoCfgIndentStyle.T)
			}
		case "indent_size":
			if value != "tab" && !width(value) {
				add(n, textos.RevisionTroncoCfgIndentSize.T)
			}
		case "tab_width":
			if !width(value) {
				add(n, textos.RevisionTroncoCfgTabWidth.T)
			}
		case "end_of_line":
			if value != "lf" && value != "crlf" && value != "cr" {
				add(n, textos.RevisionTroncoCfgEndOfLine.T)
			}
		case "insert_final_newline", "trim_trailing_whitespace":
			if value != "true" && value != "false" {
				add(n, func(ctx context.Context) string { return textos.RevisionTroncoCfgTrueFalse.T(ctx, key) })
			}
		case "root":
			if sections > 0 {
				add(n, textos.RevisionTroncoCfgRoot.T)
			}
		}
	}
}

// checkAttributes mira las reglas de linguist del .gitattributes de la raíz (lo de git no lo lee jighub).
func checkAttributes(r *ConfigReport, root map[string]string, text func(string, int) (string, bool)) {
	p, found := root[lenguajes.ArchivoAtributos]
	if !found || p != lenguajes.ArchivoAtributos {
		return
	}
	body, ok := text(p, lenguajes.MaxAtributos)
	if !ok {
		return // no es texto o pasa de lo que se lee: es de git y no se opina
	}
	r.Saw(p)
	for _, a := range lenguajes.LeerAtributos([]byte(body)).Avisos {
		r.Add(p, a.Linea, a.Mensaje)
	}
}

func checkOwners(r *ConfigReport, root map[string]string, text func(string, int) (string, bool)) {
	p, found := root["codeowners"]
	if !found || p != "CODEOWNERS" {
		if found {
			r.say(p, 0, func(ctx context.Context) string { return textos.RevisionTroncoCfgNombreExacto.T(ctx, "CODEOWNERS") })
		}
		return
	}
	r.Saw(p)
	body, ok := text(p, maxOwnersBytes)
	if !ok {
		r.say(p, 0, func(ctx context.Context) string {
			return textos.RevisionTroncoCfgOwnersNoSeUsa.T(ctx, maxOwnersBytes>>10)
		})
		return
	}
	file := codeowners.Parse(body)
	for _, w := range file.Warnings {
		line := 0
		if head, rest, cut := strings.Cut(w, ": "); cut {
			if n, err := strconv.Atoi(strings.TrimPrefix(head, "línea ") /* idioma: no (así llega de codeowners) */); err == nil {
				line, w = n, rest
			}
		}
		r.Add(p, line, w)
	}
	if file.Cut {
		r.say(p, 0, func(ctx context.Context) string { return textos.RevisionTroncoCfgOwnersCortado.T(ctx, file.CutWhy) })
	}
}
