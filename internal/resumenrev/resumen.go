// Package resumenrev resume un cambio para quien lo revisa (docs/diseno/RESUMEN-DE-REVISION.md): por archivo, la operación y
// sus líneas, las definiciones añadidas, quitadas, movidas, con otra firma o cambiadas por dentro, y las señales de riesgo.
// Es una función de lo que se le da: no usa red ni base de datos (leer de jig y de la propuesta es cargar/).
package resumenrev

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"jighub/internal/codeowners"
	"jighub/internal/ocultos"
	"jighub/internal/symbols"
	"jighub/internal/usos"
)

const (
	MaxRows        = 300 // archivos que salen con su fila
	maxDefsPerFile = 40
	maxDefs        = 300 // en toda la respuesta: un agente la lee entera
)

// Señales de riesgo de un archivo, de más a menos urgente: así salen en Risks.
const (
	RiskZone        = "zone"         // en una zona protegida: espera a una persona
	RiskPolicy      = "policy"       // cambia jig.toml o CODEOWNERS: quién prueba, quién aprueba, quién revisa
	RiskNoTests     = "no_tests"     // código cambiado sin tocar ninguna prueba de su paquete o módulo
	RiskTestRemoved = "test_removed" // una prueba borrada, o definiciones quitadas de un archivo de pruebas
	RiskHidden      = "hidden_chars" // caracteres invisibles o de control que antes no estaban
	RiskBinary      = "binary"
	RiskLockfile    = "lockfile"
	RiskGenerated   = "generated"
	RiskUnread      = "not_analyzed" // no se miró por dentro (not_analyzed dice por qué)
)

// Risks son todas las señales, en orden de urgencia.
var Risks = []string{RiskZone, RiskPolicy, RiskNoTests, RiskTestRemoved, RiskHidden, RiskBinary, RiskLockfile, RiskGenerated, RiskUnread}

// Qué le pasó a una definición: las palabras del JSON, las mismas de search/impact más "added".
const (
	DefRemoved   = "removed"
	DefMoved     = "moved"
	DefSignature = "signature"
	DefChanged   = "changed"
	DefAdded     = "added"
)

var defWhats = map[string]string{usos.TouchRemoved: DefRemoved, usos.TouchMoved: DefMoved, usos.TouchSignature: DefSignature,
	usos.TouchBody: DefChanged, usos.TouchAdded: DefAdded}

var defRank = map[string]int{DefRemoved: 0, DefMoved: 1, DefSignature: 2, DefChanged: 3, DefAdded: 4}

// File es un archivo de un cambio tal como se pudo leer. Old y New son nil si no estaba antes, no queda después o no se leyó; si
// no se leyó, Unread dice por qué y no se compara ninguna de las dos versiones.
type File struct {
	Path, OldPath, Op string // Op es el de jig: add, modify, delete o rename
	Added, Removed    int
	Binary            bool
	Old, New          []byte
	Unread            string
	// Mixed: entre Old y New hay además cambios que no son de quien propone (comparar dos versiones de una propuesta).
	Mixed bool
	// Uncounted: el contenido cambió pero sus líneas no se contaron (Added y Removed van a 0). Cuenta como cambiado.
	Uncounted bool
}

// Facts es lo que se sabe del proyecto. Owners nil: no hay CODEOWNERS o no se leyó entero.
type Facts struct {
	Owners *codeowners.File
	Zones  map[string][]string // ruta → zonas protegidas que retienen un cambio en ella
}

// ReviewDigest es el resumen. De qué es (change, from y to, o proposal; entre troncos o proyectos, también de dónde es cada
// punto) lo pone quien lo pide.
type ReviewDigest struct {
	Change   uint64 `json:"change,omitempty"`
	From     uint64 `json:"from,omitempty"`
	To       uint64 `json:"to,omitempty"`
	Proposal int    `json:"proposal,omitempty"`
	Version  int    `json:"version,omitempty"`
	// Since: es el resumen de lo que cambió de esta versión de la propuesta a Version, no de la propuesta entera.
	Since  int    `json:"since,omitempty"`
	BaseTx uint64 `json:"base_tx,omitempty"`
	// FromTrunk y ToTrunk van al comparar dos troncos (los dos, con `principal`) o dos proyectos (solo el que no es principal).
	FromTrunk string `json:"from_trunk,omitempty"`
	ToTrunk   string `json:"to_trunk,omitempty"`
	// Project y With van al comparar dos proyectos: lo que tiene Project (en `to`) respecto de With (en `from`).
	Project string `json:"project,omitempty"`
	With    string `json:"with,omitempty"`
	// Truncated dice qué le falta a una comparación de proyectos.
	Truncated []string `json:"truncated,omitempty"`

	FilesTotal int            `json:"files_total"`
	Added      int            `json:"added"`
	Removed    int            `json:"removed"`
	Risks      map[string]int `json:"risks"` // señal → cuántos archivos la llevan
	Files      []DigestFile   `json:"files"`
	// OmittedFiles son los que no tienen fila; sus líneas sí están en los totales.
	OmittedFiles  int    `json:"omitted_files,omitempty"`
	ZonesUnknown  string `json:"zones_unknown,omitempty"`
	OwnersUnknown string `json:"owners_unknown,omitempty"`
}

// DigestFile es un archivo del resumen.
type DigestFile struct {
	Path      string   `json:"path"`
	OldPath   string   `json:"old_path,omitempty"`
	Op        string   `json:"op"`
	Added     int      `json:"added"`
	Removed   int      `json:"removed"`
	Test      bool     `json:"test,omitempty"`
	Generated bool     `json:"generated,omitempty"`
	Binary    bool     `json:"binary,omitempty"`
	Risks     []string `json:"risks"`
	// Definitions: lo quitado y movido delante, lo añadido al final. MoreDefinitions, las que no caben.
	Definitions     []DigestDef   `json:"definitions"`
	MoreDefinitions int           `json:"more_definitions,omitempty"`
	Zones           []string      `json:"zones,omitempty"`
	Owners          []string      `json:"owners,omitempty"` // de CODEOWNERS, como están escritos
	Hidden          *DigestHidden `json:"hidden_chars,omitempty"`
	NotAnalyzed     string        `json:"not_analyzed,omitempty"`
	// Mixed, con since: el tronco también cambió el archivo entre las dos versiones; sus líneas y definiciones pueden traer
	// cambios que no son de quien propone.
	Mixed bool `json:"mixed,omitempty"`
}

// DigestDef es una definición tocada. Line es la de la versión de después (en MovedTo, si lo hay) y OldLine la de antes.
type DigestDef struct {
	What    string `json:"what"`
	Name    string `json:"name"`
	Scope   string `json:"scope,omitempty"`
	Kind    string `json:"kind"`
	Public  bool   `json:"public,omitempty"`
	Line    int    `json:"line,omitempty"`
	OldLine int    `json:"old_line,omitempty"`
	Sig     string `json:"sig,omitempty"` // la de antes; en una añadida, la suya
	NewSig  string `json:"new_sig,omitempty"`
	MovedTo string `json:"moved_to,omitempty"`
}

// DigestHidden son los caracteres ocultos que trae el archivo.
type DigestHidden struct {
	Count int   `json:"count"` // todos los del archivo
	Lines []int `json:"lines"` // líneas con alguno que no estaban así antes
}

func (f File) changed() bool { return f.Uncounted || f.Added+f.Removed > 0 }

// Build resume los archivos de un cambio, en el orden en que vienen.
func Build(files []File, facts Facts) ReviewDigest {
	out := ReviewDigest{FilesTotal: len(files), Risks: map[string]int{}, Files: []DigestFile{}}
	// Las pruebas que toca el cambio, también las que no salen con fila.
	var tests []string
	for _, f := range files {
		out.Added += f.Added
		out.Removed += f.Removed
		if f.Op != "delete" && (f.changed() || f.Op == "add") && IsTest(f.Path) {
			tests = append(tests, f.Path)
		}
	}
	if len(files) > MaxRows {
		out.OmittedFiles = len(files) - MaxRows
		files = files[:MaxRows]
	}
	defs := definitions(files)
	left := maxDefs
	for _, f := range files {
		j := DigestFile{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Test: IsTest(f.Path),
			Binary: f.Binary || nul(f.New) || f.New == nil && nul(f.Old), Risks: []string{}, Definitions: []DigestDef{}, NotAnalyzed: f.Unread, Mixed: f.Mixed}
		risk := map[string]bool{}
		lock := Lockfile(f.Path)
		named := Generated(f.Path)
		j.Generated = named || generatedHeader(f.New) || f.New == nil && generatedHeader(f.Old)

		list := defs[f.Path]
		if n := min(len(list), maxDefsPerFile, left); n < len(list) {
			j.MoreDefinitions, list = len(list)-n, list[:n]
		}
		left -= len(list)
		j.Definitions = append(j.Definitions, list...)

		j.Zones = union(facts.Zones[f.Path], facts.Zones[f.OldPath])
		if facts.Owners != nil {
			if rule, found := facts.Owners.Match(f.Path); found {
				j.Owners = rule.Owners
			}
		}
		risk[RiskZone] = len(j.Zones) > 0
		risk[RiskPolicy] = policy(f.Path) || policy(f.OldPath)
		risk[RiskBinary] = j.Binary
		risk[RiskLockfile] = lock
		risk[RiskGenerated] = j.Generated && !lock
		risk[RiskUnread] = f.Unread != ""
		was := cmp.Or(f.OldPath, f.Path)
		if IsTest(was) {
			risk[RiskTestRemoved] = f.Op == "delete" || slices.ContainsFunc(defs[f.Path], func(d DigestDef) bool { return d.What == DefRemoved })
		}
		// Un marcador «generado» escrito en el archivo no libra de la señal: lo puede escribir cualquiera. El nombre sí.
		if f.Op != "delete" && f.changed() && !j.Test && !named && !j.Binary && needsTests(f.Path) &&
			!inlineTests(f) && !slices.ContainsFunc(tests, func(t string) bool { return covers(t, f.Path) }) {
			risk[RiskNoTests] = true
		}
		if !j.Binary && f.Unread == "" {
			j.Hidden = hidden(f.Old, f.New)
			risk[RiskHidden] = j.Hidden != nil
		}
		for _, r := range Risks {
			if risk[r] {
				j.Risks = append(j.Risks, r)
				out.Risks[r]++
			}
		}
		out.Files = append(out.Files, j)
	}
	return out
}

// definitions compara de una vez los archivos leídos, para reconocer lo que pasa de uno a otro, y reparte por ruta de después.
func definitions(files []File) map[string][]DigestDef {
	var edited []usos.Edited
	for _, f := range files {
		if f.Unread != "" || f.Binary || Generated(f.Path) || symbols.LangOf(f.Path) == "" || f.Old == nil && f.New == nil {
			continue
		}
		edited = append(edited, usos.Edited{Path: f.Path, Old: f.Old, New: f.New})
	}
	touched, added := usos.AllDefs(edited)
	out := map[string][]DigestDef{}
	for _, t := range append(touched, added...) {
		d := DigestDef{What: defWhats[t.What], Name: t.Name, Scope: t.Scope, Kind: t.Kind, Public: t.Public, Line: t.NewLine,
			OldLine: t.Line, Sig: t.Sig, NewSig: t.NewSig, MovedTo: t.MovedTo}
		out[t.Path] = append(out[t.Path], d)
	}
	for _, list := range out {
		slices.SortStableFunc(list, func(a, b DigestDef) int {
			return cmp.Or(cmp.Compare(defRank[a.What], defRank[b.What]), cmp.Compare(cmp.Or(a.Line, a.OldLine), cmp.Or(b.Line, b.OldLine)))
		})
	}
	return out
}

// hidden son los caracteres ocultos de after en líneas que no estaban igual en before; nil si no trae ninguna nueva. Solo mira
// las primeras líneas que nombra ocultos.Find.
func hidden(before, after []byte) *DigestHidden {
	found := ocultos.Find(after)
	if found.Chars == 0 {
		return nil
	}
	had := map[string]bool{}
	if len(before) > 0 {
		for _, l := range strings.Split(string(before), "\n") {
			had[strings.TrimSuffix(l, "\r")] = true
		}
	}
	lines := strings.Split(string(after), "\n")
	out := &DigestHidden{Count: found.Chars}
	for _, n := range found.Lines {
		if n >= 1 && n <= len(lines) && !had[strings.TrimSuffix(lines[n-1], "\r")] {
			out.Lines = append(out.Lines, n)
		}
	}
	// Con más líneas de las que se nombran y todas las nombradas viejas, la cuenta dice si llegaron más.
	if len(out.Lines) == 0 && !(found.More && found.Chars > ocultos.Find(before).Chars) {
		return nil
	}
	if out.Lines == nil {
		out.Lines = []int{}
	}
	return out
}

func nul(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 }

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}
