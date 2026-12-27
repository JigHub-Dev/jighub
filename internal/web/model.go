package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/db"
	"jighub/internal/deployments"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/mensaje"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// loadStatus pide `folders` y `verify_status` a jigd; se guarda unos segundos porque la franja se sondea.
func (s *Server) loadStatus(ctx context.Context, p store.Project) (vbase.Status, error) {
	return memo(s.cache, "status:"+s.ambito(ctx, p), 3*time.Second, func() (vbase.Status, error) {
		ctx := db.Sola(ctx) // memo tiene un candado: lo que se pregunte aquí no espera a ningún lote
		f, err := s.jd.Folders(ctx, p.JigdProject)
		if err != nil {
			return vbase.Status{}, err
		}
		st := vbase.Status{SinConexion: s.jigAccess().Unreachable(), Tip: f.Tip, Unverified: f.Trunk.Unverified, Verifying: f.Trunk.Verifying, Busy: f.Busy(), Folders: f.Folders, Reverts: map[uint64]uint64{}, ByVerifier: map[uint64]bool{}}
		if f.Trunk.Green != nil {
			st.Green = *f.Trunk.Green
		}
		if f.Trunk.GreenFull != nil {
			st.GreenFull = *f.Trunk.GreenFull
		}
		if f.Trunk.GreenScope != nil {
			st.GreenScope = *f.Trunk.GreenScope
		}
		st.Incident = len(f.Trunk.Incident) > 0 && string(f.Trunk.Incident) != "null"
		if in := jigd.ParseIncident(f.Trunk.Incident); in != nil && jigd.TrunkOf(ctx) == "" {
			st.IncidentID = in.ID
		}
		s.overlayTrunk(ctx, p, &st) // en otro tronco la punta y el verde son los suyos (code_troncos.go)
		// El verificador puede no estar activo; sin él no hay reversiones que mostrar.
		v, err := s.jd.VerifyStatus(ctx, p.JigdProject)
		st.Prueba = jigd.QuienPrueba(ctx, v, err, runners.TestersOf(s.q), p.ID)
		if err == nil {
			st.VerifyOn = v.Enabled
			st.SinVerde = v.NeverGreen()
			for _, h := range v.Held {
				if h.RevertedBy != 0 {
					st.Back++
				} else {
					st.Held++
				}
				if h.StillRed {
					st.MarkRed(h.Tx)
				}
			}
			// Con la reversión automática apagada, o si el culpable no se puede deshacer, jig no retiene ni revierte nada: abre un
			// incidente. Sus sospechosos están en rojo, como en la API, salvo los que el verde ya cubre.
			if in := jigd.ParseIncident(v.Incident); in != nil {
				if jigd.TrunkOf(ctx) == "" {
					st.IncidentID = in.ID
				}
				for _, tx := range in.Suspects {
					if tx > st.Green {
						st.MarkRed(tx)
					}
				}
			}
			st.VerifyMode = v.Mode
			for _, r := range v.Reverts {
				st.Reverts[r.Tx] = r.RevertTx
				st.ByVerifier[r.RevertTx] = s.byVerifier(ctx, p, r.RevertTx)
			}
		}
		if jigd.TrunkOf(ctx) == "" {
			s.effectiveReverts(ctx, p, &st)
			st.Unverified, st.Declared = s.undeclaredPending(ctx, p.ID, st.Tip, max(st.Green, st.GreenFull), st.Unverified)
		}
		return st, nil
	})
}

// effectiveReverts deja en st lo que hay revertido de verdad según el índice del tronco: también lo deshecho a mano, y sin lo
// que volvió al revertirse su reversión.
func (s *Server) effectiveReverts(ctx context.Context, p store.Project, st *vbase.Status) {
	s.refreshInline(ctx, p, st.Tip)
	rows, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: 1})
	if err != nil {
		slog.Warn("web: no se pudieron leer las reversiones del índice", "error", err)
		return
	}
	st.Apply(deployments.Effective(rows))
}

// byVerifier pregunta por la ficha de una reversión, que no cambia. Si no se puede leer, no se atribuye a nadie.
func (s *Server) byVerifier(ctx context.Context, p store.Project, revertTx uint64) bool {
	ok, err := memo(s.cache, fmt.Sprintf("verificador:%s:%d", s.ambito(ctx, p), revertTx), forever, func() (bool, error) {
		show, err := s.jd.Show(ctx, p.JigdProject, revertTx)
		return show.ByVerifier(), err
	})
	return err == nil && ok
}

const trunkPageSize = 40

// loadTrunkOnly lista el tronco desde el índice de la base (se pone al día antes si va detrás) y le pone el estado vivo. only limita a
// unos @N (el resultado de un filtro por etiqueta): nil no limita, vacío no deja pasar nada.
func (s *Server) loadTrunkOnly(ctx context.Context, p store.Project, st vbase.Status, to uint64, agent string, only []int64) (vbase.TrunkPage, error) {
	if s.refreshInline(ctx, p, st.Tip) {
		// índice al día
	}
	if to == 0 || to > st.Tip {
		to = st.Tip
	}
	var rows []store.TrunkIndex
	var err error
	var proposed map[uint64]bool // lo que propuso el agente filtrado: también es suyo
	if agent != "" {
		if proposed, err = autoria.Propuestos(ctx, s.q, p.ID, agent); err != nil {
			return vbase.TrunkPage{}, err
		}
	}
	// Sin filtros las páginas son bloques alineados a múltiplos de trunkPageSize: un bloque por debajo de la punta no cambia nunca.
	aligned := only == nil && agent == ""
	from := ((to-1)/trunkPageSize)*trunkPageSize + 1
	if aligned {
		rows, err = s.q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(from), Tx_2: int64(to)})
	} else if only != nil {
		rows, err = s.q.ListTrunkByTxs(ctx, store.ListTrunkByTxsParams{ProjectID: p.ID, Column2: only, Tx: int64(to), Limit: trunkPageSize + 1})
	} else if agent != "" {
		rows, err = s.q.ListTrunkByAgent(ctx, store.ListTrunkByAgentParams{ProjectID: p.ID, Tx: int64(to), Agent: agent, Proposed: autoria.EnLista(proposed), Limit: trunkPageSize + 1})
	} else {
		rows, err = s.q.ListTrunk(ctx, store.ListTrunkParams{ProjectID: p.ID, Tx: int64(to), Limit: trunkPageSize + 1})
	}
	if err != nil {
		return vbase.TrunkPage{}, err
	}
	page := vbase.TrunkPage{Agent: agent}
	// La lista por @N no mira el agente: se cruza aquí, contando a quien propuso y a quien unió.
	byAgent := only != nil && agent != ""
	if len(rows) > trunkPageSize {
		page.NextTo = uint64(rows[trunkPageSize-1].Tx) - 1
		rows = rows[:trunkPageSize]
	}
	if aligned {
		page.NextTo, page.Block = 0, textos.VisitaRango.T(ctx, from, to)
		if from > 1 {
			page.NextTo = from - 1
		}
		if end := from + trunkPageSize - 1; end < st.Tip {
			page.Newer = end + trunkPageSize
			if page.Newer >= st.Tip {
				page.Newer = st.Tip + 1 // la última página (se enlaza sin cursor)
			}
		}
	}
	for _, r := range rows {
		if byAgent && !strings.EqualFold(r.Agent, agent) && !proposed[uint64(r.Tx)] {
			continue
		}
		rec := indexRecord(r.Tx, r.Kind, r.OfTx, r.DeclaredAt)
		row := vbase.TrunkRow{
			Tx: rec.Tx, Agent: r.Agent, Motive: r.Motive, Task: r.Task, Files: int(r.Files), At: r.LandedAt.Time,
			State: st.StateOfCtx(ctx, rec), IsTip: rec.Tx == st.Tip, IsGreen: rec.Tx == st.Green, GitAuthor: r.GitAuthor,
		}
		if r.Model != nil {
			row.Model = *r.Model
		}
		if r.OfTx != nil {
			row.RevertOf = uint64(*r.OfTx)
		}
		page.Rows = append(page.Rows, row)
	}
	s.titleTrunk(ctx, p.ID, page.Rows)
	s.signTrunk(ctx, p.ID, page.Rows)
	page.Total, _ = s.q.CountTrunk(ctx, p.ID)
	return page, nil
}

// refreshInline pone al día el índice si va detrás de la punta (las tandas son pequeñas). Devuelve si lo dejó al día.
func (s *Server) refreshInline(ctx context.Context, p store.Project, tip uint64) bool {
	state, err := s.indexState(ctx, p.ID)
	if err == nil && uint64(state.IndexedTip) >= tip {
		return true
	}
	return s.refresh(ctx, p) == nil
}

// indexKey y indexSeen son el estado del índice que una página ya leyó y deja en la petición (withIndex).
type indexKey struct{ project uuid.UUID }

type indexSeen struct {
	state store.TrunkIndexState
	err   error
}

// indexState es el estado del índice del proyecto: el que la petición ya leyó o, si no, el de ahora.
func (s *Server) indexState(ctx context.Context, project uuid.UUID) (store.TrunkIndexState, error) {
	if seen, ok := ctx.Value(indexKey{project}).(indexSeen); ok {
		return seen.state, seen.err
	}
	return s.q.GetIndexState(ctx, project)
}

// withIndex pone el índice al día hasta tip y deja su estado en la petición, para quienes lo preguntan al pintar.
func (s *Server) withIndex(r *http.Request, p store.Project, tip uint64) *http.Request {
	ctx := r.Context()
	state, err := s.indexState(ctx, p.ID)
	if err != nil || uint64(state.IndexedTip) < tip {
		_ = s.refresh(ctx, p)
		state, err = s.q.GetIndexState(ctx, p.ID)
	}
	return r.WithContext(context.WithValue(ctx, indexKey{p.ID}, indexSeen{state, err}))
}

// pintarNotas pinta las notas del agente con las referencias automáticas, ya en c.
func pintarNotas(ctx context.Context, c *vbase.Change) {
	if c.NotesRaw == "" {
		return
	}
	if html, err := md.RenderAutolinked(ctx, []byte(textos.NotasGuardadas(ctx, c.NotesRaw)), c.Autolinks); err == nil || errors.Is(err, md.ErrBusy) { // sin hueco llega en texto plano
		c.Notes = html
	}
}

// loadChange carga lo de un @N para quien lo abre: a quien no es miembro no le llega ningún correo. Las referencias
// automáticas y las notas ya pintadas (pintarNotas) las pone quien llama.
func (s *Server) loadChange(ctx context.Context, p store.Project, st vbase.Status, tx uint64, member bool) (vbase.Change, error) {
	show, err := memo(s.cache, fmt.Sprintf("show:%s:%d", s.llave(ctx, p), tx), forever, func() (jigd.Show, error) {
		return s.jd.Show(ctx, p.JigdProject, tx)
	})
	if err != nil {
		return vbase.Change{}, err
	}
	files := show.Changes
	if show.Files > len(files) { // `show` corta la lista en 1000
		files, err = memo(s.cache, fmt.Sprintf("changes:%s:%d", s.llave(ctx, p), tx), forever, func() ([]jigd.Change, error) {
			return s.jd.AllChanges(ctx, p.JigdProject, show)
		})
		if err != nil {
			return vbase.Change{}, err
		}
	}
	show.ServerSaw.GraftedTo = s.graftedNow(ctx, p, tx, show.ServerSaw.GraftedTo)
	// En otro tronco no hay índice que diga qué sigue revertido: se sigue la cadena que da jig.
	if jigd.TrunkOf(ctx) != "" && show.RevertedBy != nil && !s.revertStands(ctx, p, *show.RevertedBy) {
		st.Reverts = maps.Clone(st.Reverts) // el mapa es el de la caché
		delete(st.Reverts, tx)
		st.Restored = map[uint64]bool{tx: true}
	}
	c := vbase.Change{Show: show, State: st.StateOfCtx(ctx, show.Record), Files: files, Tip: st.Tip, LinksOut: show.LinkSet.Out, LinksIn: show.LinkSet.In}
	c.LinksOut, c.LinksIn = slices.Clone(c.LinksOut), slices.Clone(c.LinksIn) // lo de jig está en la caché
	c.LinksIn = sinLoteRepetido(c.LinksOut, c.LinksIn)
	link := func(l *jigd.Link) *string { return &l.Motive }
	c.Message = textos.CuerpoGuardado(ctx, mensaje.Cuerpo(c.Show.Motive))
	titles := []motiveIn{{p.ID, &c.Show.Motive, &c.De}}
	for _, m := range append(motiveFields(c.LinksOut, link), motiveFields(c.LinksIn, link)...) {
		titles = append(titles, motiveIn{ProjectV: p.ID, text: m})
	}
	s.titleMotivesIn(ctx, titles)
	if show.AgentSays.Notes != nil && show.AgentSays.Notes.Text != "" {
		c.NotesRaw = show.AgentSays.Notes.Text
		if !member {
			c.NotesRaw = mensaje.SinCorreos(c.NotesRaw)
		}
	}
	if r := st.Reverts[tx]; r != 0 {
		c.RevertedBy = r
	} else if show.RevertedBy != nil && !st.Restored[tx] {
		c.RevertedBy = *show.RevertedBy
	}
	if tx > 1 {
		c.Prev = tx - 1
	}
	if tx < st.Tip {
		c.Next = tx + 1
	}
	var pol *jigd.ApprovalPolicy
	if v, err := memo(s.cache, "policy:"+s.ambito(ctx, p), 30*time.Second, func() (jigd.ApprovalPolicy, error) { return s.jd.ApprovalPolicy(ctx, p.JigdProject) }); err == nil {
		pol = &v
	}
	c.Zones, c.Approval = zoneRows(show, pol)
	c.Verified = compactJSON(show.ServerSaw.Verified)
	if !member {
		c.Message, c.Show.Task = mensaje.SinCorreos(c.Message), mensaje.SinCorreos(c.Show.Task)
		c.Show.Human, c.Show.MergedBy = mensaje.SinCorreosP(c.Show.Human), mensaje.SinCorreosP(c.Show.MergedBy)
	}
	return c, nil
}

// revertStands dice si la reversión sigue en pie siguiendo quién la revirtió, y quién a esa: una reversión revertida no
// deshace nada. Si algo no se puede leer, cuenta como en pie.
func (s *Server) revertStands(ctx context.Context, p store.Project, revert uint64) bool {
	live := true
	for range 100 {
		show, err := s.jd.Show(ctx, p.JigdProject, revert)
		if err != nil || show.RevertedBy == nil || *show.RevertedBy <= revert {
			break
		}
		revert, live = *show.RevertedBy, !live
	}
	return live
}

// compactJSON devuelve un valor JSON opcional como texto corto, o "" si es null o vacío.
func compactJSON(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == "[]" || s == "{}" {
		return ""
	}
	return s
}

// sinLoteRepetido quita de los que entran el «mismo lote» que ya está en los que salen: jig lo apunta en los dos
// sentidos y se leería dos veces.
func sinLoteRepetido(out, in []jigd.Link) []jigd.Link {
	return slices.DeleteFunc(in, func(l jigd.Link) bool {
		return l.Kind == "batch_with" && slices.ContainsFunc(out, func(o jigd.Link) bool { return o.Kind == l.Kind && o.Tx == l.Tx })
	})
}
