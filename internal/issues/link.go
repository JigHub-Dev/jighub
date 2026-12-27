package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Enlace con jig. Un land dice `fixes #12` (o `closes`, `resolves`, `corrige`, `cierra`, `resuelve`, `arregla`) en su motivo
// o sus notas. Cuándo se cierra el issue se decide UNA VEZ, al entrar el @N, según quién prueba el proyecto del land
// (jigd.QuienPrueba), queda apuntado en el vínculo y no cambia: si las pruebas corren solas (ahora, o cuando vuelva la máquina),
// cuando @verde cubre el @N, aunque después se apaguen o la máquina no vuelva (entonces lo cierra una persona); si solo se corren
// a mano o no las corre nadie, al entrar; si no se pudo saber, se decide en la pasada siguiente. Los vínculos anteriores a esta
// regla esperan @verde. Si el @N se revierte, el issue se reabre con un evento en su línea de tiempo; si el
// arreglo se repone (repuesto.go), sigue o vuelve a estar cerrado. Un `jig reapply @N`
// escribe otro land con el mismo motivo, que se decide de nuevo (salvo lo que escribió jighub: su marca ya está usada). La reversión también reabre lo que una persona cerró sin esperar
// las pruebas (CloseWithoutTests), salvo que después se haya reabierto y vuelto a cerrar.
//
// Entre proyectos: `fixes otro#12` o `fixes org/otro#12` en un land del proyecto A cierra el #12 del proyecto `otro` con la
// decisión tomada con las pruebas de A, y lo reabre si se revierte. El destino tiene que ser un proyecto de la misma organización
// (no hay cierres entre organizaciones) y no estar archivado. Quien firma el land tiene que ser una cuenta de jighub con
// permiso de entrar cambios en el destino; un agente de jig sin cuenta (no hay identidad cuyo permiso comprobar) o una cuenta
// sin él (un colaborador externo de A, por ejemplo) dejan solo una referencia (Service.MayCloseFrom). El cierre queda a la vista en la línea de tiempo del issue destino, con enlace al land de origen
// (quien no lee A ve «un cambio de otro proyecto»), y se deshace reabriéndolo.

const itemPat = `(?:[\w.-]+/)?[\w.-]*#\d+`

var fixRe = regexp.MustCompile(`(?i)\b(?:fix(?:e[sd])?|close[sd]?|resolve[sd]?|corrige[n]?|corregid[oa]s?|cierra[n]?|cerrad[oa]s?|resuelve[n]?|arregla[n]?|arreglad[oa]s?)\b(?:[ \t]*:[ \t]*|[ \t]+)((?:` + itemPat + `)(?:[ \t]*(?:,|y|and|&)[ \t]*(?:` + itemPat + `))*)`)
var itemRe = regexp.MustCompile(`(?:([\w.-]+)/)?([\w.-]*)#(\d+)`)

// SinCierres quita de text las palabras de cierre y deja las menciones: `fixes #5` queda en `#5`.
func SinCierres(text string) string { return fixRe.ReplaceAllString(text, "$1") }

// foreignRe es `org/proyecto#N` u `org/proyecto@N`: Mentions no da los de otra organización, que se citan pero no se cierran.
var foreignRe = regexp.MustCompile(`[\w.-]+/[\w.-]+[#@]\d`)

// Mention es un `#N` encontrado en un texto de jig.
type Mention struct {
	Number  int
	Fixes   bool
	Project string // slug de otro proyecto de la organización (`otro#12`, `org/otro#12`); vacío: el mismo proyecto
}

// Antes son los nombres de antes de la organización y del proyecto del texto: siguen nombrándolos.
type Antes struct{ Orgs, Slugs []string }

// formerNames son los Antes de p. Sin un `#` en los textos no hace falta preguntar.
func (s *Service) formerNames(ctx context.Context, p conv.Project, texts ...string) (Antes, error) {
	return formerNames(ctx, s.q, p, texts...)
}

func formerNames(ctx context.Context, q store.Querier, p conv.Project, texts ...string) (Antes, error) {
	var old Antes
	if !slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(t, "#") }) {
		return old, nil
	}
	var err error
	if old.Orgs, err = antes.OrgSlugs(ctx, q, p.OrgID, p.OrgSlug); err != nil {
		return old, err
	}
	old.Slugs, err = q.ListFormerProjectSlugs(rls.WithOrg(ctx, p.OrgID), store.ListFormerProjectSlugsParams{OrgID: p.OrgID, ProjectID: p.ID})
	return old, err
}

// Mentions saca de un texto los `#N`, marcando los que aparecen tras una palabra de cierre. `slug` y `org` son el proyecto y la
// organización del texto: `proyecto#N` y `org/proyecto#N` nombran otro proyecto (Mention.Project), salvo que sean el propio. Una
// organización que no es la propia no se enlaza nunca. Que el proyecto exista y se pueda tocar lo decide quien llama. viejos
// son los nombres de antes (Antes), que cuentan como los de ahora.
func Mentions(text, slug, org string, viejos ...Antes) []Mention {
	var old Antes
	for _, v := range viejos {
		old.Orgs, old.Slugs = append(old.Orgs, v.Orgs...), append(old.Slugs, v.Slugs...)
	}
	type key struct {
		project string
		n       int
	}
	norm := func(o, p, num string) (key, bool) {
		if o != "" && o != org && !slices.Contains(old.Orgs, o) {
			return key{}, false
		}
		if o != "" && p == "" {
			return key{}, false // `org/#12`
		}
		n, err := strconv.Atoi(num)
		if err != nil || n <= 0 {
			return key{}, false
		}
		if p == slug || slices.Contains(old.Slugs, p) {
			p = ""
		}
		return key{p, n}, true
	}
	fixes := map[key]bool{}
	for _, m := range fixRe.FindAllStringSubmatch(text, -1) {
		for _, x := range itemRe.FindAllStringSubmatch(m[1], -1) {
			if k, ok := norm(x[1], x[2], x[3]); ok {
				fixes[k] = true
			}
		}
	}
	var out []Mention
	seen := map[key]bool{}
	for _, x := range itemRe.FindAllStringSubmatch(text, -1) {
		k, ok := norm(x[1], x[2], x[3])
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, Mention{Number: k.n, Fixes: fixes[k], Project: k.project})
	}
	return out
}

// Verde es lo que Reconcile necesita saber del verificador de jig.
type Verde struct {
	// Pruebas es quién prueba ahora lo que entra (jigd.QuienPrueba): decide solo los vínculos sin decidir. El cero es «no se sabe».
	Pruebas jigd.Pruebas
	// Green es el último @N cubierto por @verde (nil: ninguno todavía).
	Green *uint64
	// Tip es la punta del tronco.
	Tip uint64
}

// Cuándo cierra un `fixes`, apuntado en cada vínculo (issue_land_links.close_when).
const (
	CierraAlEntrar   = "entrar"
	CierraConVerde   = "verde"
	CierraPrevio     = "previo" // anterior a la decisión por vínculo: espera @verde
	CierraSinDecidir = "sin_decidir"
)

// EsperaVerde dice si ese vínculo se cierra cuando @verde cubra su @N.
func EsperaVerde(closeWhen string) bool {
	return closeWhen == CierraConVerde || closeWhen == CierraPrevio
}

func decide(quien jigd.Pruebas) string {
	switch quien {
	case jigd.PruebasSolas, jigd.PruebasAlConectar:
		return CierraConVerde
	case jigd.PruebasAMano, jigd.PruebasNadie:
		return CierraAlEntrar
	}
	return CierraSinDecidir
}

// Reconcile pone al día el enlace entre issues y lands: lee los lands nuevos del índice del tronco (que ya debe estar al día),
// cierra los issues de los `fixes #N` a los que ya les toca, reabre los de los que se revirtieron y vuelve a cerrar los repuestos.
func (s *Service) Reconcile(ctx context.Context, proj store.Project, p conv.Project, v Verde) error {
	when := decide(v.Pruebas)
	if err := s.scan(ctx, proj, p, when); err != nil {
		return err
	}
	if when != CierraSinDecidir {
		if err := s.q.DecideFixLinks(ctx, store.DecideFixLinksParams{ProjectID: p.ID, CloseWhen: when}); err != nil {
			return err
		}
	}
	green := uint64(0)
	if v.Green != nil {
		green = *v.Green
	}
	notices, err := s.restoreReverted(ctx, p)
	if err == nil {
		err = s.closePending(ctx, p, green)
	}
	s.tellHolders(ctx, notices)
	if err != nil {
		return err
	}
	return s.reopenReverted(ctx, p)
}

// errIlegible: jig no dio a leer un cambio (sus notas, o lo que hace falta para saber si es suyo).
var errIlegible = errors.New("jig no dejó leer el cambio")

const (
	rereadPerPass = 3 // apartados que se vuelven a mirar en cada pasada
	unreadPerPass = 3 // con tantos nuevos sin leer, jig no está para leer: la pasada lo deja
)

// reread vuelve a mirar, enteros, algunos de los cambios apartados.
func (s *Service) reread(ctx context.Context, proj store.Project, p conv.Project, when string) error {
	unread, err := s.q.ListUnreadIssueScan(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	for _, tx := range unread[:min(len(unread), rereadPerPass)] {
		r, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: tx})
		if err == nil {
			err = s.scanLand(ctx, proj, p, r, when)
		} else if errors.Is(err, pgx.ErrNoRows) {
			err = nil // ya no está en el índice: no queda qué leer
		}
		switch {
		case errors.Is(err, errIlegible), errors.Is(err, errSinDecidir):
			err = s.q.DeferIssueScan(ctx, store.DeferIssueScanParams{ProjectID: p.ID, Tx: tx})
		case err == nil:
			err = s.q.DoneIssueScan(ctx, store.DoneIssueScanParams{ProjectID: p.ID, Tx: tx})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// scan lee los lands que el índice tiene y todavía no se han mirado, y registra sus `#N`. El que jig no da a leer queda apartado
// (issue_scan_state.unread) y no detiene a los de detrás.
func (s *Service) scan(ctx context.Context, proj store.Project, p conv.Project, when string) error {
	if err := s.reread(ctx, proj, p, when); err != nil {
		return err
	}
	idx, err := s.q.TrunkTip(ctx, p.ID)
	if err != nil {
		return err
	}
	from, err := s.q.GetIssueScanState(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Todavía no hay issues propios, pero un land de este proyecto puede cerrar uno de otro (`fixes otro#12`): el escaneo
		// arranca aquí, en la punta de ahora, y un land anterior no cierra nada (como con el primer issue de un proyecto).
		return s.q.SetIssueScanState(ctx, store.SetIssueScanStateParams{ProjectID: p.ID, ScannedTx: idx})
	} else if err != nil {
		return err
	}
	if idx <= from {
		return nil
	}
	// El índice guarda antes los más nuevos y luego rellena lo que falta: indexed es hasta dónde no le queda nada.
	var indexed int64
	if state, err := s.q.GetIndexState(ctx, p.ID); err == nil {
		indexed = state.IndexedTip
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	unread := 0
	for from < idx && unread < unreadPerPass {
		rows, err := s.q.TrunkRange(ctx, store.TrunkRangeParams{ProjectID: p.ID, Tx: from, Tx_2: idx, Limit: 200})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		gap := false
		for _, r := range rows {
			// Un salto por encima de indexed es un hueco que todavía se está rellenando: no se pasa de largo.
			if gap = r.Tx > max(from, indexed)+1; gap {
				break
			}
			err := s.scanLand(ctx, proj, p, r, when)
			if errors.Is(err, errSinDecidir) {
				return s.q.SetIssueScanState(ctx, store.SetIssueScanStateParams{ProjectID: p.ID, ScannedTx: from})
			} else if errors.Is(err, errIlegible) {
				slog.Warn("issues: un cambio queda sin leer y se volverá a mirar", "proyecto", p.Slug, "tx", r.Tx, "error", err)
				if err := s.q.DeferIssueScan(ctx, store.DeferIssueScanParams{ProjectID: p.ID, Tx: r.Tx}); err != nil {
					return err
				}
				unread++
			} else if err != nil {
				return err
			}
			from = r.Tx
			if unread == unreadPerPass {
				break
			}
		}
		if err := s.q.SetIssueScanState(ctx, store.SetIssueScanStateParams{ProjectID: p.ID, ScannedTx: from}); err != nil {
			return err
		}
		if gap {
			break
		}
	}
	return nil
}

func (s *Service) scanLand(ctx context.Context, proj store.Project, p conv.Project, r store.TrunkIndex, when string) error {
	if r.Kind != "land" {
		return nil
	}
	text := r.Motive
	if r.HasNotes && s.Notes != nil {
		notes, err := s.Notes(ctx, proj.JigdProject, uint64(r.Tx))
		if err != nil { // pueden traer un `fixes`: sin ellas no se lee nada del cambio
			return fmt.Errorf("%w: notas: %w", errIlegible, err)
		}
		text += "\n\n" + notes
	}
	confirmed, fromJighub, err := s.marked(ctx, proj, r)
	if err != nil {
		return err
	}
	type target struct {
		project uuid.UUID
		n       int
	}
	found := map[target]string{} // destino -> rel
	old, err := s.formerNames(ctx, p, text, r.Task)
	if err != nil {
		return err
	}
	mentions := Mentions(text, p.Slug, p.OrgSlug, old)
	// `jig start "arregla #12"`: el land salió de ese issue, pero no lo cierra por sí solo.
	task := Mentions(r.Task, p.Slug, p.OrgSlug, old)
	if len(mentions)+len(task)+len(confirmed) == 0 && !foreignRe.MatchString(text) {
		return nil
	}
	for i, m := range append(mentions, task...) {
		tp, ok, err := s.targetProject(ctx, p, m.Project)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		k := target{tp.ID, m.Number}
		if _, had := found[k]; had && i >= len(mentions) {
			continue
		} else if !had { // `otro#3` y su nombre de antes son el mismo: el segundo no quita el `fixes` del primero
			found[k] = "refs"
		}
		if m.Fixes && i < len(mentions) && !fromJighub { // en lo que escribe jighub el texto no cierra
			found[k] = "fixes"
		}
	}
	for _, c := range confirmed {
		found[target{c.Project, c.Number}] = "fixes"
	}
	for t, rel := range found {
		var ok bool
		if r.LandedAt.Valid {
			ok, err = s.q.IssueExistedAt(ctx, store.IssueExistedAtParams{ProjectID: t.project, Number: int32(t.n), CreatedAt: r.LandedAt})
		} else {
			ok, err = s.q.IssueExists(ctx, store.IssueExistsParams{ProjectID: t.project, Number: int32(t.n)})
		}
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		// Con los issues apagados el land no los toca ni deja enlace (docs/diseno/secciones-del-proyecto.md).
		if off, err := s.issuesOff(ctx, t.project); err != nil {
			return err
		} else if off {
			continue
		}
		why := ""
		if rel == "fixes" {
			// Transferido antes de leer este land: el `fixes` va al issue donde está hoy, y el permiso se mira allí.
			mv, moved, err := s.MovedTo(ctx, t.project, t.n)
			if err != nil {
				return err
			}
			if moved {
				t.project, t.n = mv.ToProjectID, mv.ToNumber
				if off, err := s.issuesOff(ctx, t.project); err != nil {
					return err
				} else if off {
					continue
				}
			}
			may, err := s.mayClose(ctx, p.ID, uint64(r.Tx), t.project)
			if err != nil {
				return err
			}
			if may == no {
				rel, why = "refs", SinPermiso
			} else if may == unproven {
				rel, why = "refs", DeGit
			}
		}
		if err := s.q.InsertIssueLandLink(ctx, store.InsertIssueLandLinkParams{ProjectID: p.ID, IssueProjectID: t.project, IssueNumber: int32(t.n), Tx: r.Tx, Rel: rel, CloseWhen: when, NotClosed: why}); err != nil {
			return err
		}
	}
	// Las referencias cruzadas de la conversación (#12 ↔ @N en los dos sentidos) salen del mismo texto.
	err = s.conv.SyncSourceRefs(ctx, conv.Subject{Project: p, Kind: "land", Key: strconv.FormatInt(r.Tx, 10)}, text)
	if errors.Is(err, md.ErrUnavailable) {
		// Un motivo o unas notas que no se leen no detienen el cierre de issues de los cambios que vienen detrás; las referencias
		// cruzadas se vuelven a intentar cuando alguien abre el cambio.
		slog.Warn("issues: referencias de un cambio sin registrar", "proyecto", p.Slug, "tx", r.Tx, "error", err)
		return nil
	}
	return err
}

// Un `fixes` es una propuesta de quien escribe el texto, no una orden: vale el permiso de quien entró el cambio.
type verdict int

const (
	unknownYet verdict = iota // todavía no consta de qué cuenta es el cambio
	yes
	no
	unproven // commit de git sin quien lo una
)

// esperaAutoria es cuánto se espera a saber de quién es un cambio antes de dejar su `fixes` en mención: lo que entra jighub
// (unir, editar en la web) lo anota justo después de que jig lo entre.
const esperaAutoria = 5 * time.Minute

// mayClose dice si el land @tx de este proyecto puede cerrar issues de target: hace falta saber qué cuenta lo entró (en lo que
// escribe jighub, quien unió; si no, internal/autoria, nunca el nombre que declara jig) y que esa cuenta pueda allí.
//
// Fuera de su proyecto tiene que constar además que podía cerrar allí con el acceso con que unió, no solo con su cuenta: un token
// limitado a un proyecto no cierra en otro. Solo consta de lo confirmado al unir (change_marks.closes), que se mira contra el
// token; de un motivo suelto no se sabe con qué acceso entró, y queda la cita.
func (s *Service) mayClose(ctx context.Context, project uuid.UUID, tx uint64, target uuid.UUID) (verdict, error) {
	var who *uuid.UUID
	mark, err := s.q.ChangeMarkByTx(ctx, store.ChangeMarkByTxParams{ProjectID: project, Tx: int64(tx)})
	switch {
	case err == nil:
		who = mark.MergerID
		if target != project {
			var seen []Confirmado
			if err := json.Unmarshal(mark.Closes, &seen); err != nil {
				return unknownYet, err
			}
			if !slices.ContainsFunc(seen, func(c Confirmado) bool { return c.Project == target }) {
				return no, nil
			}
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return unknownYet, err
	case target != project:
		return no, nil
	default:
		c, err := autoria.DeCambio(ctx, s.q, project, tx)
		if err != nil {
			return unknownYet, err
		}
		if who = c.Unio; who == nil {
			if c.Fuente == "correo" {
				return unproven, nil
			}
			who = c.Autor
		}
	}
	if who == nil {
		return unknownYet, nil
	}
	u, err := s.q.GetUser(ctx, *who)
	if err != nil {
		return unknownYet, err
	}
	// Un fallo al comprobarlo no es un no: ni se deja en mención ni se reabre, se vuelve a mirar.
	may, err := s.mayCloseAs(ctx, u, target)
	if err != nil {
		return unknownYet, err
	}
	if may {
		return yes, nil
	}
	return no, nil
}

// mayCloseAs es MayCloseFrom; sin él, sí.
func (s *Service) mayCloseAs(ctx context.Context, account store.User, target uuid.UUID) (bool, error) {
	if s.MayCloseFrom == nil {
		return true, nil
	}
	return s.MayCloseFrom(ctx, account, target)
}

// closePending cierra los issues de los `fixes` pendientes a los que les toca: los de al entrar y los que esperaban @verde hasta
// `green`.
func (s *Service) closePending(ctx context.Context, p conv.Project, green uint64) error {
	links, err := s.q.PendingFixLinks(ctx, store.PendingFixLinksParams{ProjectID: p.ID, Tx: int64(green)})
	if err != nil {
		return err
	}
	if len(links) == 0 {
		return nil
	}
	txs := make([]int64, 0, len(links))
	for _, l := range links {
		txs = append(txs, l.Tx)
	}
	states, err := s.revertStates(ctx, p, txs)
	if err != nil {
		return err
	}
	for _, l := range links {
		state := "closed"
		st := states[l.Tx]
		if st.by != 0 {
			state = "reverted" // se revirtió antes de cerrar nada; si se repone, lo recoge restoreReverted
		} else if EsperaVerde(l.CloseWhen) && uint64(st.last) > green {
			continue // repuesto: espera a que @verde cubra lo que lo repuso
		} else {
			// El permiso vale donde se va a cerrar: un issue transferido cambió de proyecto, y poder cerrar en el que nombra el
			// texto no basta.
			target, number, err := s.linkTarget(ctx, p, l.IssueProjectID, int(l.IssueNumber))
			if err != nil {
				slog.Warn("issues: no se pudo cerrar por land", "issue", l.IssueNumber, "tx", l.Tx, "error", err)
				continue
			}
			may, err := s.mayClose(ctx, p.ID, uint64(l.Tx), target.ID)
			if err != nil {
				return err
			}
			if may == unknownYet && s.Now().Sub(l.CreatedAt.Time) < esperaAutoria {
				continue
			}
			if may != yes {
				why := SinPermiso
				switch may {
				case unknownYet:
					why = SinCuenta
				case unproven:
					why = DeGit
				}
				if err := s.q.DemoteFixLink(ctx, store.DemoteFixLinkParams{ProjectID: p.ID, IssueProjectID: l.IssueProjectID, IssueNumber: l.IssueNumber, Tx: l.Tx, NotClosed: why}); err != nil {
					return err
				}
				continue
			}
			open := true
			if st.last != 0 { // repuesto: mientras esperaba, alguien pudo tocar el issue
				if _, open, err = s.untouched(ctx, p, target, number, l); err != nil {
					return err
				}
			}
			err = ErrState
			if open {
				err = s.closeWith(ctx, target, number, conv.System, Resolved, 0, landRef{Tx: uint64(l.Tx), Project: p})
			}
			switch {
			case err == nil:
				s.unstick(ctx, p, l.Tx)
			case errors.Is(err, ErrState), errors.Is(err, ErrNotFound): // ya estaba cerrado, o el issue desapareció
				state = "skipped"
				// Cerrado por este mismo land: una pasada anterior lo cerró y falló después. El enlace cuenta, y revertirlo lo reabre.
				if i, gerr := s.Get(ctx, target, number); gerr == nil && i.ClosedByLand(p.ID, uint64(l.Tx)) {
					state = "closed"
				} else if gerr != nil && !errors.Is(gerr, ErrNotFound) {
					continue
				}
			default:
				slog.Warn("issues: no se pudo cerrar por land", "issue", l.IssueNumber, "tx", l.Tx, "error", err)
				continue
			}
		}
		if err := s.q.SetIssueLandLinkState(ctx, store.SetIssueLandLinkStateParams{ProjectID: p.ID, IssueProjectID: l.IssueProjectID, IssueNumber: l.IssueNumber, Tx: l.Tx, Rel: l.Rel, State: state}); err != nil {
			return err
		}
	}
	return nil
}

// linkTarget es el issue que un enlace con un land cierra o reabre: el que nombra, o donde está hoy si se transfirió a otro
// proyecto (un `fixes #12` todavía pendiente sigue al issue).
func (s *Service) linkTarget(ctx context.Context, land conv.Project, issueProject uuid.UUID, number int) (conv.Project, int, error) {
	t, err := s.projectOf(ctx, land, issueProject)
	if err != nil {
		return conv.Project{}, 0, err
	}
	if mv, ok, err := s.MovedTo(ctx, t.ID, number); err != nil {
		return conv.Project{}, 0, err
	} else if ok {
		if t, err = s.projectOf(ctx, land, mv.ToProjectID); err != nil {
			return conv.Project{}, 0, err
		}
		number = mv.ToNumber
	}
	return t, number, nil
}

// projectOf arma el proyecto de conv a partir de su id; el de la organización del land es el mismo.
func (s *Service) projectOf(ctx context.Context, like conv.Project, id uuid.UUID) (conv.Project, error) {
	if id == like.ID {
		return like, nil
	}
	row, err := s.q.ProjectByID(ctx, id)
	if err != nil {
		return conv.Project{}, err
	}
	return conv.Project{ID: row.ID, OrgID: row.OrgID, OrgSlug: like.OrgSlug, Slug: row.Slug}, nil
}

// targetProject resuelve el proyecto que nombra `fixes otro#12` (slug vacío: el propio). Solo vale uno de la misma organización y
// que no esté archivado; si no, ok es false y la mención se ignora.
func (s *Service) targetProject(ctx context.Context, own conv.Project, slug string) (conv.Project, bool, error) {
	if slug == "" {
		return own, true, nil
	}
	row, err := antes.Project(ctx, s.q, own.OrgID, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return conv.Project{}, false, nil
	} else if err != nil {
		return conv.Project{}, false, err
	}
	if row.ArchivedAt.Valid {
		return conv.Project{}, false, nil
	}
	return conv.Project{ID: row.ID, OrgID: row.OrgID, OrgSlug: own.OrgSlug, Slug: row.Slug}, true, nil
}

// issuesOff dice si el proyecto tiene los issues apagados.
func (s *Service) issuesOff(ctx context.Context, project uuid.UUID) (bool, error) {
	row, err := s.q.ProjectByID(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return row.IssuesOff, err
}

// reopenReverted reabre los issues que cerró un @N que después se revirtió.
func (s *Service) reopenReverted(ctx context.Context, p conv.Project) error {
	links, err := s.q.AppliedFixLinks(ctx, p.ID)
	if err != nil || len(links) == 0 {
		return err
	}
	txs := make([]int64, 0, len(links))
	for _, l := range links {
		txs = append(txs, l.Tx)
	}
	states, err := s.revertStates(ctx, p, txs)
	if err != nil {
		return err
	}
	for _, l := range links {
		by := states[l.Tx].by
		if by == 0 {
			continue
		}
		target, number, err := s.linkTarget(ctx, p, l.IssueProjectID, int(l.IssueNumber))
		if err != nil {
			return err
		}
		i, err := s.Get(ctx, target, number)
		if err != nil {
			return err
		}
		byHand := l.CloseWhen == CierraAMano
		ours := i.ClosedByLand(p.ID, uint64(l.Tx))
		if byHand { // el mismo cierre que se ató al cambio, no uno posterior
			ours = l.AppliedAt.Valid && i.ClosedAt != nil && i.ClosedAt.Equal(l.AppliedAt.Time)
		}
		if i.Open() || !ours {
			// Lo reabrió o lo cerró otra cosa: el enlace queda como revertido sin tocar el issue.
			if err := s.q.SetIssueLandLinkState(ctx, store.SetIssueLandLinkStateParams{ProjectID: p.ID, IssueProjectID: l.IssueProjectID, IssueNumber: l.IssueNumber, Tx: l.Tx, Rel: l.Rel, State: "reverted"}); err != nil {
				return err
			}
			continue
		}
		// El arreglo volvió a entrar antes de mirar la reversión: no se reabre.
		again, err := s.standingFix(ctx, p, target, number, l, by)
		if err != nil {
			return err
		}
		if again != nil {
			if err := s.passClosure(ctx, p, target, number, l, *again); err != nil {
				return err
			}
			continue
		}
		data := map[string]any{"tx": uint64(l.Tx), "revert": uint64(by)}
		if target.ID != p.ID {
			data["project"] = p.Slug
		}
		revert := landRef{Tx: uint64(by), Project: p}
		if byHand { // cerrado a mano: se reabre, pero a la cola no vuelve solo (no dejó nada guardado)
			data["closed_by"], revert.closedBy, revert.reverted = i.ClosedBy, i.ClosedBy, uint64(l.Tx)
		}
		if err := s.reopenByRevert(ctx, p, target, l, i, uint64(by), data, revert); err != nil {
			return err
		}
	}
	return nil
}

// LandLink es un land relacionado con un issue.
type LandLink struct {
	Tx         uint64
	Rel        string // fixes | refs
	State      string // pending | closed | reverted | skipped
	CloseWhen  string // Cierra*
	Agent      string
	Motive     string
	Task       string
	At         time.Time
	RevertedBy uint64
	// Project es el slug del proyecto del land cuando no es el del issue (`fixes otro#12` escrito en un land de `otro`); vacío:
	// el mismo. Hidden: es de un proyecto que quien mira no puede leer; entonces no se dice cuál ni lo que cuenta (agente,
	// motivo, tarea), solo que existe y en qué estado está. Una simple referencia de un proyecto así ni siquiera sale.
	Project string
	Hidden  bool
	// ProjectID es el proyecto del land. NotClosed dice por qué un `fixes` se quedó en mención (SinCuenta, SinPermiso).
	ProjectID uuid.UUID
	NotClosed string
}

// Lands devuelve los lands que salieron de un issue o que dicen arreglarlo, del más nuevo al más viejo.
func (s *Service) Lands(ctx context.Context, p conv.Project, number int) ([]LandLink, error) {
	rows, err := s.q.ListIssueLandLinks(ctx, store.ListIssueLandLinksParams{IssueProjectID: p.ID, IssueNumber: int32(number)})
	if err != nil {
		return nil, err
	}
	// La reversión puede estar revertida: se pregunta una vez por proyecto, todos a la vez.
	reverted := map[uuid.UUID][]int64{}
	for _, r := range rows {
		if r.RevertedBy != 0 {
			reverted[r.ProjectID] = append(reverted[r.ProjectID], r.Tx)
		}
	}
	now := map[uuid.UUID]map[int64]int64{}
	var reads []func(context.Context) error
	for project, txs := range reverted {
		reads = append(reads, func(ctx context.Context) error {
			states, err := s.revertStates(ctx, conv.Project{ID: project}, txs)
			now[project] = map[int64]int64{}
			for tx, st := range states {
				now[project][tx] = st.by
			}
			return err
		})
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, err
	}
	out := make([]LandLink, 0, len(rows))
	for _, r := range rows {
		l := LandLink{Tx: uint64(r.Tx), Rel: r.Rel, State: r.State, CloseWhen: r.CloseWhen, ProjectID: r.ProjectID, NotClosed: r.NotClosed}
		revertedBy := r.RevertedBy
		if revertedBy != 0 {
			revertedBy = now[r.ProjectID][r.Tx]
		}
		if r.ProjectID != p.ID {
			if !conv.CanRead(ctx, p.ID, r.ProjectID) {
				if r.Rel == "refs" {
					continue
				}
				l.Hidden = true
				l.RevertedBy = uint64(revertedBy)
				out = append(out, l)
				continue
			}
			l.Project = r.LandProjectSlug
		}
		if r.Agent != nil {
			l.Agent = *r.Agent
		}
		if r.Motive != nil {
			l.Motive = mensaje.Titulo(*r.Motive)
		}
		if r.Task != nil {
			l.Task = *r.Task
		}
		if r.LandedAt.Valid {
			l.At = r.LandedAt.Time
		}
		l.RevertedBy = uint64(revertedBy)
		out = append(out, l)
	}
	return out, nil
}

// Working es una carpeta de jig que está trabajando en un issue ahora.
type Working struct {
	Folder  string
	Agent   string
	Task    string
	Since   time.Time
	Certain bool // la tarea de jig nombra el issue (#N); si no, es el agente asignado el que está ocupado
}

// WorkingOn dice qué carpetas de jig están trabajando el issue: las que tienen una tarea con `#N` y las carpetas ocupadas de
// los agentes asignados. `folders` es la lectura en vivo de jigd (la misma que usa la franja del enjambre).
func WorkingOn(f jigd.Folders, slug string, number int, assignees []Assignee) []Working {
	assigned := map[string]bool{}
	for _, a := range assignees {
		if a.Kind == "agent" {
			assigned[strings.ToLower(a.Name)] = true
		}
	}
	var out []Working
	for _, x := range f.Folders {
		agent, task := "", ""
		if x.Agent != nil {
			agent = *x.Agent
		}
		if x.Task != nil {
			task = *x.Task
		}
		if x.State != "busy" && task == "" {
			continue
		}
		named := false
		for _, m := range Mentions(task, slug, "") {
			if m.Number == number && m.Project == "" {
				named = true
			}
		}
		if !named && !(assigned[strings.ToLower(agent)] && x.State == "busy") {
			continue
		}
		w := Working{Folder: x.Folder, Agent: agent, Task: task, Certain: named}
		if x.BusySinceMs > 0 {
			w.Since = time.UnixMilli(x.BusySinceMs)
		}
		out = append(out, w)
	}
	return out
}

// LandIssue es un issue que un land nombra, visto desde el land.
type LandIssue struct {
	Number    int
	Title     string
	Rel       string // fixes | refs
	State     string // del enlace: pending | closed | reverted | skipped
	CloseWhen string // Cierra*
	NotClosed string // SinCuenta, SinPermiso
	Open      bool   // el issue sigue abierto
	Project   string // slug del proyecto del issue cuando no es el del land (`fixes otro#12`); vacío: el mismo
}

// IssuesOfLand devuelve los issues que nombra el @N (los que dice arreglar primero).
func (s *Service) IssuesOfLand(ctx context.Context, p conv.Project, tx uint64) ([]LandIssue, error) {
	rows, err := s.q.IssuesOfLand(ctx, store.IssuesOfLandParams{ProjectID: p.ID, Tx: int64(tx)})
	if err != nil {
		return nil, err
	}
	out := make([]LandIssue, 0, len(rows))
	for _, r := range rows {
		li := LandIssue{Number: int(r.IssueNumber), Title: r.Title, Rel: r.Rel, State: r.State, CloseWhen: r.CloseWhen, NotClosed: r.NotClosed, Open: r.IssueState == "open"}
		if r.IssueProjectID != p.ID {
			if !conv.CanRead(ctx, p.ID, r.IssueProjectID) {
				continue // un issue de un proyecto que quien mira no puede leer no se nombra
			}
			li.Project = r.IssueProjectSlug
		}
		out = append(out, li)
	}
	return out, nil
}
