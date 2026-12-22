package proposals

// Aplicar una sugerencia (bloque ```suggestion de un comentario por línea). En una propuesta sube una versión nueva; sobre un
// cambio del tronco lo entra como un @N nuevo (un `land` con el archivo, sobre la punta). En los dos casos la línea comentada tiene
// que seguir igual: si cambió, no se entra nada.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/blame"
	"jighub/internal/filtro"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// Suggestion es un cambio sugerido con lo que hace falta para aplicarlo.
type Suggestion struct {
	ID       uuid.UUID // del comentario
	Path     string
	At       uint64 // dónde se comentó: la versión de la propuesta o el @N del cambio
	Line     int    // línea del lado nuevo en At
	Original string // texto de esa línea cuando se comentó
	Lines    []string
	By       string   // handle de quien sugirió
	Editors  []string // quienes editaron el texto de la sugerencia: tampoco la aprueban
}

// AppliedChange es el resultado de aplicar una sugerencia sobre el tronco: entró (Tx) o espera una aprobación de zona.
type AppliedChange struct {
	Tx       uint64
	Approval string
}

// LockSuggestion serializa las peticiones de aplicar un mismo comentario: quien la llama lee el hilo y aplica con el cerrojo
// puesto, así un doble envío no la aplica dos veces. Devuelve cómo soltarlo.
func (s *Service) LockSuggestion(comment string) func() {
	id, err := uuid.Parse(comment)
	if err != nil {
		return func() {}
	}
	mu := s.lockFor(id)
	mu.Lock()
	return mu.Unlock
}

func changedLine(sg Suggestion) error {
	return fail("La línea %d de %s cambió desde que se comentó: la sugerencia no se aplica y no se tocó nada. Coméntala de nuevo sobre el texto actual.", sg.Line, sg.Path)
}

func tooCostly(sg Suggestion) error {
	return fail("%s es demasiado grande o costoso de comparar: la sugerencia no se aplica y no se tocó nada. Haz el cambio editando el archivo.", sg.Path)
}

// replaceLine cambia, en cur, la línea que en old era la `sg.Line`. La línea se sigue aunque se haya movido, pero solo si sigue
// ahí sin tocar: con el mismo texto y, si ese texto se repite, junto a alguna de sus vecinas. Conserva los saltos de línea.
func replaceLine(ctx context.Context, old, cur []byte, sg Suggestion) ([]byte, error) {
	if bytes.Count(old, []byte("\n")) > udiff.MaxLines || bytes.Count(cur, []byte("\n")) > udiff.MaxLines {
		return nil, tooCostly(sg)
	}
	a, b := strings.SplitAfter(string(old), "\n"), strings.SplitAfter(string(cur), "\n")
	if a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	if b[len(b)-1] == "" {
		b = b[:len(b)-1]
	}
	text := func(l string) string { return strings.TrimRight(l, "\r\n") }
	at := sg.Line - 1
	if at < 0 || at >= len(a) || text(a[at]) != strings.TrimRight(sg.Original, "\r") {
		return nil, changedLine(sg)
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
		return nil, fail("Hay demasiadas comparaciones de texto a la vez: espera unos segundos y vuelve a intentarlo.")
	}
	defer release()
	mctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	match, err := blame.Match(mctx, toIDs(a), toIDs(b))
	if err != nil {
		return nil, tooCostly(sg)
	}
	j, copies := -1, 0
	for k, i := range match {
		if i == at {
			j = k
		}
		if text(b[k]) == text(a[at]) {
			copies++
		}
	}
	if j < 0 {
		return nil, changedLine(sg)
	}
	before := (at == 0 && j == 0) || (at > 0 && j > 0 && match[j-1] == at-1)
	after := (at == len(a)-1 && j == len(b)-1) || (at < len(a)-1 && j < len(b)-1 && match[j+1] == at+1)
	if copies > 1 && !before && !after {
		return nil, changedLine(sg)
	}

	end := b[j][len(text(b[j])):] // el salto de la línea que se reemplaza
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
	out := strings.Join(b[:j], "") + repl.String() + strings.Join(b[j+1:], "")
	if out == string(cur) {
		return nil, fail("La sugerencia deja la línea %d de %s como está: no hay nada que aplicar.", sg.Line, sg.Path)
	}
	if len(out) > MaxFileBytes {
		return nil, fail("Con la sugerencia, %s pasaría de %d KiB.", sg.Path, MaxFileBytes>>10)
	}
	return []byte(out), nil
}

// fileAtRev es un archivo tal como lo dejaba la versión rev de la propuesta.
func (s *Service) fileAtRev(ctx context.Context, p store.Project, pr Proposal, rev int, path string) ([]byte, error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(rev)})
	if err != nil {
		return nil, fail("No encuentro la versión %d de la propuesta, sobre la que se comentó.", rev)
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

// ApplySuggestion sube una versión nueva de la propuesta con la sugerencia aplicada sobre la versión version, la que se miraba.
// Quién puede hacerlo lo decide la capa web.
func (s *Service) ApplySuggestion(ctx context.Context, p store.Project, u store.User, number, version int, sg Suggestion) (Proposal, error) {
	ctx, release, err := tryReserve(ctx, unknownInput) // quien llama puede tener puesto el cerrojo del comentario
	if err != nil {
		return Proposal{}, err
	}
	defer release()
	if err := udiff.ValidPath(sg.Path); err != nil {
		return Proposal{}, fail("%v", err)
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	if pr.State != StateOpen {
		return Proposal{}, fail("La propuesta #%d ya está %s: no admite versiones nuevas.", number, stateWord(pr.State))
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
	var cur []byte
	var exec, found bool
	var files []FileInput
	for _, c := range full {
		if c.Path == sg.Path {
			if c.Op == "delete" {
				return Proposal{}, changedLine(sg)
			}
			cur, exec, found = c.content, c.Executable, true
		} else {
			files = append(files, FileInput{Path: c.Path, Content: c.content, Delete: c.Op == "delete", Executable: c.Executable})
		}
		if c.Op == "rename" && c.OldPath != "" {
			files = append(files, FileInput{Path: c.OldPath, Delete: true})
		}
	}
	if !found {
		var exists bool
		if cur, exec, exists, err = s.readBase(ctx, p.JigdProject, pr.BaseTx, sg.Path); err != nil {
			return Proposal{}, err
		} else if !exists {
			return Proposal{}, changedLine(sg)
		}
	}
	old, err := s.fileAtRev(ctx, p, pr, int(sg.At), sg.Path)
	if err != nil {
		return Proposal{}, err
	}
	next, err := replaceLine(ctx, old, cur, sg)
	if err != nil {
		return Proposal{}, err
	}
	files = append(files, FileInput{Path: sg.Path, Content: next, Executable: exec})
	return s.AddRevision(ctx, p, u, number, Input{
		BaseTx: pr.BaseTx, Files: files, expectRev: pr.Rev, who: who, keepPayer: true, uncut: true, contributors: append([]string{sg.By}, sg.Editors...),
		Note: fmt.Sprintf("Sugerencia de @%s en %s:%d", sg.By, sg.Path, sg.Line),
	})
}

// ApplySuggestionToChange entra la sugerencia como un cambio nuevo del tronco, con la autoría de quien sugirió (`land --author`)
// y `merged_by` de jighub. Quién puede hacerlo lo decide la capa web.
func (s *Service) ApplySuggestionToChange(ctx context.Context, p store.Project, u store.User, sg Suggestion) (AppliedChange, error) {
	ctx, release, err := tryReserve(ctx, unknownInput) // quien llama puede tener puesto el cerrojo del comentario
	if err != nil {
		return AppliedChange{}, err
	}
	defer release()
	if err := udiff.ValidPath(sg.Path); err != nil {
		return AppliedChange{}, fail("%v", err)
	}
	ctx = s.actAs(ctx, p, u, uuid.Nil) // no hay propuesta: sin origen
	old, _, exists, err := s.readBase(ctx, p.JigdProject, sg.At, sg.Path)
	if err != nil {
		return AppliedChange{}, err
	}
	if !exists {
		return AppliedChange{}, changedLine(sg)
	}
	last, err := s.jig.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return AppliedChange{}, err
	}
	cur, info, err := s.jig.ReadFile(ctx, p.JigdProject, last.Tip, sg.Path, MaxFileBytes)
	switch {
	case jigd.IsNotFound(err) || err == nil && info.Kind != "" && info.Kind != "file":
		return AppliedChange{}, changedLine(sg)
	case err != nil:
		return AppliedChange{}, err
	}
	next, err := replaceLine(ctx, old, cur, sg)
	if err != nil {
		return AppliedChange{}, err
	}
	mode, _ := strconv.ParseUint(info.Mode, 8, 32)
	at := "@" + strconv.FormatUint(sg.At, 10)
	mark, err := issues.Marcar(ctx, s.q, p.ID, u.ID, 0, nil, issues.Entra{}) // el motivo lo escribe jighub (con la ruta): no cierra nada
	if err != nil {
		return AppliedChange{}, err
	}
	in := jigd.LandInput{
		Project: p.JigdProject, Base: last.Tip, Agent: u.Handle, Links: []jigd.LandLink{{Kind: "follows", To: sg.At}},
		Files:  []jigd.LandFile{{Path: sg.Path, Content: next, Exec: info.Executable || mode&0o111 != 0}},
		Task:   fmt.Sprintf("Aplicar la sugerencia de @%s en %s:%d", sg.By, sg.Path, sg.Line),
		Motive: fmt.Sprintf("Aplica la sugerencia de @%s en %s:%d %s (comentada en %s, aplicada por @%s)", sg.By, sg.Path, sg.Line, mark, at, u.Handle),
	}
	for _, e := range sg.Editors {
		in.Motive += ", editada por @" + e // approvals.contributed lo lee: quien la editó no la aprueba
	}
	if sg.By == u.Handle {
		in.Human = u.Handle
	} else {
		in.Author = sg.By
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
		switch je.Code {
		case jigd.CodeOutdated:
			return AppliedChange{}, fail("%s", jigd.Plain(err))
		case "Conflict":
			return AppliedChange{}, changedLine(sg)
		case "Forbidden":
			return AppliedChange{}, forbidden(je)
		case "CheckFailed":
			return AppliedChange{}, fail("No se aplicó la sugerencia. %s", jigd.Plain(err))
		}
		return AppliedChange{}, err
	}
	switch {
	case landed.NothingToLand:
		return AppliedChange{}, fail("No cambió nada: el archivo ya dice eso.")
	case landed.IsPending():
		return AppliedChange{Approval: landed.Approval}, nil
	}
	// Lo escribió quien comentó la sugerencia (la cuenta del comentario, no el nombre) y lo unió quien la aplica.
	var author uuid.UUID
	if id, err := s.q.ConvCommentAuthor(ctx, sg.ID); err == nil && id != nil {
		author = *id
	}
	s.recordAuthorship(ctx, p, "", landed.Tx, author, u.ID)
	return AppliedChange{Tx: landed.Tx}, nil
}
