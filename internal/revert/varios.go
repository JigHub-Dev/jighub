package revert

// Revertir varios @N de una vez (docs/CODIGO.md, «Revertir varios cambios»). jig no tiene una reversión múltiple ni ensaya una
// cadena: se revierten uno a uno, del más nuevo al más viejo, y la vista previa sale de ensayar cada uno sobre la punta de hoy.
// Por eso solo afirma lo que ese ensayo demuestra:
//
//   - Una ruta que no toca ningún elegido posterior: lo que dice jig vale tal cual.
//   - Una ruta que sí tocan, y después de ella solo la han tocado elegidos: entra limpia, porque al revertirlos antes la ruta
//     vuelve a estar como la dejó este @N (en la unión de tres vías, con la punta igual a la base se toma el otro lado).
//   - Una ruta que tocan elegidos posteriores y también otros: no se sabe hasta revertir los de encima, y se dice así.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxBatch es cuántos cambios se revierten como mucho de una vez.
const MaxBatch = 20

// maxSelection es lo más largo que se lee de una selección escrita.
const maxSelection = 1000

// OutOfTime es por qué se para un lote que no cupo en un envío: se sigue sin preguntar nada.
const OutOfTime = "Se acabó el tiempo de este envío: repite con la misma selección y sigue por donde iba."

// batchBudget es hasta cuándo se empiezan reversiones nuevas dentro de un envío: cada una puede compilar antes de entrar.
const batchBudget = 100 * time.Second

// Estado de cada @N de un lote. Los cinco primeros son de la vista previa; los demás, de lo que pasó al confirmar.
const (
	StepRevert   = "revert"    // se va a revertir
	StepAlready  = "already"   // ya está revertido: no se toca
	StepCancels  = "cancels"   // una reversión y lo que revirtió, elegidos los dos: no se toca ninguno
	StepPending  = "pending"   // su reversión espera una aprobación
	StepRefused  = "refused"   // no se puede revertir desde aquí
	StepReverted = "reverted"  // entró como New
	StepFailed   = "failed"    // jig no la entró: el lote se paró aquí
	StepWaiting  = "waiting"   // no se intentó: comparte archivos con uno que espera aprobación (By)
	StepNotTried = "not_tried" // no se intentó: el lote se paró antes
)

// Step es un @N de un lote.
type Step struct {
	Tx            uint64
	State         string
	Motive, Agent string
	Files         []jigd.RevertFile
	// Later son los cambios posteriores que tocan los mismos archivos y que este lote no revierte.
	Later []jigd.LaterChange
	// Shared son los elegidos posteriores que tocan los mismos archivos: se revierten antes.
	Shared []uint64
	// Clashes son los choques seguros; Unknown, las rutas de las que no se sabe hasta revertir Shared.
	Clashes []proposals.Clash
	Unknown []string
	Zones   []string
	// Waits es el @N posterior que se quedará esperando aprobación y del que este depende; 0 si ninguno.
	Waits uint64
	// Deletes son los archivos que quita su reversión; Mass, las cifras de jig si lo frena por grande.
	Deletes  []string
	Mass     *MassDelete
	By       uint64 // ya revertido: en cuál; se anulan: el otro; sin intentar: dónde se paró o a cuál espera
	New      uint64
	Approval string
	Note     string
	// said es Note en el idioma de quien lo lee (NoteIn); nil si no hay traducción.
	said func(context.Context) string
}

// NoteIn es Note en el idioma de ctx.
func (s Step) NoteIn(ctx context.Context) string {
	if s.said == nil {
		return s.Note
	}
	return s.said(ctx)
}

// say apunta la nota: en español, que es lo que lee la API, y con ello cómo se dice en la web.
func (s *Step) say(said func(context.Context) string) {
	s.Note, s.said = said(idioma.Con(context.Background(), "es")), said
}

// Batch es un lote: su vista previa o su resultado.
type Batch struct {
	Tip uint64
	// Trunk es el tronco del lote; "" es principal.
	Trunk string
	Steps []Step // del más nuevo al más viejo, que es el orden en que se revierten
}

// Count dice cuántos hay en ese estado.
func (b Batch) Count(state string) int {
	n := 0
	for _, s := range b.Steps {
		if s.State == state {
			n++
		}
	}
	return n
}

// Ready es cuántos se intentarían al confirmar.
func (b Batch) Ready() int {
	n := 0
	for _, s := range b.Steps {
		if s.State == StepRevert && s.Waits == 0 {
			n++
		}
	}
	return n
}

// Blocker dice por qué el lote no se puede confirmar; vacío si se puede.
func (b Batch) Blocker() string { return b.BlockerIn(idioma.Con(context.Background(), "es")) }

// BlockerIn es Blocker en el idioma de ctx.
func (b Batch) BlockerIn(ctx context.Context) string {
	for _, s := range b.Steps {
		if s.State == StepRefused {
			return textos.RevisionTroncoLoteNoDesdeAqui.T(ctx, s.Tx)
		}
	}
	for _, s := range b.Steps {
		if s.State == StepRevert && len(s.Clashes) > 0 {
			return textos.RevisionTroncoLoteChoca.T(ctx, s.Tx, s.Tx)
		}
	}
	if b.Ready() == 0 {
		if b.Count(StepPending) > 0 {
			return textos.RevisionTroncoLoteEsperando.T(ctx)
		}
		return textos.RevisionTroncoLoteNada.T(ctx)
	}
	return ""
}

// Deletes son los archivos que quita el lote, sin repetir.
func (b Batch) Deletes() []string {
	var out []string
	for _, s := range b.Steps {
		if s.State == StepRevert && s.Waits == 0 {
			out = append(out, s.Deletes...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Braked suma lo que jig frenaría por borrar mucho si no se confirma; nil si nada.
func (b Batch) Braked() *MassDeleteError {
	var out *MassDeleteError
	for _, s := range b.Steps {
		if s.State != StepRevert || s.Waits != 0 || s.Mass == nil {
			continue
		}
		if out == nil {
			out = &MassDeleteError{MassDelete: MassDelete{BaseFiles: s.Mass.BaseFiles, Limit: s.Mass.Limit}}
		}
		out.Txs = append(out.Txs, s.Tx)
		out.Deleted += s.Mass.Deleted
		out.Lost += s.Mass.Lost
	}
	return out
}

// Seen resume lo que enseñó una vista previa: si al confirmar sale otra cosa, se vuelve a enseñar.
func (b Batch) Seen() string {
	h := sha256.New()
	if b.Trunk != "" { // los mismos números en otro tronco son otros cambios
		fmt.Fprintf(h, "%q\n", b.Trunk)
	}
	for _, s := range b.Steps {
		fmt.Fprintf(h, "%d %s %d %v", s.Tx, s.State, s.Waits, s.Zones)
		for _, l := range s.Later {
			fmt.Fprintf(h, " l%d", l.Tx)
		}
		for _, c := range s.Clashes {
			fmt.Fprintf(h, " c%q", c.Path)
		}
		fmt.Fprintf(h, " u%q\n", s.Unknown)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// ErrChanged dice que el tronco cambió entre la vista previa y la confirmación: no se escribió nada.
var ErrChanged = &Error{Status: http.StatusConflict, Code: "preview_changed", said: textos.RevisionTroncoLoteCambio.T,
	Msg: textos.RevisionTroncoLoteCambio.En(idioma.ES)}

// CodeBlocked es el código de un lote que no se puede confirmar tal como está.
const CodeBlocked = "batch_blocked"

// ParseSelection lee «@12 @15, 20..23» (también «20-23») y devuelve los @N sin repetir, del más nuevo al más viejo.
func ParseSelection(in string) ([]uint64, error) {
	bad := func(said func(context.Context) string) ([]uint64, error) {
		return nil, says(http.StatusUnprocessableEntity, "invalid", said)
	}
	tooMany := func(ctx context.Context) string { return textos.RevisionTroncoSeleccionMaximo.T(ctx, MaxBatch) }
	if len(in) > maxSelection {
		return bad(textos.RevisionTroncoSeleccionLarga.T)
	}
	num := func(s string) (uint64, bool) {
		n, err := strconv.ParseUint(strings.TrimPrefix(s, "@"), 10, 64)
		return n, err == nil && n > 0
	}
	var out []uint64
	for _, part := range strings.FieldsFunc(in, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) {
		from, to, ranged := strings.Cut(part, "..")
		if !ranged {
			from, to, ranged = strings.Cut(part, "-")
		}
		if !ranged {
			to = from
		}
		a, okA := num(from)
		b, okB := num(to)
		if !okA || !okB {
			return bad(func(ctx context.Context) string { return textos.RevisionTroncoSeleccionNoSeEntiende.T(ctx, part) })
		}
		if a > b {
			a, b = b, a
		}
		if b-a >= MaxBatch {
			return bad(tooMany)
		}
		for i := range b - a + 1 {
			if n := a + i; !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		if len(out) > MaxBatch {
			return bad(tooMany)
		}
	}
	if len(out) == 0 {
		return bad(textos.RevisionTroncoSeleccionVacia.T)
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out, nil
}

// FormatSelection escribe la selección como la lee ParseSelection, del más viejo al más nuevo.
func FormatSelection(txs []uint64) string {
	sorted := slices.Sorted(slices.Values(txs))
	parts := make([]string, len(sorted))
	for i, tx := range sorted {
		parts[i] = "@" + strconv.FormatUint(tx, 10)
	}
	return strings.Join(parts, " ")
}

// records lee del tronco los registros que hagan falta, una vez cada uno.
type records struct {
	jd      *jigd.Client
	project string
	tip     uint64
	seen    map[uint64]jigd.Record
	// own son las reversiones (y reversiones de reversiones) de los cambios que se miran: lo de cada uno, no de otros.
	own map[uint64]bool
}

func (r *records) get(ctx context.Context, tx uint64) (jigd.Record, error) {
	if rec, ok := r.seen[tx]; ok {
		return rec, nil
	}
	log, err := r.jd.Log(ctx, r.project, tx, tx, 1)
	if err != nil {
		return jigd.Record{}, err
	}
	if len(log.Records) == 0 || log.Records[0].Tx != tx {
		return jigd.Record{}, says(http.StatusNotFound, "not_found", func(ctx context.Context) string { return textos.RevisionTroncoCambioNoExiste.T(ctx, tx) })
	}
	r.tip, r.seen[tx] = log.Tip, log.Records[0]
	return log.Records[0], nil
}

// undoneBy es el @N que tiene deshecho a rec; 0 si sigue en pie. Una reversión revertida no deshace nada.
func (r *records) undoneBy(ctx context.Context, rec jigd.Record) (uint64, error) {
	if rec.RevertedBy == nil {
		return 0, nil
	}
	first, x, live := *rec.RevertedBy, *rec.RevertedBy, true
	for range MaxBatch {
		if r.own != nil {
			r.own[x] = true
		}
		next, err := r.get(ctx, x)
		if err != nil {
			return 0, err
		}
		if next.RevertedBy == nil || *next.RevertedBy <= x {
			break
		}
		x, live = *next.RevertedBy, !live
	}
	if !live {
		return 0, nil
	}
	return first, nil
}

// waiting son las reversiones que ya esperan aprobación: @N revertido → aprobación.
func (s Service) waiting(ctx context.Context, project string) (map[uint64]string, error) {
	list, err := s.JD.Approvals(ctx, project)
	if err != nil {
		return nil, err
	}
	out := map[uint64]string{}
	for _, a := range list {
		if a.State != "pending" && a.State != "approved" {
			continue
		}
		if tx := a.RevertOf(); tx != 0 {
			out[tx] = a.ID
		}
	}
	return out, nil
}

// PreviewMany dice qué haría revertir txs (como los da ParseSelection), sin escribir nada.
func (s Service) PreviewMany(ctx context.Context, p store.Project, txs []uint64, u store.User) (Batch, error) {
	ctx = signed(s.on(ctx), u)
	project := p.JigdProject
	rs := &records{jd: s.JD, project: project, seen: map[uint64]jigd.Record{}, own: map[uint64]bool{}}
	b := Batch{Trunk: s.Trunk, Steps: make([]Step, len(txs))}
	at := make(map[uint64]int, len(txs))
	for i, tx := range txs {
		rec, err := rs.get(ctx, tx)
		if err != nil {
			return Batch{}, err
		}
		at[tx], b.Steps[i] = i, Step{Tx: tx, State: StepRevert, Motive: rec.Motive, Agent: rec.Agent}
	}
	pending, err := s.waiting(ctx, project)
	if err != nil {
		return Batch{}, err
	}

	// Lo que se sabe sin ensayar.
	for i := range b.Steps {
		st := &b.Steps[i]
		if st.State != StepRevert {
			continue
		}
		rec := rs.seen[st.Tx]
		if rec.Parent == 0 || rec.Kind.Type == "import" || rec.Kind.Type == "origin" {
			st.State = StepRefused
			st.say(textos.RevisionTroncoRevertirPrimerCambio.T)
			continue
		}
		if of := rec.Kind.Of; rec.Kind.Type == "revert" && of != nil && rec.RevertedBy == nil {
			if j, chosen := at[*of]; chosen {
				if by := rs.seen[*of].RevertedBy; by != nil && *by == st.Tx {
					st.State, st.By = StepCancels, *of
					b.Steps[j].State, b.Steps[j].By = StepCancels, st.Tx
					continue
				}
			}
		}
		by, err := rs.undoneBy(ctx, rec)
		if err != nil {
			return Batch{}, err
		}
		if by != 0 {
			st.State, st.By = StepAlready, by
			continue
		}
		if id, ok := pending[st.Tx]; ok {
			st.State, st.Approval = StepPending, id
		}
	}
	b.Tip = rs.tip

	// El ensayo de cada uno, del más nuevo al más viejo: cada uno ya sabe cuáles de encima se revierten.
	for i := range b.Steps {
		st := &b.Steps[i]
		if st.State != StepRevert && st.State != StepPending {
			continue
		}
		if st.State == StepRevert && s.Trunk == "" { // la revisión exigida es de principal
			var review *jigd.ReviewError
			switch err := s.JD.CheckRevert(ctx, project, st.Tx); {
			case errors.As(err, &review):
				st.State, st.Note = StepRefused, review.UserMessage()
				continue
			case err != nil:
				return Batch{}, err
			}
		}
		r, mass, err := s.rehearse(ctx, project, Plan{Tx: st.Tx}, u)
		if err != nil {
			var je *jigd.Error
			if errors.As(err, &je) && (je.Code == "InvalidArgument" || je.Code == "BlockedPath" || je.Code == "CaseCollision") {
				st.State = StepRefused
				st.say(func(ctx context.Context) string {
					return textos.RevisionTroncoJigRechazoReversion.T(ctx, motivo.Limpio(je.Message))
				})
				continue
			}
			return Batch{}, err
		}
		b.Tip = max(b.Tip, r.Tip)
		st.Files, st.Zones, st.Mass = r.Files, r.Zones, mass
		if st.State == StepPending {
			continue
		}
		above, others := map[string]bool{}, map[string]bool{}
		for _, l := range r.Later {
			j, chosen := at[l.Tx]
			if chosen && b.Steps[j].State == StepRevert {
				st.Shared = append(st.Shared, l.Tx)
				for _, path := range l.Paths {
					above[path] = true
				}
				continue
			}
			// Lo ya deshecho y lo que lo deshizo, sumados, no cambian nada: no son «de otros».
			if chosen && (b.Steps[j].State == StepAlready || b.Steps[j].State == StepCancels) || !chosen && rs.own[l.Tx] {
				continue
			}
			st.Later = append(st.Later, l)
			for _, path := range l.Paths {
				others[path] = true
			}
		}
		for _, f := range r.Files {
			if above[f.Path] && others[f.Path] {
				st.Unknown = append(st.Unknown, f.Path)
			}
		}
		if !r.Clean && len(r.Conflicts) == 0 {
			return Batch{}, errors.New("jigd dice que la reversión choca y no dice en qué archivos") // idioma: no (fallo de jig, va al registro)
		}
		certain := slices.DeleteFunc(slices.Clone(r.Conflicts), func(c jigd.Conflict) bool { return above[c.Path] })
		st.Clashes = clashes(certain)
		if r.NothingToLand && len(st.Shared) == 0 {
			st.State = StepAlready
			continue
		}
		if st.Deletes, err = s.deletes(ctx, project, st.Tx, r.Files, st.Later); err != nil {
			return Batch{}, err
		}
	}

	// Lo que dependerá de una aprobación: lo que comparte archivos con uno retenido, o que una zona retendrá, no se intentará.
	held := map[string]uint64{}
	for i := range b.Steps {
		st := &b.Steps[i]
		if st.State != StepRevert && st.State != StepPending {
			continue
		}
		by := heldBy(held, st.Files)
		if st.State == StepRevert && by != 0 {
			// De lo que está retenido no se puede decir nada hasta que se apruebe: el ensayo se hizo sin ello.
			st.Waits = by
			st.Clashes = slices.DeleteFunc(st.Clashes, func(c proposals.Clash) bool { return held[c.Path] != 0 })
			st.Unknown = slices.DeleteFunc(st.Unknown, func(path string) bool { return held[path] != 0 })
		}
		if by == 0 && (st.State == StepPending || len(st.Zones) > 0) {
			by = st.Tx
		}
		hold(held, st.Files, by)
	}
	return b, nil
}

func heldBy(held map[string]uint64, files []jigd.RevertFile) uint64 {
	for _, f := range files {
		if by := held[f.Path]; by != 0 {
			return by
		}
	}
	return 0
}

// hold apunta que las rutas de files quedan a la espera de by; con by 0 no hace nada.
func hold(held map[string]uint64, files []jigd.RevertFile, by uint64) {
	if by == 0 {
		return
	}
	for _, f := range files {
		held[f.Path] = by
	}
}

// ManyInput es una confirmación de lote.
type ManyInput struct {
	Txs    []uint64
	Reason string
	// Key identifica el envío, como en Apply; Seen, la vista previa que se confirma (vacío: no se compara).
	Key, Seen string
	// AllowMassDelete confirma que se borre mucho; sin él, si jig lo fuera a frenar no se empieza el lote.
	AllowMassDelete bool
	// Charge gasta un guardado del cupo de quien revierte; con false no se empieza otro. nil: sin cupo aparte.
	Charge func() bool
	// Done se llama tras cada reversión que jig aceptó (entró o quedó retenida), antes de seguir con la siguiente.
	Done func(Step)
	// Before se llama antes de pedirle a jig cada reversión; con error no se intenta y el lote se para ahí.
	Before func(Step) error
	// Budget es hasta cuándo se empiezan reversiones nuevas; 0: batchBudget.
	Budget time.Duration
}

// ApplyMany revierte el lote del más nuevo al más viejo y se para en el primero que jig no entre: lo que ya entró se queda, y la
// respuesta dice de cada @N qué pasó. Repetido, lo ya revertido no se vuelve a tocar. Con error no se escribió nada.
func (s Service) ApplyMany(ctx context.Context, p store.Project, u store.User, in ManyInput) (Batch, error) {
	b, err := s.PreviewMany(ctx, p, in.Txs, u)
	if err != nil {
		return Batch{}, err
	}
	if in.Seen != "" && in.Seen != b.Seen() {
		return b, ErrChanged
	}
	if b.Blocker() != "" {
		return b, says(http.StatusConflict, CodeBlocked, func(ctx context.Context) string {
			return textos.RevisionTroncoLoteNoSeRevirtio.T(ctx, b.BlockerIn(ctx))
		})
	}
	if mass := b.Braked(); mass != nil && !in.AllowMassDelete {
		return b, mass
	}
	return s.applyBatch(ctx, p, u, b, in), nil
}

// applyBatch entra los pasos de una vista previa que ya se comprobó.
func (s Service) applyBatch(ctx context.Context, p store.Project, u store.User, b Batch, in ManyInput) Batch {
	ctx = context.WithoutCancel(ctx) // empezado el lote, se termina aunque quien lo pidió se vaya
	start := time.Now()
	held := map[string]uint64{}
	var stopped uint64
	var why func(context.Context) string
	for i := range b.Steps {
		st := &b.Steps[i]
		switch st.State {
		case StepPending:
			hold(held, st.Files, st.Tx)
			continue
		case StepRevert:
		default:
			continue
		}
		if stopped == 0 {
			if by := heldBy(held, st.Files); by != 0 {
				st.State, st.By = StepWaiting, by
				hold(held, st.Files, by)
				continue
			}
			switch {
			case time.Since(start) > cmp.Or(in.Budget, batchBudget):
				stopped, why = st.Tx, textos.RevisionTroncoLoteSinTiempo.T
			case in.Charge != nil && !in.Charge():
				stopped, why = st.Tx, textos.RevisionTroncoLoteDemasiados.T
			}
		}
		if stopped != 0 {
			st.State, st.By = StepNotTried, stopped
			if why != nil {
				st.say(why)
			}
			continue
		}
		if in.Before != nil {
			if err := in.Before(*st); err != nil {
				stopped, why = st.Tx, failure(ctx, err)
				st.State, st.By = StepNotTried, stopped
				st.say(why)
				continue
			}
		}
		out, err := s.Apply(ctx, p, Plan{Tx: st.Tx}, u, in.Reason, in.Key, in.AllowMassDelete)
		var own *Error
		switch {
		case errors.As(err, &own) && own.Code == CodeNothing:
			st.State = StepAlready
		case err != nil:
			st.State, stopped = StepFailed, st.Tx
			st.say(failure(ctx, err))
			if own != nil && own.person { // a la persona hay que pedirle todos los que quedan, no solo este
				var left []uint64
				for _, x := range b.Steps[i:] {
					if x.State == StepRevert || x.Tx == st.Tx {
						left = append(left, x.Tx)
					}
				}
				st.Note, st.said = askPerson(own.ask, p.Slug, s.Trunk, left).Msg, nil
			}
		case out.Pending:
			st.State, st.Approval = StepPending, out.Approval
			hold(held, st.Files, st.Tx)
		default:
			st.State, st.New = StepReverted, out.Tx
		}
		if (st.State == StepReverted || st.State == StepPending) && in.Done != nil {
			in.Done(*st)
		}
	}
	return b
}

// failure es lo que se le dice a la persona de una reversión que no entró.
func failure(ctx context.Context, err error) func(context.Context) string {
	if e := Explain(err); e != nil {
		return e.MsgIn
	}
	slog.ErrorContext(ctx, "no se pudo revertir dentro de un lote", "error", err)
	return textos.RevisionTroncoReversionSinRespuesta.T
}
