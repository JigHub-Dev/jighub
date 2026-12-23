package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/deployments"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/runners"
	"jighub/internal/store"
)

// Status es el estado vivo del tronco de un proyecto, lo que enseña la franja de estado.
type Status struct {
	Tip        uint64
	Green      uint64 // 0 si todavía no hay @verde
	GreenFull  uint64
	GreenScope string
	Unverified int
	Incident   bool
	Held       int // cambios retenidos sin revertir (jigd.Held)
	Verifying  bool
	Busy       int
	Folders    []jigd.Folder
	Reverts    map[uint64]uint64 // @N revertido -> @N de su reversión en pie
	Restored   map[uint64]bool   // @N cuya reversión se revirtió: están en pie aunque jig diga `reverted_by`
	ByVerifier map[uint64]bool   // @N de las reversiones que se sabe que hizo el verificador (jigd.Show.ByVerifier)
	VerifyOn   bool
	VerifyMode string       // manual | idle | continuous
	Prueba     jigd.Pruebas // quién prueba lo que entra; decide qué se puede prometer

	SinConexion bool // desde esta instalación todavía no se puede conectar ninguna máquina de pruebas
}

// loadStatus pide `folders` y `verify_status` a jigd; se guarda unos segundos porque la franja se sondea.
func (s *Server) loadStatus(ctx context.Context, p store.Project) (Status, error) {
	return memo(s.cache, "status:"+scopeKey(ctx, p), 3*time.Second, func() (Status, error) {
		f, err := s.jd.Folders(ctx, p.JigdProject)
		if err != nil {
			return Status{}, err
		}
		st := Status{SinConexion: s.jigAccess().unreachable(), Tip: f.Tip, Unverified: f.Trunk.Unverified, Verifying: f.Trunk.Verifying, Busy: f.Busy(), Folders: f.Folders, Reverts: map[uint64]uint64{}, ByVerifier: map[uint64]bool{}}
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
		s.overlayTrunk(ctx, p, &st) // en otro tronco la punta y el verde son los suyos (code_troncos.go)
		// El verificador puede no estar activo; sin él no hay reversiones que mostrar.
		v, err := s.jd.VerifyStatus(ctx, p.JigdProject)
		st.Prueba = jigd.QuienPrueba(ctx, v, err, runners.TestersOf(s.q), p.ID)
		if err == nil {
			st.VerifyOn = v.Enabled
			st.Held = len(v.Held)
			st.VerifyMode = v.Mode
			for _, r := range v.Reverts {
				st.Reverts[r.Tx] = r.RevertTx
				st.ByVerifier[r.RevertTx] = s.byVerifier(ctx, p, r.RevertTx)
			}
		}
		if jigd.TrunkOf(ctx) == "" {
			s.effectiveReverts(ctx, p, &st)
		}
		return st, nil
	})
}

// effectiveReverts deja en st lo que hay revertido de verdad según el índice del tronco: también lo deshecho a mano, y sin lo
// que volvió al revertirse su reversión.
func (s *Server) effectiveReverts(ctx context.Context, p store.Project, st *Status) {
	s.refreshInline(ctx, p, st.Tip)
	rows, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: 1})
	if err != nil {
		slog.Warn("web: no se pudieron leer las reversiones del índice", "error", err)
		return
	}
	st.apply(deployments.Effective(rows))
}

// apply pone sobre lo que dijo el verificador el estado efectivo de las reversiones (deployments.Effective).
func (st *Status) apply(by map[uint64]uint64, restored map[uint64]bool) {
	maps.Copy(st.Reverts, by)
	for tx := range restored {
		delete(st.Reverts, tx)
	}
	st.Restored = restored
}

// byVerifier pregunta por la ficha de una reversión, que no cambia. Si no se puede leer, no se atribuye a nadie.
func (s *Server) byVerifier(ctx context.Context, p store.Project, revertTx uint64) bool {
	ok, err := memo(s.cache, fmt.Sprintf("verificador:%s:%d", scopeKey(ctx, p), revertTx), forever, func() (bool, error) {
		show, err := s.jd.Show(ctx, p.JigdProject, revertTx)
		return show.ByVerifier(), err
	})
	return err == nil && ok
}

// sinRunner: nadie va a probar lo que entra porque no hay ningún runner. Con la verificación apagada conectar uno no arregla nada.
func (st Status) sinRunner() bool { return st.Prueba == jigd.PruebasNadie && st.VerifyOn }

// pendienteSinRunner: además queda algo sin cubrir (o no hay @verde), así que el verde que haya no habla de la punta.
func (st Status) pendienteSinRunner() bool {
	return st.sinRunner() && (st.Green == 0 || st.Unverified > 0)
}

// avisoSinRunner es la frase de sinRunner: no habla de conectar un runner donde no se puede.
func (st Status) avisoSinRunner() string {
	if st.SinConexion {
		return jigd.SinMaquinas
	}
	return jigd.SinRunner
}

// porQueSigueSinProbar explica un @N sin cubrir. Solo con PruebasSolas está en cola: en lo demás no hay turno que esperar.
func (st Status) porQueSigueSinProbar() string {
	switch {
	case st.sinRunner():
		return st.avisoSinRunner()
	case st.Prueba == jigd.PruebasNadie:
		return jigd.SinVerificacion
	case st.Prueba == jigd.PruebasAlConectar:
		return "Sin probar. " + jigd.ProbaraAlConectar
	case st.Prueba == jigd.PruebasAMano:
		return "Sin probar: se prueba cuando alguien lo pide."
	case st.Prueba == jigd.PruebasSolas:
		return "En cola: todavía no le ha tocado probarse."
	}
	return "Entró al tronco sin probar."
}

// TxState dice dónde está un @N respecto al verde.
type TxState struct {
	Kind   string // probado, sin-probar, revertido, reversion, importado
	Label  string
	Detail string
}

func (st Status) stateOf(r jigd.Record) TxState {
	switch {
	case r.Kind.Type == "revert" && r.Kind.Of != nil:
		detail := "" // a mano, la etiqueta y el apartado «Deshace» ya lo dicen
		if st.ByVerifier[r.Tx] {
			detail = "El servidor revirtió ese cambio al buscar al culpable."
		}
		return TxState{Kind: "reversion", Label: fmt.Sprintf("reversión de @%d", *r.Kind.Of), Detail: detail}
	case st.Reverts[r.Tx] != 0:
		detail := fmt.Sprintf("Se deshizo con @%d.", st.Reverts[r.Tx])
		if st.ByVerifier[st.Reverts[r.Tx]] {
			detail = "Las pruebas fallaron y el servidor lo revirtió."
		}
		return TxState{Kind: "revertido", Label: fmt.Sprintf("revertido en @%d", st.Reverts[r.Tx]), Detail: detail}
	case r.RevertedBy != nil && !st.Restored[r.Tx]:
		return TxState{Kind: "revertido", Label: fmt.Sprintf("revertido en @%d", *r.RevertedBy), Detail: fmt.Sprintf("Se deshizo con @%d.", *r.RevertedBy)}
	case st.GreenFull != 0 && r.Tx <= st.GreenFull:
		return TxState{Kind: "probado", Label: "probado", Detail: fmt.Sprintf("Cubierto por @verde-completo en @%d.", st.GreenFull)}
	case st.Green != 0 && r.Tx <= st.Green:
		return TxState{Kind: "probado", Label: "probado", Detail: fmt.Sprintf("Cubierto por @verde en @%d.", st.Green)}
	default:
		return TxState{Kind: "sin-probar", Label: "sin probar", Detail: st.porQueSigueSinProbar()}
	}
}

// TrunkRow es una fila de la lista del Tronco.
type TrunkRow struct {
	Tx       uint64
	Agent    string
	Model    string
	Motive   string
	Task     string
	Files    int
	At       time.Time
	State    TxState
	IsGreen  bool // @verde está aquí
	IsTip    bool
	RevertOf uint64
	Chain    string // cadena de reversión: «@30 → revertido por @34 → arreglado por @42» (vivo.go)
}

// TrunkPage es una página de la lista del Tronco.
type TrunkPage struct {
	Rows   []TrunkRow
	Total  int64
	NextTo uint64 // 0 si no hay más
	Agent  string
	Agents []string
	Stale  bool       // el índice va detrás de la punta
	X      TrunkExtra // etiquetas, comentarios y revisión de cada fila (conversation.go)
	// Vivo (tronco_vivo.go): páginas alineadas por rangos, banda del verde y filtros de tarea y ruta.
	Marks map[int]string // índice de fila -> marca previa: «pendiente» (sin probar) o «verde» (probado hasta aquí)
	Newer uint64         // @N final de la página más nueva (0 = la última); solo sin filtros
	Block string         // «@41 a @80»
	Tasks []Opt
	Task  string
	Path  string
	// PathCut: la ruta tiene más cambios de los que mira el filtro (trunkPathLimit).
	PathCut bool
}

const trunkPageSize = 40

// loadTrunkOnly lista el tronco desde el índice de la base (se pone al día antes si va detrás) y le pone el estado vivo. only limita a
// unos @N (el resultado de un filtro por etiqueta): nil no limita, vacío no deja pasar nada.
func (s *Server) loadTrunkOnly(ctx context.Context, p store.Project, st Status, to uint64, agent string, only []int64) (TrunkPage, error) {
	if s.refreshInline(ctx, p, st.Tip) {
		// índice al día
	}
	if to == 0 || to > st.Tip {
		to = st.Tip
	}
	var rows []store.TrunkIndex
	var err error
	// Sin filtros las páginas son bloques alineados a múltiplos de trunkPageSize: un bloque por debajo de la punta no cambia nunca.
	aligned := only == nil && agent == ""
	from := ((to-1)/trunkPageSize)*trunkPageSize + 1
	if aligned {
		rows, err = s.q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(from), Tx_2: int64(to)})
	} else if only != nil {
		rows, err = s.q.ListTrunkByTxs(ctx, store.ListTrunkByTxsParams{ProjectID: p.ID, Column2: only, Tx: int64(to), Limit: trunkPageSize + 1})
	} else if agent != "" {
		rows, err = s.q.ListTrunkByAgent(ctx, store.ListTrunkByAgentParams{ProjectID: p.ID, Tx: int64(to), Agent: agent, Limit: trunkPageSize + 1})
	} else {
		rows, err = s.q.ListTrunk(ctx, store.ListTrunkParams{ProjectID: p.ID, Tx: int64(to), Limit: trunkPageSize + 1})
	}
	if err != nil {
		return TrunkPage{}, err
	}
	page := TrunkPage{Agent: agent}
	if len(rows) > trunkPageSize {
		page.NextTo = uint64(rows[trunkPageSize-1].Tx) - 1
		rows = rows[:trunkPageSize]
	}
	if aligned {
		page.NextTo, page.Block = 0, fmt.Sprintf("@%d a @%d", from, to)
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
		rec := jigd.Record{Tx: uint64(r.Tx), Kind: jigd.Kind{Type: r.Kind}}
		if r.OfTx != nil {
			of := uint64(*r.OfTx)
			rec.Kind.Of = &of
		}
		row := TrunkRow{
			Tx: rec.Tx, Agent: r.Agent, Motive: r.Motive, Task: r.Task, Files: int(r.Files), At: r.LandedAt.Time,
			State: st.stateOf(rec), IsTip: rec.Tx == st.Tip, IsGreen: rec.Tx == st.Green,
		}
		if r.Model != nil {
			row.Model = *r.Model
		}
		if r.OfTx != nil {
			row.RevertOf = uint64(*r.OfTx)
		}
		page.Rows = append(page.Rows, row)
	}
	s.titleMotives(ctx, p.ID, motiveFields(page.Rows, trunkMotive)...)
	page.Total, _ = s.q.CountTrunk(ctx, p.ID)
	return page, nil
}

// refreshInline pone al día el índice si va detrás de la punta (las tandas son pequeñas). Devuelve si lo dejó al día.
func (s *Server) refreshInline(ctx context.Context, p store.Project, tip uint64) bool {
	state, err := s.q.GetIndexState(ctx, p.ID)
	if err == nil && uint64(state.IndexedTip) >= tip {
		return true
	}
	return s.refresh(ctx, p) == nil
}

// Change es todo lo que enseña la página de un cambio @N.
type Change struct {
	Show       jigd.Show
	State      TxState
	Notes      string // HTML ya seguro (markdown de la nota del agente)
	NotesRaw   string
	Zones      []ZoneRow       // zonas protegidas que tocó o por las que esperó (zonas.go)
	Approval   *ChangeApproval // la aprobación por la que entró, si la hubo
	RevertedBy uint64
	Verified   string
	Files      []jigd.Change
	Prev, Next uint64
	Tip        uint64
	LinksOut   []jigd.Link
	LinksIn    []jigd.Link
	// Autolinks son las referencias automáticas del proyecto (referencias.go).
	Autolinks []md.Autolink
}

func (s *Server) loadChange(ctx context.Context, p store.Project, st Status, tx uint64) (Change, error) {
	show, err := memo(s.cache, fmt.Sprintf("show:%s:%d", jigKey(p), tx), forever, func() (jigd.Show, error) {
		return s.jd.Show(ctx, p.JigdProject, tx)
	})
	if err != nil {
		return Change{}, err
	}
	files := show.Changes
	if show.Files > len(files) { // `show` corta la lista en 1000
		files, err = memo(s.cache, fmt.Sprintf("changes:%s:%d", jigKey(p), tx), forever, func() ([]jigd.Change, error) {
			return s.jd.AllChanges(ctx, p.JigdProject, show)
		})
		if err != nil {
			return Change{}, err
		}
	}
	show.ServerSaw.GraftedTo = s.graftedNow(ctx, p, tx, show.ServerSaw.GraftedTo)
	// En otro tronco no hay índice que diga qué sigue revertido: se sigue la cadena que da jig.
	if jigd.TrunkOf(ctx) != "" && show.RevertedBy != nil && !s.revertStands(ctx, p, *show.RevertedBy) {
		st.Reverts = maps.Clone(st.Reverts) // el mapa es el de la caché
		delete(st.Reverts, tx)
		st.Restored = map[uint64]bool{tx: true}
	}
	c := Change{Show: show, State: st.stateOf(show.Record), Files: files, Tip: st.Tip, LinksOut: show.LinkSet.Out, LinksIn: show.LinkSet.In}
	c.LinksOut, c.LinksIn = slices.Clone(c.LinksOut), slices.Clone(c.LinksIn) // lo de jig está en la caché
	link := func(l *jigd.Link) *string { return &l.Motive }
	s.titleMotives(ctx, p.ID, append(append(motiveFields(c.LinksOut, link), motiveFields(c.LinksIn, link)...), &c.Show.Motive)...)
	c.Autolinks = s.conv.Autolinks(ctx, p.ID)
	if show.AgentSays.Notes != nil && show.AgentSays.Notes.Text != "" {
		c.NotesRaw = show.AgentSays.Notes.Text
		if html, err := md.RenderAutolinked(ctx, []byte(c.NotesRaw), c.Autolinks); err == nil || errors.Is(err, md.ErrBusy) { // sin hueco llega en texto plano
			c.Notes = html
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
	if v, err := memo(s.cache, "policy:"+scopeKey(ctx, p), 30*time.Second, func() (jigd.ApprovalPolicy, error) { return s.jd.ApprovalPolicy(ctx, p.JigdProject) }); err == nil {
		pol = &v
	}
	c.Zones, c.Approval = zoneRows(show, pol)
	c.Verified = compactJSON(show.ServerSaw.Verified)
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

// ProjectRef agrupa lo que casi todas las páginas de un proyecto necesitan.
type ProjectRef struct {
	Org     store.Organization
	Project store.Project
	// Trunk es el tronco que se está mirando en Código, Tronco e Historia; "" es principal (code_troncos.go).
	Trunk string
}

// Base es la ruta del proyecto: /equipo/jig.
func (r ProjectRef) Base() string {
	return "/" + url.PathEscape(r.Org.Slug) + "/" + url.PathEscape(r.Project.Slug)
}
