package proposals

// Aplicar una sugerencia (bloque ```suggestion de un comentario por línea). En una propuesta sube una versión nueva; sobre un
// cambio del tronco lo entra como un @N nuevo (un `land` con el archivo, sobre la punta). En los dos casos la línea comentada, o el
// rango entero, tiene que seguir igual y seguido: si cambió, la sugerencia caducó y no se entra nada.
//
// Se pueden aplicar varias de una vez (hasta MaxSuggestions, docs/diseno/SUGERENCIAS-JUNTAS.md): una sola versión o un solo @N,
// por la misma puerta. O entran todas o no entra ninguna.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/blame"
	"jighub/internal/filtro"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// Suggestion es un cambio sugerido con lo que hace falta para aplicarlo.
type Suggestion struct {
	ID       uuid.UUID // del comentario
	Path     string
	At       uint64 // dónde se comentó: la versión de la propuesta o el @N del cambio
	Start    int    // primera línea de un rango, en el lado nuevo en At; 0, solo Line
	Line     int    // línea del lado nuevo en At, o la última del rango
	Original string // texto de esas líneas cuando se comentó, unidas con "\n"
	Lines    []string
	By       string   // handle de quien sugirió
	Editors  []string // quienes editaron el texto de la sugerencia: tampoco la aprueban
}

// MaxSuggestions es cuántas sugerencias se aplican de una vez.
const MaxSuggestions = 30

// AppliedChange es el resultado de aplicar una sugerencia sobre el tronco: entró (Tx) o espera una aprobación de zona.
type AppliedChange struct {
	Tx       uint64
	Approval string
}

// LockSuggestions serializa las peticiones de aplicar sugerencias de una conversación (`kind` y `key` de su sujeto): quien la
// llama lee los hilos y aplica con el cerrojo puesto, así un doble envío no las aplica dos veces. Es uno por conversación y no
// por comentario porque aplicar varias no puede esperar varios cerrojos de turno a la vez (internal/candado). Devuelve cómo
// soltarlo.
func (s *Service) LockSuggestions(project uuid.UUID, kind, key string) func() {
	mu := s.lockFor(uuid.NewSHA1(project, []byte("sugerencias:"+kind+":"+key)))
	mu.Lock()
	return mu.Unlock
}

// first es la primera línea que reemplaza la sugerencia.
func (sg Suggestion) first() int {
	if sg.Start > 0 && sg.Start < sg.Line {
		return sg.Start
	}
	return sg.Line
}

// where es «ruta:12» o «ruta:10-14».
func (sg Suggestion) where() string {
	if sg.first() < sg.Line {
		return fmt.Sprintf("%s:%d-%d", sg.Path, sg.first(), sg.Line)
	}
	return fmt.Sprintf("%s:%d", sg.Path, sg.Line)
}

func changedLine(sg Suggestion) error {
	if sg.first() < sg.Line {
		return diTexto3(textos.RevisionTroncoSugerenciaRangoCaducado, sg.first(), sg.Line, sg.Path)
	}
	return diTexto2(textos.RevisionTroncoSugerenciaLineaCaducada, sg.Line, sg.Path)
}

func tooCostly(sg Suggestion) error {
	return diTexto1(textos.RevisionTroncoSugerenciaDemasiadoCostosa, sg.Path)
}

// replaceLine cambia, en cur, las líneas que en old eran la `sg.Line` o el rango que acaba en ella. Se siguen aunque se hayan
// movido, pero solo si siguen ahí sin tocar y seguidas: con el mismo texto y, si ese texto se repite, junto a alguna de sus
// vecinas. Nunca escribe sobre líneas que no sean esas. Conserva los saltos de línea.
func replaceLine(ctx context.Context, old, cur []byte, sg Suggestion) ([]byte, error) {
	return replaceLines(ctx, cur, [][]byte{old}, []Suggestion{sg})
}

// splitLines parte en líneas, cada una con su salto.
func splitLines(b []byte) []string {
	out := strings.SplitAfter(string(b), "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func lineText(l string) string { return strings.TrimRight(l, "\r\n") }

// replaceLines aplica a un archivo varias sugerencias; olds[i] es el archivo tal como lo veía sgs[i]. Todas se buscan en cur
// antes de cambiar nada: si una caducó, o dos cambian las mismas líneas, no sale nada.
func replaceLines(ctx context.Context, cur []byte, olds [][]byte, sgs []Suggestion) ([]byte, error) {
	if bytes.Count(cur, []byte("\n")) > udiff.MaxLines {
		return nil, tooCostly(sgs[0])
	}
	b := splitLines(cur)
	type piece struct {
		at, n int
		text  string
		sg    Suggestion
	}
	pieces := make([]piece, 0, len(sgs))
	for i, sg := range sgs {
		j, n, err := locate(ctx, olds[i], b, sg)
		if err != nil {
			return nil, err
		}
		repl := replacement(b, j, n, cur, sg)
		if repl == strings.Join(b[j:j+n], "") {
			if n > 1 {
				return nil, diTexto3(textos.RevisionTroncoSugerenciaRangoIgual, sg.first(), sg.Line, sg.Path)
			}
			return nil, diTexto2(textos.RevisionTroncoSugerenciaLineaIgual, sg.Line, sg.Path)
		}
		pieces = append(pieces, piece{j, n, repl, sg})
	}
	slices.SortStableFunc(pieces, func(x, y piece) int { return cmp.Compare(x.at, y.at) })
	var out strings.Builder
	next := 0
	for i, pc := range pieces {
		if pc.at < next {
			return nil, diTexto3(textos.RevisionTroncoSugerenciasSeCruzan, pc.sg.Path, pieces[i-1].sg.where(), pc.sg.where())
		}
		out.WriteString(strings.Join(b[next:pc.at], ""))
		out.WriteString(pc.text)
		next = pc.at + pc.n
		if out.Len() > CurrentLimits().FileBytes {
			break
		}
	}
	out.WriteString(strings.Join(b[next:], ""))
	if most := CurrentLimits().FileBytes; out.Len() > most {
		return nil, diTexto2(textos.RevisionTroncoSugerenciaArchivoGrande, sgs[0].Path, most>>10)
	}
	return []byte(out.String()), nil
}

// locate dice dónde están hoy, en las líneas b, las que en old eran la `sg.Line` o el rango que acaba en ella: desde j, n líneas.
func locate(ctx context.Context, old []byte, b []string, sg Suggestion) (int, int, error) {
	if bytes.Count(old, []byte("\n")) > udiff.MaxLines {
		return 0, 0, tooCostly(sg)
	}
	a := splitLines(old)
	want := strings.Split(sg.Original, "\n")
	at, n := sg.first()-1, sg.Line-sg.first()+1
	if at < 0 || at+n > len(a) || len(want) != n {
		return 0, 0, changedLine(sg)
	}
	for k, w := range want {
		if lineText(a[at+k]) != strings.TrimRight(w, "\r") {
			return 0, 0, changedLine(sg)
		}
	}
	ids := map[string]int32{}
	toIDs := func(ls []string) []int32 {
		out := make([]int32, len(ls))
		for i, l := range ls {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	release, ok := tope.Compare.Acquire(ctx)
	if !ok {
		return 0, 0, diTexto(textos.RevisionPropuestasDemasiadasComparaciones)
	}
	defer release()
	mctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	match, err := blame.Match(mctx, toIDs(a), toIDs(b))
	if err != nil {
		return 0, 0, tooCostly(sg)
	}
	j, copies := -1, 0
	for k, i := range match {
		if i == at {
			j = k
		}
	}
	for k := 0; k+n <= len(b); k++ {
		same := 0
		for same < n && lineText(b[k+same]) == lineText(a[at+same]) {
			same++
		}
		if same == n {
			copies++
		}
	}
	if j < 0 || j+n > len(b) {
		return 0, 0, changedLine(sg)
	}
	for k := range n { // el rango entero, seguido: ni una línea cambiada, quitada o metida en medio
		if match[j+k] != at+k {
			return 0, 0, changedLine(sg)
		}
	}
	last, jlast := at+n-1, j+n-1
	before := (at == 0 && j == 0) || (at > 0 && j > 0 && match[j-1] == at-1)
	after := (last == len(a)-1 && jlast == len(b)-1) || (last < len(a)-1 && jlast < len(b)-1 && match[jlast+1] == last+1)
	if copies > 1 && !before && !after {
		return 0, 0, changedLine(sg)
	}
	return j, n, nil
}

// replacement es el texto que pone sg en lugar de las n líneas de b desde j, con los saltos del archivo.
func replacement(b []string, j, n int, cur []byte, sg Suggestion) string {
	last := b[j+n-1]
	end := last[len(lineText(last)):] // el salto de la última línea que se reemplaza
	sep := end
	if sep == "" {
		sep = "\n"
		if strings.Contains(string(cur), "\r\n") {
			sep = "\r\n"
		}
	}
	var repl strings.Builder
	for i, l := range sg.Lines {
		repl.WriteString(strings.TrimRight(l, "\r"))
		if i < len(sg.Lines)-1 {
			repl.WriteString(sep)
		} else {
			repl.WriteString(end)
		}
	}
	return repl.String()
}

// fileAtRev es un archivo tal como lo dejaba la versión rev de la propuesta.
func (s *Service) fileAtRev(ctx context.Context, p store.Project, pr Proposal, rev int, path string) ([]byte, error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(rev)})
	if err != nil {
		return nil, diTexto1(textos.RevisionTroncoSugerenciaSinVersion, rev)
	}
	rows, err := s.q.ListProposalChangesFull(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range rows {
		if c.Path == path {
			if c.PurgedBytes != nil {
				return nil, purgedContent(path)
			}
			return c.NewContent, nil
		}
	}
	b, _, _, err := s.readBase(ctx, p.JigdProject, uint64(r.BaseTx), path)
	return b, err
}

// byPath agrupa las sugerencias por archivo, en el orden en que aparece cada uno.
func byPath(sgs []Suggestion) (paths []string, of map[string][]Suggestion, err error) {
	switch {
	case len(sgs) == 0:
		return nil, nil, diTexto(textos.RevisionTroncoSugerenciaNinguna)
	case len(sgs) > MaxSuggestions:
		return nil, nil, diTexto1(textos.RevisionTroncoSugerenciasDemasiadas, MaxSuggestions)
	}
	of = map[string][]Suggestion{}
	for _, sg := range sgs {
		if err := udiff.ValidPath(sg.Path); err != nil {
			return nil, nil, passOn(err)
		}
		if of[sg.Path] == nil {
			paths = append(paths, sg.Path)
		}
		of[sg.Path] = append(of[sg.Path], sg)
	}
	return paths, of, nil
}

// suggesters son quienes sugirieron, sin repetir; contributorsOf, además, quienes editaron alguna.
func suggesters(sgs []Suggestion) []string {
	var out []string
	for _, sg := range sgs {
		if !slices.Contains(out, sg.By) {
			out = append(out, sg.By)
		}
	}
	return out
}

func contributorsOf(sgs []Suggestion) []string {
	out := suggesters(sgs)
	for _, sg := range sgs {
		for _, e := range sg.Editors {
			if !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
	}
	return out
}

// wherePaths nombra lo que tocan varias sugerencias: el archivo, o cuántos son.
func wherePaths(paths []string) string {
	if len(paths) == 1 {
		return paths[0]
	}
	return fmt.Sprintf("%d archivos", len(paths)) // idioma: no (va en la nota y el motivo que quedan en la historia)
}

// ApplySuggestion sube una versión nueva de la propuesta con las sugerencias aplicadas sobre la versión version, la que se
// miraba. Quién puede hacerlo lo decide la capa web. La versión nueva es otra para todo lo demás: lo que se pidió o miró de la
// anterior (unirla, unirla cuando pase) no la cubre, y quien aplica queda entre quienes pusieron algo.
func (s *Service) ApplySuggestion(ctx context.Context, p store.Project, u store.User, number, version int, sgs ...Suggestion) (Proposal, error) {
	if err := s.TakesNew(ctx, p); err != nil {
		return Proposal{}, err
	}
	paths, of, err := byPath(sgs)
	if err != nil {
		return Proposal{}, err
	}
	why, err := whyOf(ctx)
	if err != nil {
		return Proposal{}, err
	}
	ctx, release, err := tryReserve(ctx, len(paths)*unknownInput) // quien llama puede tener puesto el cerrojo de la conversación
	if err != nil {
		return Proposal{}, err
	}
	defer release()
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	if pr.State != StateOpen {
		return Proposal{}, decir(func(ctx context.Context) string {
			return textos.RevisionTroncoSugerenciaPropuestaNoAbierta.T(ctx, number, StateText(pr.State).T(ctx))
		})
	}
	if pr.Rev != version {
		return Proposal{}, s.versionChanged(ctx, pr, version)
	}
	who, err := s.countRevision(ctx, p, u, pr) // antes de leer de jig
	if err != nil {
		return Proposal{}, err
	}
	full, err := s.changesFull(ctx, pr)
	if err != nil {
		return Proposal{}, err
	}
	if ctx, err = s.overBase(ctx, p, pr, pr.BaseTx); err != nil { // lo que no toca ella se lee con lo de abajo (cadena.go)
		return Proposal{}, err
	}
	type file struct {
		cur         []byte
		exec, found bool
	}
	touched := map[string]*file{}
	var files []FileInput
	for _, c := range full {
		if of[c.Path] != nil {
			if c.Op == "delete" {
				return Proposal{}, changedLine(of[c.Path][0])
			}
			touched[c.Path] = &file{c.content, c.Executable, true}
		} else {
			files = append(files, FileInput{Path: c.Path, Content: c.content, Delete: c.Op == "delete", Executable: c.Executable, SetMode: c.ModeOnly()})
		}
		if c.Op == "rename" && c.OldPath != "" {
			files = append(files, FileInput{Path: c.OldPath, Delete: true})
		}
	}
	total := 0
	var edits []SecretEdit
	for _, path := range paths {
		group := of[path]
		f := touched[path]
		if f == nil {
			f = &file{}
			if f.cur, f.exec, f.found, err = s.readBase(ctx, p.JigdProject, pr.BaseTx, path); err != nil {
				return Proposal{}, err
			} else if !f.found {
				return Proposal{}, changedLine(group[0])
			}
		}
		seen := map[uint64][]byte{}
		olds := make([][]byte, len(group))
		for i, sg := range group {
			old, ok := seen[sg.At]
			if !ok {
				if old, err = s.fileAtRev(ctx, p, pr, int(sg.At), path); err != nil {
					return Proposal{}, err
				}
				seen[sg.At] = old
			}
			olds[i] = old
		}
		next, err := replaceLines(ctx, f.cur, olds, group)
		if err != nil {
			return Proposal{}, err
		}
		if total += len(next); total > CurrentLimits().Total {
			return Proposal{}, diTexto(textos.RevisionTroncoSugerenciasMuchosArchivos)
		}
		files = append(files, FileInput{Path: path, Content: next, Executable: f.exec})
		edits = append(edits, SecretEdit{Path: path, Old: f.cur, New: next})
	}
	if err := brakeSecrets(ctx, reglaclaves.For(ctx, s.jig, p.JigdProject), edits); err != nil {
		return Proposal{}, err
	}
	note := fmt.Sprintf("Sugerencia de @%s en %s", sgs[0].By, sgs[0].where()) // idioma: no (nota de la versión, se guarda)
	if len(sgs) > 1 {
		note = fmt.Sprintf("%d sugerencias de @%s en %s", len(sgs), strings.Join(suggesters(sgs), ", @"), wherePaths(paths)) // idioma: no (nota de la versión, se guarda)
	}
	if why != "" { // detrás: approvals.SuggestedBy lee el principio
		note += ": " + why
	}
	return s.AddRevision(ctx, p, u, number, Input{
		BaseTx: pr.BaseTx, Files: files, expectRev: pr.Rev, who: who, keepPayer: true, uncut: true, contributors: contributorsOf(sgs),
		Note: note,
	})
}

// ApplySuggestionToChange entra las sugerencias como un solo cambio nuevo del tronco y `merged_by` de jighub. Si las escribió
// una sola persona, con su autoría (`land --author`); si varias, consta quien las aplica y el motivo nombra a todas, que así no
// pueden aprobarlo (approvals.Editors). Pasa por la misma puerta que cualquier `land`: revisión exigida, claves y zonas, que
// lo retienen como a un cambio nuevo. Quién puede hacerlo lo decide la capa web.
func (s *Service) ApplySuggestionToChange(ctx context.Context, p store.Project, u store.User, sgs ...Suggestion) (AppliedChange, error) {
	paths, of, err := byPath(sgs)
	if err != nil {
		return AppliedChange{}, err
	}
	for _, sg := range sgs {
		if sg.At != sgs[0].At {
			return AppliedChange{}, diTexto(textos.RevisionTroncoSugerenciasDeOtroCambio)
		}
	}
	why, err := whyOf(ctx)
	if err != nil {
		return AppliedChange{}, err
	}
	ctx, release, err := tryReserve(ctx, len(paths)*unknownInput) // quien llama puede tener puesto el cerrojo de la conversación
	if err != nil {
		return AppliedChange{}, err
	}
	defer release()
	ctx = s.actAs(ctx, p, u, uuid.Nil) // no hay propuesta: sin origen
	from := sgs[0].At
	last, err := s.jig.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return AppliedChange{}, err
	}
	var files []jigd.LandFile
	var edits []SecretEdit
	total := 0
	for _, path := range paths {
		group := of[path]
		old, _, exists, err := s.readBase(ctx, p.JigdProject, from, path)
		if err != nil {
			return AppliedChange{}, err
		}
		if !exists {
			return AppliedChange{}, changedLine(group[0])
		}
		cur, info, err := s.jig.ReadFile(ctx, p.JigdProject, last.Tip, path, int64(CurrentLimits().FileBytes))
		switch {
		case jigd.IsNotFound(err) || err == nil && info.Kind != "" && info.Kind != "file":
			return AppliedChange{}, changedLine(group[0])
		case err != nil:
			return AppliedChange{}, err
		}
		olds := make([][]byte, len(group))
		for i := range olds {
			olds[i] = old
		}
		next, err := replaceLines(ctx, cur, olds, group)
		if err != nil {
			return AppliedChange{}, err
		}
		if total += len(next); total > CurrentLimits().Total {
			return AppliedChange{}, diTexto(textos.RevisionTroncoSugerenciasMuchosArchivos)
		}
		mode, _ := strconv.ParseUint(info.Mode, 8, 32)
		files = append(files, jigd.LandFile{Path: path, Content: next, Exec: info.Executable || mode&0o111 != 0})
		edits = append(edits, SecretEdit{Path: path, Old: cur, New: next})
	}
	if err := brakeSecrets(ctx, reglaclaves.For(ctx, s.jig, p.JigdProject), edits); err != nil {
		return AppliedChange{}, err
	}
	at := "@" + strconv.FormatUint(from, 10)
	mark, err := issues.Marcar(ctx, s.q, p.ID, u.ID, 0, nil, issues.Entra{}) // el motivo lo escribe jighub (con la ruta): no cierra nada
	if err != nil {
		return AppliedChange{}, err
	}
	in := jigd.LandInput{
		Project: p.JigdProject, Base: last.Tip, Agent: u.Handle, Links: []jigd.LandLink{{Kind: "follows", To: from}},
		Files: files,
	}
	names := suggesters(sgs)
	// approvals.contributed lee estos motivos: a quien nombran no puede aprobar el cambio.
	if len(sgs) == 1 {
		sg := sgs[0]
		in.Task = fmt.Sprintf("Aplicar la sugerencia de @%s en %s", sg.By, sg.where())                                                             // idioma: no (tarea del land, queda en la historia)
		in.Motive = fmt.Sprintf("Aplica la sugerencia de @%s en %s %s (comentada en %s, aplicada por @%s)", sg.By, sg.where(), mark, at, u.Handle) // idioma: no (motivo del land, lo lee approvals)
		for _, e := range sg.Editors {
			in.Motive += ", editada por @" + e // idioma: no (motivo del land)
		}
	} else {
		in.Task = fmt.Sprintf("Aplicar %d sugerencias en %s", len(sgs), wherePaths(paths))                                                               // idioma: no (tarea del land)
		in.Motive = fmt.Sprintf("Aplica %d sugerencias en %s %s (comentadas en %s, aplicadas por @%s)", len(sgs), wherePaths(paths), mark, at, u.Handle) // idioma: no (motivo del land)
		for _, name := range contributorsOf(sgs) {
			in.Motive += ", con parte de @" + name // idioma: no (motivo del land)
		}
	}
	if why != "" { // nunca en Motive: de él sale quién no puede aprobarlo
		in.Notes = fmt.Sprintf("Motivo de quien lo aplica (@%s): %s", u.Handle, why) // idioma: no (nota del land)
	}
	if len(names) == 1 && names[0] != u.Handle {
		in.Author = names[0]
	} else {
		in.Human = u.Handle
	}
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar el cambio aunque se corte la petición
	defer cancel()
	landed, err := s.jig.Land(ctx, in)
	if err != nil {
		var je *jigd.Error
		if !errors.As(err, &je) {
			return AppliedChange{}, err
		}
		if full := s.noRoom(ctx, err, p.OrgID, u.ID); full != nil {
			return AppliedChange{}, full
		}
		if msg, ok := filtro.Refusal(err); ok {
			return AppliedChange{}, fail("%s", msg)
		}
		var shut *jigd.ClosedGate
		if errors.As(err, &shut) {
			return AppliedChange{}, fail("%s", shut.Motivo)
		}
		switch je.Code {
		case jigd.CodeOutdated:
			return AppliedChange{}, fail("%s", jigd.Plain(err))
		case "Conflict":
			return AppliedChange{}, changedLine(sgs[0])
		case "Forbidden":
			return AppliedChange{}, forbidden(je)
		case "CheckFailed", jigd.CodeSecretHeld:
			return AppliedChange{}, diTexto1(textos.RevisionTroncoSugerenciaNoAplicada, jigd.Plain(err))
		}
		return AppliedChange{}, err
	}
	switch {
	case landed.NothingToLand:
		return AppliedChange{}, diTexto(textos.RevisionTroncoSugerenciaNadaCambio)
	case landed.IsPending():
		return AppliedChange{Approval: landed.Approval}, nil
	}
	// Lo escribió quien comentó la sugerencia (la cuenta del comentario, no el nombre) y lo unió quien la aplica. De varias
	// personas no hay una sola autora: consta quien las aplicó, que no puede revisarlo.
	author := u.ID
	if len(names) == 1 {
		author = uuid.Nil
		if id, err := s.q.ConvCommentAuthor(ctx, sgs[0].ID); err == nil && id != nil {
			author = *id
		}
	}
	s.recordAuthorship(ctx, p, "", landed.Tx, author, u.ID)
	return AppliedChange{Tx: landed.Tx}, nil
}
