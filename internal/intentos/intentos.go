// Package intentos reúne «qué se intentó y no funcionó»: los cambios revertidos, los que el verificador señala sin
// revertirlos, las propuestas que se cerraron sin unir y los issues de la cola que alguien devolvió sin terminar, por
// archivo o por tema, con su motivo y lo que entró después. Solo lee. Todo lo escrito por alguien sale por las consultas
// tapadas (internal/tapado).
package intentos

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/fuentes"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

const (
	Revertido = "revertido"
	Retenido  = "retenido"
	Rechazado = "rechazado"
	Soltado   = "soltado"

	defaultLimit = 20
	maxLimit     = 40
	maxReason    = 600 // bytes
)

// found es un intento con el texto en el que se busca el tema: la tarea y los motivos, también lo que no llega a enseñarse.
type found struct {
	fuentes.Intento
	about string
}

// Held es lo que hace falta de jig para lo señalado sin revertir.
type Held interface {
	VerifyFull(ctx context.Context, project string) (jigd.VerifyFull, error)
}

// Fuente busca los intentos. JD nil: sin los señalados sin revertir.
type Fuente struct {
	Q     store.Querier
	Authz *authz.Authorizer
	JD    Held
}

var _ fuentes.Intentos = Fuente{}

// En da los intentos de c, lo más nuevo primero. A quien no lee el proyecto no le da nada. Sin Paths ni Tema, los últimos de
// todo el proyecto. Lo soltado de la cola no tiene archivos (con Paths no sale) y es de los miembros, como la cola.
func (f Fuente) En(ctx context.Context, c fuentes.ConsultaIntentos) ([]fuentes.Intento, error) {
	if !f.Authz.Can(ctx, c.Viewer, authz.ProjectRead, authz.ProjectRes(c.Project)) {
		return nil, nil
	}
	limit := c.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	words := strings.Fields(fold(c.Tema))
	org, err := f.Q.GetOrg(ctx, c.Project.OrgID)
	if err != nil {
		return nil, fmt.Errorf("organización del proyecto: %w", err)
	}
	base := "/" + org.Slug + "/" + c.Project.Slug
	paths := c.Paths
	if paths == nil {
		paths = []string{} // NULL no es «sin filtro»: cardinality(NULL) no es 0
	}

	list, err := f.reverted(ctx, c.Project.ID, base, paths, words, limit)
	if err != nil {
		return nil, err
	}
	rejected, err := f.rejected(ctx, c.Project.ID, base, paths, words, limit)
	if err != nil {
		return nil, err
	}
	held, err := f.held(ctx, c.Project, c.Trunk, base, paths)
	if err != nil {
		return nil, err
	}
	released, err := f.released(ctx, c, base, words, limit)
	if err != nil {
		return nil, err
	}
	list = append(append(append(list, rejected...), held...), released...)

	// Las consultas ya tapan; se repite sobre lo compuesto, antes de buscar el tema, para no depender de quién dio el Querier:
	// buscar en lo que está sin tapar diría si una clave está.
	for i := range list {
		it := &list[i]
		it.Titulo, it.Motivo = tapado.Para(ctx, c.Project.ID, it.Titulo), tapado.Para(ctx, c.Project.ID, it.Motivo)
		it.about = fold(tapado.Para(ctx, c.Project.ID, it.about+"\n"+strings.Join(it.Paths, "\n")))
	}
	list = slices.DeleteFunc(list, func(i found) bool {
		return slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(i.about, w) })
	})
	slices.SortStableFunc(list, func(a, b found) int { return b.Fecha.Compare(a.Fecha) })
	out := make([]fuentes.Intento, min(len(list), limit))
	for i := range out {
		out[i] = list[i].Intento
		out[i].Motivo = cut(out[i].Motivo)
	}
	return out, nil
}

// reverted son los cambios que entraron y se deshicieron.
func (f Fuente) reverted(ctx context.Context, project uuid.UUID, base string, paths, words []string, limit int) ([]found, error) {
	rows, err := f.Q.AttemptReverts(ctx, store.AttemptRevertsParams{ProjectID: project, Paths: paths, Words: words, MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("cambios revertidos: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	txs, backs := make([]int64, len(rows)), make([]int64, len(rows))
	for i, r := range rows {
		txs[i], backs[i] = r.Tx, r.BackTx
	}
	touched, err := f.paths(ctx, project, txs, paths)
	if err != nil {
		return nil, err
	}
	next, err := f.Q.AttemptNext(ctx, store.AttemptNextParams{ProjectID: project, OfTxs: txs, AfterTxs: backs})
	if err != nil {
		return nil, fmt.Errorf("lo que entró después: %w", err)
	}
	after := map[int64][]string{}
	for _, n := range next {
		after[n.OfTx] = append(after[n.OfTx], step(n.Tx, n.Agent, n.Motive))
	}
	out := make([]found, 0, len(rows))
	for _, r := range rows {
		reason := textos.IntentosRevertido.T(ctx, "@"+strconv.FormatInt(r.BackTx, 10), r.BackAgent, sentence(why(r.BackMotive, r.Tx)))
		title := line(r.Motive)
		if title == "" {
			title = line(r.Task)
		}
		out = append(out, found{about: r.Motive + "\n" + r.Task + "\n" + r.BackMotive, Intento: fuentes.Intento{
			Clase: Revertido, Ref: "@" + strconv.FormatInt(r.Tx, 10), Titulo: title, Motivo: then(ctx, reason, after[r.Tx]),
			Autor: r.Agent, Fecha: r.BackAt.Time, Paths: touched[r.Tx], URL: base + "/cambio/" + strconv.FormatInt(r.Tx, 10),
		}})
	}
	return out, nil
}

// rejected son las propuestas cerradas sin unir.
func (f Fuente) rejected(ctx context.Context, project uuid.UUID, base string, paths, words []string, limit int) ([]found, error) {
	rows, err := f.Q.AttemptRejected(ctx, store.AttemptRejectedParams{ProjectID: project, Paths: paths, Words: words, MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("propuestas cerradas: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(rows))
	closed := make([]pgtype.Timestamptz, len(rows))
	bases := make([]int64, len(rows))
	for i, r := range rows {
		ids[i], closed[i], bases[i] = r.ID, r.ClosedAt, r.BaseTx
	}
	objections, err := f.Q.AttemptObjections(ctx, store.AttemptObjectionsParams{ProjectID: project, Proposals: ids})
	if err != nil {
		return nil, fmt.Errorf("objeciones de las revisiones: %w", err)
	}
	said, bodies := map[uuid.UUID][]string{}, map[uuid.UUID]string{}
	for _, o := range objections {
		said[o.ProposalID] = append(said[o.ProposalID], textos.IntentosPideCambios.T(ctx, o.Handle, sentence(line(o.Body))))
		bodies[o.ProposalID] += "\n" + o.Body
	}
	written, err := f.Q.AttemptWords(ctx, store.AttemptWordsParams{ProjectID: project, Proposals: ids})
	if err != nil {
		return nil, fmt.Errorf("lo escrito en las propuestas: %w", err)
	}
	closing := map[uuid.UUID]string{}
	for _, w := range written {
		bodies[w.ProposalID] += "\n" + w.Body
		if w.Role == "comment" {
			closing[w.ProposalID] = textos.IntentosDijo.T(ctx, w.ClosedBy, sentence(line(w.Body)))
		}
	}
	next, err := f.Q.AttemptLandsSince(ctx, store.AttemptLandsSinceParams{ProjectID: project, Proposals: ids, Closed: closed, Bases: bases})
	if err != nil {
		return nil, fmt.Errorf("lo que entró después: %w", err)
	}
	after := map[uuid.UUID][]string{}
	for _, n := range next {
		after[n.ProposalID] = append(after[n.ProposalID], step(n.Tx, n.Agent, n.Motive))
	}
	out := make([]found, 0, len(rows))
	for _, r := range rows {
		reason := textos.IntentosCerrada.T(ctx)
		if r.CloseReason != nil {
			switch *r.CloseReason {
			case "superseded":
				reason = textos.IntentosSustituida.T(ctx)
			case "stale":
				reason = textos.IntentosAbandonada.T(ctx)
			case "author":
				reason = textos.IntentosRetirada.T(ctx)
			}
		}
		if last := closing[r.ID]; last != "" {
			reason += " " + last
		}
		if objected := said[r.ID]; len(objected) > 0 {
			reason += " " + strings.Join(objected, " ")
		}
		number := strconv.Itoa(int(r.Number))
		out = append(out, found{about: r.Title + bodies[r.ID], Intento: fuentes.Intento{
			Clase: Rechazado, Ref: "#" + number, Titulo: line(r.Title), Motivo: then(ctx, reason, after[r.ID]),
			Autor: r.AuthorName, Fecha: r.ClosedAt.Time, Paths: r.Paths, URL: base + "/propuestas/" + number,
		}})
	}
	return out, nil
}

// released son los issues de la cola que alguien devolvió sin terminar. Es texto de quien los tuvo y solo lo ven los
// miembros, igual que la cola.
func (f Fuente) released(ctx context.Context, c fuentes.ConsultaIntentos, base string, words []string, limit int) ([]found, error) {
	if len(c.Paths) > 0 || !f.Authz.Member(ctx, c.Viewer, authz.ProjectRes(c.Project)) {
		return nil, nil
	}
	rows, err := f.Q.AttemptReleased(ctx, store.AttemptReleasedParams{ProjectID: c.Project.ID, Words: words, MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("issues soltados: %w", err)
	}
	out := make([]found, 0, len(rows))
	for _, r := range rows {
		head := textos.IntentosSoltada
		switch r.Outcome {
		case issues.AttemptRemoved:
			head = textos.IntentosQuitada
		case issues.AttemptExpired:
			head = textos.IntentosCaducada
		}
		reason := head.T(ctx, sentence(line(r.Tried)))
		if r.Why != "" {
			reason += " " + textos.IntentosPorQue.T(ctx, sentence(line(r.Why)))
		}
		number := strconv.Itoa(int(r.Number))
		out = append(out, found{about: r.Title + "\n" + r.Tried + "\n" + r.Why, Intento: fuentes.Intento{
			Clase: Soltado, Ref: "#" + number, Titulo: line(r.Title), Motivo: reason,
			Autor: r.Agent, Fecha: r.EndedAt.Time, URL: base + "/issues/" + number,
		}})
	}
	return out, nil
}

// held son los cambios que el verificador señala y no revirtió. Si jig no contesta, salen los demás intentos.
func (f Fuente) held(ctx context.Context, p store.Project, trunk, base string, paths []string) ([]found, error) {
	if f.JD == nil {
		return nil, nil
	}
	v, err := f.JD.VerifyFull(jigd.WithTrunk(ctx, trunk), p.JigdProject)
	if err != nil {
		slog.Warn("intentos: sin lo señalado por el verificador", "proyecto", p.Slug, "error", err)
		return nil, nil
	}
	if len(v.Held) == 0 {
		return nil, nil
	}
	other := trunk != "" && trunk != jigd.Principal // el índice es de principal: el @N de otro tronco es otro cambio
	if other && len(paths) > 0 {
		return nil, nil // sin índice no se sabe qué archivos tocó
	}
	var txs []int64
	for _, h := range v.Held {
		if !other {
			txs = append(txs, int64(h.Tx))
		}
	}
	records, err := f.Q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: txs})
	if err != nil {
		return nil, fmt.Errorf("cambios señalados: %w", err)
	}
	motive, task := map[int64]string{}, map[int64]string{}
	for _, r := range records {
		motive[r.Tx], task[r.Tx] = r.Motive, r.Task
	}
	touched, err := f.paths(ctx, p.ID, txs, paths)
	if err != nil {
		return nil, err
	}
	var out []found
	for _, h := range v.Held {
		tx := int64(h.Tx)
		// AttemptPaths pone delante lo preguntado: si el primero no lo es, este cambio no lo tocó.
		if len(paths) > 0 && (len(touched[tx]) == 0 || !slices.Contains(paths, touched[tx][0])) {
			continue
		}
		said := h.Said
		if len(said) == 0 {
			said = h.Tests
		}
		ref := strconv.FormatInt(tx, 10)
		at, query := "@"+ref, ""
		if other {
			at, query = trunk+at, "?trunk="+url.QueryEscape(trunk)
		}
		it := found{Intento: fuentes.Intento{
			Clase: Retenido, Ref: at, Titulo: line(motive[tx]), Autor: h.Agent, Paths: touched[tx], URL: base + "/cambio/" + ref + query,
			Motivo: textos.IntentosSenalado.T(ctx, line(tapado.Texto(strings.Join(said, " · ")))),
		}}
		it.about = motive[tx] + "\n" + task[tx] + "\n" + tapado.Texto(strings.Join(said, "\n"))
		if h.TimeMs > 0 {
			it.Fecha = time.UnixMilli(h.TimeMs)
		}
		out = append(out, it)
	}
	return out, nil
}

// paths son los archivos de cada @N, primero los preguntados.
func (f Fuente) paths(ctx context.Context, project uuid.UUID, txs []int64, asked []string) (map[int64][]string, error) {
	rows, err := f.Q.AttemptPaths(ctx, store.AttemptPathsParams{ProjectID: project, Txs: txs, Paths: asked})
	if err != nil {
		return nil, fmt.Errorf("archivos de los cambios: %w", err)
	}
	out := map[int64][]string{}
	for _, r := range rows {
		out[r.Tx] = append(out[r.Tx], r.Path)
	}
	return out, nil
}

func step(tx int64, agent, motive string) string {
	return "@" + strconv.FormatInt(tx, 10) + " (" + agent + "): " + line(motive)
}

func then(ctx context.Context, reason string, after []string) string {
	if len(after) == 0 {
		return reason
	}
	return reason + " " + textos.IntentosDespues.T(ctx, strings.Join(after, " · "))
}

var accents = strings.NewReplacer("á", "a", "à", "a", "ä", "a", "â", "a", "é", "e", "è", "e", "ë", "e", "ê", "e", "í", "i", "ì", "i",
	"ï", "i", "î", "i", "ó", "o", "ò", "o", "ö", "o", "ô", "o", "ú", "u", "ù", "u", "ü", "u", "û", "u", "ñ", "n")

// fold deja un texto como se compara con el tema: en minúsculas y sin tildes. Las consultas hacen lo mismo con translate.
func fold(s string) string { return accents.Replace(strings.ToLower(s)) }

// why es el motivo de una reversión sin lo que jig le pone alrededor y ya se dice: «(revierte @N)» en las pedidas a mano y
// «revertido: … (@N: motivo)» en las del verificador.
func why(motive string, tx int64) string {
	s := line(motive)
	at := "@" + strconv.FormatInt(tx, 10)
	s = strings.TrimSuffix(s, " (revierte "+at+")")
	if rest, found := strings.CutPrefix(s, "revertido: "); found {
		if i := strings.LastIndex(rest, " ("+at+": "); i > 0 && strings.HasSuffix(rest, ")") {
			return rest[:i]
		}
	}
	return s
}

// sentence cierra con un punto lo que alguien escribió sin él, para que no se pegue con lo que va detrás.
func sentence(s string) string {
	if s == "" || strings.HasSuffix(s, "…") || strings.ContainsRune(".!?:;", rune(s[len(s)-1])) {
		return s
	}
	return s + "."
}

// line deja en una línea y sin marcado lo que escribió alguien.
func line(s string) string {
	s, _ = issues.VisibleLine(s)
	return s
}

// cut recorta a maxReason bytes sin partir una letra.
func cut(s string) string {
	if len(s) <= maxReason {
		return s
	}
	end := maxReason - len("…")
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "…"
}
