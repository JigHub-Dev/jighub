// Package revisarconfig dice qué de los archivos de configuración que jighub lee de un proyecto no va a funcionar como espera
// quien los escribió, y qué hacer: `.jighub/`, `.editorconfig` y CODEOWNERS. No ejecuta nada ni mira cuentas; jig.toml lo lee
// jig (lo añade quien llama).
package revisarconfig

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/blame"
	"jighub/internal/codeowners"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/lenguajes"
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
			r.Add(p, 0, "jighub solo lee el CODEOWNERS de la raíz: muévelo a CODEOWNERS")
			continue
		}
		if strings.HasPrefix(low, ".github/issue_template/") && !ownTemplates {
			r.Add(p, 0, "jighub no lee .github/ISSUE_TEMPLATE: cópiala a .jighub/ISSUE_TEMPLATE/")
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
					r.Add(p, 0, "jighub no lee esta carpeta: se llama .jighub/"+to)
				} else {
					r.Add(p, 0, "jighub no lee esta carpeta; en .jighub/ solo lee ISSUE_TEMPLATE/, DISCUSSION_TEMPLATE/ y PROPUESTA_TEMPLATE/")
				}
			case strings.Contains(name, "/"):
				r.Add(p, 0, "jighub no mira dentro de subcarpetas: sube el archivo un nivel")
			case dir == "issue_template" && (!strings.HasPrefix(p, ".jighub/ISSUE_TEMPLATE/")):
				r.Add(p, 0, "la carpeta tiene que llamarse exactamente .jighub/ISSUE_TEMPLATE/, con esas mayúsculas")
			}
			continue
		}
		switch {
		case rest == "readme.md" || slices.Contains(knownFiles, rest):
			if rest == "autoria-ignorar" && p != blame.IgnoreFile {
				r.Add(p, 0, "tiene que llamarse exactamente "+blame.IgnoreFile)
			}
		case rest == "codeowners":
			r.Add(p, 0, "jighub solo lee el CODEOWNERS de la raíz: muévelo a CODEOWNERS")
		case misnamed[rest] != "":
			r.Add(p, 0, "jighub no lee este archivo: se llama .jighub/"+misnamed[rest])
		default:
			r.Add(p, 0, "jighub no lee «"+orig+"»; los que lee en .jighub/ son: "+strings.Join(knownFiles, ", "))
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
			r.Add(t.Path, 0, "no hay ninguna categoría «"+t.Category+"»: llama al archivo como una de estas: "+strings.Join(in.Categories, ", "))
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
			r.Add(p, 0, "las plantillas de propuesta son archivos .md: cámbiale la extensión")
			continue
		case slug == community.NoProposalTemplate || slug == community.DefaultProposalTemplate:
			r.Add(p, 0, "«"+slug+"» es un nombre reservado: llama al archivo de otra forma")
			continue
		case len(slug) > 80:
			r.Add(p, 0, "el nombre pasa de 80 caracteres: acórtalo")
			continue
		}
		if count++; count > community.MaxProposalTemplates {
			r.Add(p, 0, fmt.Sprintf("se leen como mucho %d plantillas: junta o borra algunas", community.MaxProposalTemplates))
			return
		}
		if _, ok := text(p, community.MaxProposalTemplateBytes); !ok {
			r.Add(p, 0, fmt.Sprintf("no se puede leer: tiene que ser texto de %d KiB como mucho", community.MaxProposalTemplateBytes>>10))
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
		r.Add(p, 0, fmt.Sprintf("no se puede leer: tiene que ser texto de %d KiB como mucho", blame.MaxIgnoreBytes>>10))
		return
	}
	bad, count := 0, 0
	for i, line := range strings.Split(body, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		problem := ""
		n, err := strconv.ParseUint(strings.TrimPrefix(f[0], "@"), 10, 64)
		switch {
		case err != nil || n == 0:
			problem = "no empieza por un @N: escribe el número del cambio, o pon # delante si es un comentario"
		case in.Tip > 0 && n > in.Tip:
			problem = fmt.Sprintf("@%d todavía no existe (la punta es @%d): revisa el número", n, in.Tip)
		default:
			count++
		}
		if problem != "" && bad < maxPerFile {
			bad++
			r.Add(p, i+1, problem)
		}
	}
	if count > blame.MaxIgnored {
		r.Add(p, 0, fmt.Sprintf("hay %d cambios y solo valen los %d últimos del archivo", count, blame.MaxIgnored))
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
			r.Add(p, 0, fmt.Sprintf("el editor no lo lee: tiene que ser texto de %d KiB como mucho", maxEditorconfig>>10))
			continue
		}
		editorconfig(r, p, body)
	}
}

// editorconfig revisa las líneas: la forma y, en las claves de sangría, que el valor sea de los que el editor entiende.
func editorconfig(r *ConfigReport, path, body string) {
	sections, bad := 0, 0
	add := func(line int, message string) {
		if bad < maxPerFile {
			bad++
			r.Add(path, line, message)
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
				add(n, "a la sección le falta el ] del final")
			case len(l)-2 > maxSectionGlob:
				add(n, fmt.Sprintf("el patrón pasa de %d caracteres y no se usa: acórtalo", maxSectionGlob))
			}
			if sections++; sections == maxSections+1 {
				add(n, fmt.Sprintf("se leen como mucho %d secciones", maxSections))
			}
			continue
		}
		key, value, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(key) == "" {
			add(n, "no es «clave = valor», una sección [patrón] ni un comentario")
			continue
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.ToLower(strings.TrimSpace(value))
		if value == "unset" {
			continue
		}
		switch key {
		case "indent_style":
			if value != "tab" && value != "space" {
				add(n, "indent_style es tab o space")
			}
		case "indent_size":
			if value != "tab" && !width(value) {
				add(n, "indent_size es un número del 1 al 8, o tab")
			}
		case "tab_width":
			if !width(value) {
				add(n, "tab_width es un número del 1 al 8")
			}
		case "end_of_line":
			if value != "lf" && value != "crlf" && value != "cr" {
				add(n, "end_of_line es lf, crlf o cr")
			}
		case "insert_final_newline", "trim_trailing_whitespace":
			if value != "true" && value != "false" {
				add(n, key+" es true o false")
			}
		case "root":
			if sections > 0 {
				add(n, "root solo vale antes de la primera sección: súbelo")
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
			r.Add(p, 0, "tiene que llamarse exactamente CODEOWNERS")
		}
		return
	}
	r.Saw(p)
	body, ok := text(p, maxOwnersBytes)
	if !ok {
		r.Add(p, 0, fmt.Sprintf("no se usa: tiene que ser texto de %d KiB como mucho", maxOwnersBytes>>10))
		return
	}
	file := codeowners.Parse(body)
	for _, w := range file.Warnings {
		line := 0
		if head, rest, cut := strings.Cut(w, ": "); cut {
			if n, err := strconv.Atoi(strings.TrimPrefix(head, "línea ")); err == nil {
				line, w = n, rest
			}
		}
		r.Add(p, line, w)
	}
	if file.Cut {
		r.Add(p, 0, "no se usa para decir quién responde porque no se leyó entero: "+file.CutWhy)
	}
}
