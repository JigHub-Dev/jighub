// Package llevar lleva un @N del tronco principal a otro tronco (el de una versión) desde jighub: web, API y MCP.
//
// Es `jig graft`: la unión la hace jig en tres vías sobre la punta del destino y, si choca, no entra nada. Si el destino ya lo tiene,
// si entraría limpio y si una zona protegida lo retendría lo dice jig; aquí no se compara ningún archivo.
package llevar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/deployments"
	"jighub/internal/filtro"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/trunks"
)

// MaxMotive es lo que admite el motivo, en caracteres.
const MaxMotive = 200

// maxWithout es cuántas versiones sin tronco se nombran: las más recientes que no traen el cambio.
const maxWithout = 5

// Error es un motivo para no llevar el cambio, con el texto que se le dice a quien lo pide.
type Error struct {
	Status int
	Code   string // código de la API
	Msg    string // en español: es lo que se guarda y lo que contesta la API
	dice   func(context.Context) string
}

func (e *Error) Error() string { return e.Msg }

// Mensaje es Msg en el idioma de ctx; lo que viene ya escrito de otro sitio sale igual.
func (e *Error) Mensaje(ctx context.Context) string {
	if e.dice == nil {
		return e.Msg
	}
	return e.dice(ctx)
}

func fallo(status int, code string, dice func(context.Context) string) *Error {
	return &Error{Status: status, Code: code, Msg: dice(textos.ProyectoBaseBEnEspanol), dice: dice}
}

// ClashError dice que el cambio choca con lo que tiene el destino: no entró nada.
type ClashError struct {
	Tx, Tip uint64
	Trunk   string
	Clashes []proposals.Clash
}

func (e *ClashError) Error() string { return e.Mensaje(textos.ProyectoBaseBEnEspanol) }

// Mensaje es Error en el idioma de ctx.
func (e *ClashError) Mensaje(ctx context.Context) string {
	return textos.ProyectoBaseBLlevarChocaTronco.T(ctx, e.Tx, e.Trunk)
}

// NextSteps son las órdenes para resolver un choque desde una máquina con jig. motive vacío deja un hueco que rellenar.
func NextSteps(project, trunk string, tx uint64, motive string) string {
	return NextStepsEn(textos.ProyectoBaseBEnEspanol, project, trunk, tx, motive)
}

// NextStepsEn es NextSteps con los comentarios en el idioma de ctx.
func NextStepsEn(ctx context.Context, project, trunk string, tx uint64, motive string) string {
	motive = strings.TrimSpace(motive)
	if motive == "" {
		motive = textos.ProyectoBaseBLlevarPorQue.T(ctx)
	}
	q := shellQuote(motive)
	return fmt.Sprintf("jig start %s --project %s --trunk %s\n%s\njig graft principal@%d %s\n%s\njig resolve %s\njig land %s\njig release",
		shellQuote(textos.ProyectoBaseBLlevarTarea.T(ctx, tx, trunk)), shellQuote(project), shellQuote(trunk), textos.ProyectoBaseBLlevarEntra.T(ctx), tx, q,
		textos.ProyectoBaseBLlevarEdita.T(ctx), textos.ProyectoBaseBLlevarRuta.T(ctx), q)
}

// shellQuote deja s como una sola palabra de la consola, sin que nada de dentro se ejecute.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Version es una versión de jighub que sale de un tronco.
type Version struct {
	Tag   string `json:"tag"`
	Tx    uint64 `json:"tx"` // el @N de principal en que se cortó
	Draft bool   `json:"draft,omitempty"`
}

// Target es un tronco abierto al que se puede llevar el cambio.
type Target struct {
	Trunk    string    `json:"trunk"`
	Purpose  string    `json:"purpose,omitempty"`
	Tip      uint64    `json:"tip"`
	Versions []Version `json:"versions,omitempty"`
	// As es el @K de este tronco con el que un `graft` trajo el cambio, directo o en cadena; 0 si no consta.
	As uint64 `json:"as,omitempty"`
	// BornFrom es el @M del que nació el tronco cuando ya incluía el cambio; BornTrunk, el tronco de ese @M si no es principal.
	BornFrom  uint64 `json:"born_from,omitempty"`
	BornTrunk string `json:"born_trunk,omitempty"`
	// CameFrom: el cambio llegó a principal desde este tronco.
	CameFrom bool `json:"came_from,omitempty"`
	// Undone: entró como As y allí se deshizo. jig solo lo repite con `graft --again`.
	Undone bool `json:"undone,omitempty"`
}

// Has dice si no hay nada que llevar desde jighub: el tronco ya lo trae, o lo trajo y lo deshizo (Undone).
func (t Target) Has() bool { return t.As > 0 || t.BornFrom > 0 || t.CameFrom }

// BornOn es el tronco del @N BornFrom.
func (t Target) BornOn() string {
	if t.BornTrunk != "" {
		return t.BornTrunk
	}
	return trunks.Principal
}

// Change es el cambio que se lleva.
type Change struct {
	Tx     uint64
	Motive string
	// RevertedBy es el @N de principal que lo deshizo, si lo hay.
	RevertedBy uint64
}

// Overview es adónde puede ir un cambio.
type Overview struct {
	Change  Change
	Targets []Target
	// Without son las versiones que no traen el cambio y no tienen un tronco abierto donde llevárselo.
	Without []Version
}

// Target busca un destino por su nombre.
func (o Overview) Target(name string) (Target, bool) {
	for _, t := range o.Targets {
		if t.Trunk == name {
			return t, true
		}
	}
	return Target{}, false
}

// Preview es lo que pasaría al llevar el cambio a un tronco. Nada de esto escribe.
type Preview struct {
	Tip     uint64            // la punta del destino sobre la que jig ensayó
	Clashes []proposals.Clash // los Txs son del tronco de destino
	Zones   []string
	// As: el destino ya lo trajo como @K. BornFrom: nació con él (BornTrunk, de otro tronco). CameFrom y Undone: como en Target.
	// Nothing: ya tiene su contenido. Pending: ya espera aprobación.
	As, BornFrom     uint64
	BornTrunk        string
	CameFrom, Undone bool
	Nothing          bool
	Pending          string
}

// BornOn es el tronco del @N BornFrom.
func (p Preview) BornOn() string { return Target{BornTrunk: p.BornTrunk}.BornOn() }

// Ready dice si llevarlo entraría (o quedaría esperando una aprobación).
func (p Preview) Ready() bool {
	return p.As == 0 && p.BornFrom == 0 && !p.CameFrom && !p.Nothing && p.Pending == "" && len(p.Clashes) == 0
}

// Outcome es en qué quedó.
type Outcome struct {
	Tx uint64 // el @K del destino
	// Already: ya estaba; no se volvió a aplicar.
	Already  bool
	Pending  bool
	Approval string
}

// Service lleva cambios. Gate pregunta a los frenos de la puerta de entrada (tokens.Exchanger.PuedeEntrar); nil es sin frenos.
type Service struct {
	JD   *jigd.Client
	Q    store.Querier
	Gate func(context.Context, authz.Actor, store.Project) *tokens.Veto
	// Again pide repetir lo que entró en el destino y allí se deshizo (`jig graft --again`). No duplica lo que sigue estando.
	Again bool
}

// Frozen es el rechazo de la ventana de congelación que rige en el tronco de destino, o vacío. Solo pregunta: al llevar el cambio
// lo vuelve a mirar jigd.
func (s Service) Frozen(ctx context.Context, p store.Project, trunk string) (string, error) {
	err := s.JD.CheckThaw(ctx, p.JigdProject, trunk)
	var shut *jigd.ClosedGate
	if errors.As(err, &shut) {
		return shut.Motivo, nil
	}
	return "", err
}

// CheckMotive dice por qué no vale el motivo; vacío si vale.
func CheckMotive(motive string) string { return CheckMotiveEn(textos.ProyectoBaseBEnEspanol, motive) }

// CheckMotiveEn es CheckMotive en el idioma de ctx.
func CheckMotiveEn(ctx context.Context, motive string) string {
	motive = strings.TrimSpace(motive)
	switch {
	case motive == "":
		return textos.ProyectoBaseBLlevarSinMotivo.T(ctx)
	case strings.ContainsAny(motive, "\r\n"):
		return textos.ProyectoBaseBLlevarUnaLinea.T(ctx)
	case utf8.RuneCountInString(motive) > MaxMotive:
		return textos.ProyectoBaseBLlevarMotivoLargo.T(ctx, MaxMotive)
	}
	return ""
}

// Targets lee el cambio y los troncos abiertos, y dice cuáles ya lo traen. drafts incluye las versiones en preparación.
func (s Service) Targets(ctx context.Context, p store.Project, tx uint64, drafts bool) (Overview, error) {
	ctx = jigd.WithTrunk(ctx, "")
	if tx <= 1 {
		return Overview{}, fallo(http.StatusUnprocessableEntity, "invalid", textos.ProyectoBaseBLlevarPrimerCambio.T)
	}
	sh, err := s.JD.Show(ctx, p.JigdProject, tx)
	if err != nil {
		return Overview{}, err
	}
	list, err := s.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return Overview{}, err
	}
	releases, err := s.Q.ListReleaseHeads(ctx, store.ListReleaseHeadsParams{ProjectID: p.ID, Column2: drafts})
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Change: Change{Tx: tx, Motive: sh.Motive}}
	reverts, err := s.Q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		return Overview{}, err
	}
	var said uint64
	if sh.RevertedBy != nil {
		said = *sh.RevertedBy
	}
	out.Change.RevertedBy = deployments.Current(reverts, tx, said)
	// La misma función que «qué le falta» y «dónde está» (trunks.Chain.In).
	graph := trunks.FromInfos(list.Trunks)
	into, away := trunks.GraftsOfShow(trunks.Principal, tx, sh)
	trunks.AddGrafts(graph, append(into, away...))
	chain := trunks.NewChain(graph, trunks.ProjectReverts(s.JD, s.Q, p))
	matched := map[string]bool{}
	for _, t := range list.Trunks {
		if t.Name == trunks.Principal || trunks.ProposalOf(t.Name) > 0 || t.IsClosed() {
			continue
		}
		target := Target{Trunk: t.Name, Purpose: t.Purpose, Tip: t.Tip}
		in, err := chain.In(ctx, t.Name, tx)
		if err != nil {
			return Overview{}, err
		}
		target.As, target.BornFrom, target.BornTrunk, target.CameFrom, target.Undone = in.As, in.BornFrom, in.BornTrunk, in.CameFrom, in.Undone
		// Las versiones se cortan en principal: la de un tronco es la del @N en que nació, o la que se llama como él.
		for _, r := range releases {
			born := r.Trunk == trunks.Principal && t.Origin != nil && t.Origin.Trunk == trunks.Principal && t.Origin.Tx == uint64(r.Tx)
			if born || r.Trunk == t.Name || r.Tag == t.Name || "v"+r.Tag == t.Name {
				target.Versions = append(target.Versions, Version{Tag: r.Tag, Tx: uint64(r.Tx), Draft: r.State == "draft"})
				matched[r.Tag] = true
			}
		}
		out.Targets = append(out.Targets, target)
	}
	slices.SortStableFunc(out.Targets, func(a, b Target) int { return min(len(b.Versions), 1) - min(len(a.Versions), 1) })
	for _, r := range releases {
		if len(out.Without) == maxWithout {
			break
		}
		if !matched[r.Tag] && uint64(r.Tx) < tx && r.Trunk == trunks.Principal {
			out.Without = append(out.Without, Version{Tag: r.Tag, Tx: uint64(r.Tx), Draft: r.State == "draft"})
		}
	}
	return out, nil
}

// pending es la aprobación que ya retiene este cambio en el destino; "" si no hay. jig no la busca al repetir un `graft`, así que sin
// esto cada envío dejaría otra esperando.
func (s Service) pending(ctx context.Context, project, trunk string, tx uint64) (string, error) {
	list, err := s.JD.Approvals(jigd.WithTrunk(ctx, trunk), project)
	if err != nil {
		return "", err
	}
	for _, a := range list {
		if g := a.Graft(); a.Pending() && g != nil && g.Trunk == trunks.Principal && g.From == tx && g.To == tx {
			return a.ID, nil
		}
	}
	return "", nil
}

// retry deja llevar otra vez lo que el destino deshizo, si se pidió con Again.
func (s Service) retry(t Target) Target {
	if s.Again && t.Undone {
		t.As, t.Undone = 0, false
	}
	return t
}

// input arma la petición a nombre de quien la hace.
func (s Service) input(ctx context.Context, project, trunk string, tx uint64, u store.User, motive string) jigd.GraftInput {
	human := u.Handle
	if u.Kind == "agent" {
		human = ""
		if u.ResponsibleUserID != nil {
			if r, err := s.Q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
				human = r.Handle
			}
		}
	}
	return jigd.GraftInput{
		Project: project, Trunk: trunk, Source: fmt.Sprintf("principal@%d", tx), Motive: motive,
		Agent: u.Handle, Human: human, Task: fmt.Sprintf("Llevar @%d a %s", tx, trunk), Again: s.Again, // idioma: no: va a la historia de jig
		Notes: fmt.Sprintf("Lo pidió %s desde jighub: lleva principal@%d a %s.", u.Handle, tx, trunk), // idioma: no: va a la historia de jig
	}
}

// signed deja dicho que, por red, el `graft` lo firma quien lo pide.
func signed(ctx context.Context, u store.User) context.Context {
	return jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
}

// alreadyAt lee el @K del rechazo de jig a repetir un `graft`.
func alreadyAt(err error) (uint64, bool) {
	var je *jigd.Error
	var d struct {
		Reason string `json:"reason"`
		Tx     uint64 `json:"tx"`
	}
	if !errors.As(err, &je) || json.Unmarshal(je.Details, &d) != nil || d.Reason != "already_grafted" {
		return 0, false
	}
	return d.Tx, true
}

// Rehearse pregunta a jig qué pasaría al llevar @tx a t.
func (s Service) Rehearse(ctx context.Context, p store.Project, tx uint64, t Target, u store.User) (Preview, error) {
	t = s.retry(t)
	if t.Has() {
		return Preview{As: t.As, BornFrom: t.BornFrom, BornTrunk: t.BornTrunk, CameFrom: t.CameFrom, Undone: t.Undone, Tip: t.Tip}, nil
	}
	id, err := s.pending(ctx, p.JigdProject, t.Trunk, tx)
	if err != nil {
		return Preview{}, err
	}
	if id != "" {
		return Preview{Pending: id, Tip: t.Tip}, nil
	}
	r, err := s.JD.GraftRehearsal(signed(ctx, u), s.input(ctx, p.JigdProject, t.Trunk, tx, u, "vista previa")) // idioma: no: motivo de un ensayo, no se guarda
	// Si el tronco no lo tiene y jig dice que ya se injertó, allí se deshizo.
	if at, ok := alreadyAt(err); ok {
		return Preview{As: at, Undone: true, Tip: t.Tip}, nil
	}
	if err != nil {
		return Preview{}, err
	}
	out := Preview{Tip: r.Tip, Zones: r.Zones, Nothing: r.NothingToLand, Clashes: clashes(r.Conflicts)}
	if !r.Clean && !out.Nothing && len(out.Clashes) == 0 {
		return out, errors.New("jigd dice que el injerto choca y no dice en qué archivos") // idioma: no: registro
	}
	return out, nil
}

// turns pone en fila los envíos del mismo cambio al mismo tronco: sin esto dos a la vez dejarían dos aprobaciones esperando.
var (
	turns    [64]sync.Mutex
	turnSeed = maphash.MakeSeed()
)

func turn(key string) (unlock func()) {
	mu := &turns[maphash.String(turnSeed, key)%uint64(len(turns))]
	mu.Lock()
	return mu.Unlock
}

// requestID es el `id` con que jig reconoce un envío repetido. Lleva quién, qué y la clave del envío resumidos, así que la clave de
// una persona nunca da con la respuesta de otra. Sin clave no hay nada que reconocer.
func requestID(ctx context.Context, p store.Project, u store.User, trunk string, tx uint64, key string) context.Context {
	if key == "" {
		return ctx
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%d\x00%s", u.ID, p.ID, trunk, tx, key))
	return jigd.WithRequestID(ctx, "jighub-llevar-"+hex.EncodeToString(sum[:]))
}

// Apply lleva @tx al tronco trunk a nombre de u. Quien llama ya comprobó que puede entrar cambios en el proyecto. Repetirlo no lo
// aplica dos veces: devuelve el @K que ya está, o la aprobación que ya espera. key identifica el envío.
func (s Service) Apply(ctx context.Context, actor authz.Actor, p store.Project, tx uint64, trunk string, u store.User, motive, key string) (Outcome, error) {
	motive = strings.TrimSpace(motive)
	if CheckMotive(motive) != "" {
		return Outcome{}, fallo(http.StatusUnprocessableEntity, "invalid", func(ctx context.Context) string { return CheckMotiveEn(ctx, motive) })
	}
	defer turn(p.ID.String() + "\x00" + trunk + "\x00" + fmt.Sprint(tx))()
	ov, err := s.Targets(ctx, p, tx, false)
	if err != nil {
		return Outcome{}, err
	}
	t, ok := ov.Target(trunk)
	if !ok {
		return Outcome{}, NoTarget(trunk)
	}
	t = s.retry(t)
	switch {
	case t.Undone:
		return Outcome{}, undone(trunk, t.As, tx)
	case t.As > 0:
		return Outcome{Tx: t.As, Already: true}, nil
	case t.CameFrom:
		return Outcome{}, fallo(http.StatusConflict, "nothing_to_graft", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarLlegoDesde.T(ctx, tx, trunk) })
	case t.BornFrom > 0:
		born := fmt.Sprintf("%s@%d", t.BornOn(), t.BornFrom)
		return Outcome{}, fallo(http.StatusConflict, "nothing_to_graft", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarNacio.T(ctx, trunk, born, tx) })
	}
	id, err := s.pending(ctx, p.JigdProject, trunk, tx)
	if err != nil {
		return Outcome{}, err
	}
	if id != "" {
		return Outcome{Already: true, Pending: true, Approval: id}, nil
	}
	if s.Gate != nil {
		if v := s.Gate(ctx, actor, p); v != nil {
			return Outcome{}, &Error{Status: http.StatusForbidden, Code: "cannot_land_now", Msg: v.Motivo}
		}
	}
	in := s.input(ctx, p.JigdProject, trunk, tx, u, motive)
	ctx = signed(ctx, u)
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar el cambio aunque se corte la petición
	defer cancel()
	done, err := s.JD.Graft(requestID(ctx, p, u, trunk, tx, key), in)
	if err != nil {
		// Arriba se vio que el tronco no lo tiene: si jig dice que ya se injertó, allí se deshizo.
		if at, ok := alreadyAt(err); ok {
			return Outcome{}, undone(trunk, at, tx)
		}
		if mc, ok := jigd.ConflictOf(err); ok {
			return Outcome{}, &ClashError{Tx: tx, Tip: mc.Tip, Trunk: trunk, Clashes: clashes(mc.Conflicts)}
		}
		return Outcome{}, err
	}
	switch {
	case done.IsPending():
		return Outcome{Pending: true, Approval: done.Approval}, nil
	case !done.Landed:
		return Outcome{}, Nothing(trunk, tx)
	}
	// El cambio ya está en el tronco: si no se puede anotar de quién es, no se le pide a la persona que lo repita.
	keep := context.WithoutCancel(ctx)
	author := uuid.Nil // sin prueba de quién lo escribió, no se le apunta a quien lo lleva
	if c, err := autoria.DeCambio(keep, s.Q, p.ID, tx); err != nil {
		slog.ErrorContext(ctx, "no se pudo leer la autoría", "tx", tx, "error", err)
	} else if c.Autor != nil {
		author = *c.Autor
	}
	if err := autoria.RegistrarEnTronco(keep, s.Q, p.ID, trunk, done.Tx, author, u.ID); err != nil {
		slog.ErrorContext(ctx, "no se pudo registrar la autoría", "tronco", trunk, "tx", done.Tx, "error", err)
	}
	return Outcome{Tx: done.Tx}, nil
}

// UndoneThere dice que el cambio entró en el destino como @as y allí se deshizo: repetirlo hay que pedirlo (Again).
func UndoneThere(trunk string, as, tx uint64) string {
	return UndoneThereIn(textos.ProyectoBaseBEnEspanol, trunk, as, tx)
}

// UndoneThereIn es UndoneThere en el idioma de ctx.
func UndoneThereIn(ctx context.Context, trunk string, as, tx uint64) string {
	return textos.ProyectoBaseBLlevarDeshecho.T(ctx, trunk, as, tx)
}

func undone(trunk string, as, tx uint64) *Error {
	return fallo(http.StatusConflict, "conflict", func(ctx context.Context) string { return UndoneThereIn(ctx, trunk, as, tx) })
}

// NoTarget es el error de un destino que no está entre los troncos abiertos del proyecto.
func NoTarget(trunk string) *Error {
	return fallo(http.StatusNotFound, "not_found", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarSinTronco.T(ctx, trunk) })
}

// Nothing es el error de «el destino ya tiene ese contenido».
func Nothing(trunk string, tx uint64) *Error {
	return fallo(http.StatusConflict, "nothing_to_graft", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarYaTiene.T(ctx, trunk, tx) })
}

// clashes traduce los choques de jig. «base» es lo que había antes de @N, «mine» lo que deja @N y «theirs» el destino.
func clashes(in []jigd.Conflict) []proposals.Clash {
	var out []proposals.Clash
	for _, c := range in {
		why := textos.ProyectoBaseBLlevarMismasLineas.En(idioma.ES)
		switch {
		case c.TheirsHash == "":
			why = textos.ProyectoBaseBLlevarNoExisteAlli.En(idioma.ES)
		case c.MineHash == "":
			why = textos.ProyectoBaseBLlevarLoBorra.En(idioma.ES)
		case c.BaseHash == "":
			why = textos.ProyectoBaseBLlevarLoCrea.En(idioma.ES)
		}
		out = append(out, proposals.Clash{Path: c.Path, Why: why, Txs: c.Txs})
	}
	return out
}

// Las frases guardadas que llevan datos, para volver a decirlas en otro idioma.
var (
	storedClash  = regexp.MustCompile(`^choca con lo que tiene ese tronco en (.*)\. No entró nada; llévalo desde una máquina con jig: jig graft principal@(\d+)\.$`) // idioma: no: se compara
	storedMore   = regexp.MustCompile(`^(.*), y (\d+) más$`)                                                                                                         // idioma: no: se compara
	storedHas    = regexp.MustCompile(`^El tronco (\S+) ya tiene lo que hace @(\d+)\. No hay nada que llevar\.$`)                                                    // idioma: no: se compara
	storedCame   = regexp.MustCompile(`^@(\d+) llegó a principal desde (\S+)\. No hay nada que llevar\.$`)                                                           // idioma: no: se compara
	storedBorn   = regexp.MustCompile(`^(\S+) nació de (\S+), que ya incluye @(\d+)\. No hay nada que llevar\.$`)                                                    // idioma: no: se compara
	storedUndone = regexp.MustCompile(`^En (\S+) entró como @(\d+) y allí se deshizo\..*jig graft principal@(\d+) `)                                                 // idioma: no: se compara
)

// Dicho dice en el idioma de ctx un motivo o un choque que este paquete escribió en español (Backport.Reason, proposals.Clash.Why);
// otra cosa sale igual.
func Dicho(ctx context.Context, stored string) string {
	for _, t := range []idioma.Texto{textos.ProyectoBaseBLlevarMismasLineas, textos.ProyectoBaseBLlevarNoExisteAlli,
		textos.ProyectoBaseBLlevarLoBorra, textos.ProyectoBaseBLlevarLoCrea, textos.ProyectoBaseBLlevarProyectoArchivado,
		textos.ProyectoBaseBLlevarTroncoCerrado, textos.ProyectoBaseBLlevarSinContestar, textos.ProyectoBaseBLlevarRetirada,
		textos.ProyectoBaseBLlevarRechazada, textos.ProyectoBaseBLlevarBloqueada, textos.ProyectoBaseBLlevarSinAprobar,
		textos.ProyectoBaseBLlevarOcupado, textos.ProyectoBaseBLlevarCerrado, textos.ProyectoBaseBLlevarCambioDestino,
		textos.ProyectoBaseBLlevarPrimerCambio, textos.ProyectoBaseBLlevarSinMotivo, textos.ProyectoBaseBLlevarUnaLinea} {
		if stored == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	long := textos.ProyectoBaseBLlevarDiasProbando
	if head, ok := strings.CutSuffix(stored, long.En(idioma.ES)); ok {
		return Dicho(ctx, head) + long.T(ctx)
	}
	for _, t := range []idioma.Texto{textos.ProyectoBaseBLlevarRechazada, textos.ProyectoBaseBLlevarBloqueada} {
		if rest, ok := strings.CutPrefix(stored, t.En(idioma.ES)+": "); ok {
			return t.T(ctx) + ": " + rest
		}
	}
	for _, t := range []idioma.Con1[string]{textos.ProyectoBaseBLlevarRevertido, textos.ProyectoBaseBLlevarComprobacion,
		textos.ProyectoBaseBLlevarProhibido, textos.ProyectoBaseBLlevarRechazo} {
		if rest, ok := strings.CutPrefix(stored, t.T(textos.ProyectoBaseBEnEspanol, "")); ok {
			return t.T(ctx, rest)
		}
	}
	if m := storedClash.FindStringSubmatch(stored); m != nil {
		paths := m[1]
		if more := storedMore.FindStringSubmatch(paths); more != nil {
			paths = more[1] + ", " + textos.ProyectoBaseBLlevarYMas.T(ctx, more[2])
		}
		return textos.ProyectoBaseBLlevarChoqueArchivos.T(ctx, paths, m[2])
	}
	if m := storedHas.FindStringSubmatch(stored); m != nil {
		return textos.ProyectoBaseBLlevarYaTiene.T(ctx, m[1], m[2])
	}
	if m := storedCame.FindStringSubmatch(stored); m != nil {
		return textos.ProyectoBaseBLlevarLlegoDesde.T(ctx, m[1], m[2])
	}
	if m := storedBorn.FindStringSubmatch(stored); m != nil {
		return textos.ProyectoBaseBLlevarNacio.T(ctx, m[1], m[2], m[3])
	}
	if m := storedUndone.FindStringSubmatch(stored); m != nil {
		return textos.ProyectoBaseBLlevarDeshecho.T(ctx, m[1], m[2], m[3])
	}
	return stored
}

// Explain traduce lo que jighub o jig contestan al llevar un cambio; nil si no es un caso conocido.
func Explain(err error) *Error {
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	var clash *ClashError
	if errors.As(err, &clash) {
		return fallo(http.StatusConflict, "conflict", clash.Mensaje)
	}
	if _, ok := filtro.Refusal(err); ok {
		return fallo(http.StatusUnprocessableEntity, "invalid", func(ctx context.Context) string { msg, _ := filtro.RefusalIn(ctx, err); return msg })
	}
	var closed *jigd.ClosedGate // lo cerró jighub, no jig
	if errors.As(err, &closed) {
		return &Error{Status: http.StatusForbidden, Code: "cannot_land_now", Msg: closed.Motivo}
	}
	var je *jigd.Error
	if !errors.As(err, &je) {
		return nil
	}
	var d struct {
		Reason string `json:"reason"`
	}
	// jig no repite sin carpeta lo que se revirtió si el proyecto tiene pruebas: allí no las puede correr.
	if json.Unmarshal(je.Details, &d) == nil && d.Reason == "reverted_content_needs_test" {
		return fallo(http.StatusUnprocessableEntity, "check_failed", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarRevertido.T(ctx, je.Message) })
	}
	switch je.Code {
	case jigd.CodeOutdated:
		return fallo(http.StatusConflict, "outdated", func(ctx context.Context) string { return motivo.LimpioEn(ctx, je.Message) })
	case "Closed":
		return fallo(http.StatusConflict, "conflict", textos.ProyectoBaseBLlevarCerrado.T)
	case "Conflict":
		return fallo(http.StatusConflict, "conflict", textos.ProyectoBaseBLlevarCambioDestino.T)
	case "CheckFailed":
		return fallo(http.StatusUnprocessableEntity, "check_failed", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarComprobacion.T(ctx, je.Message) })
	case "Forbidden":
		return fallo(http.StatusForbidden, "forbidden", func(ctx context.Context) string {
			return textos.ProyectoBaseBLlevarProhibido.T(ctx, motivo.LimpioEn(ctx, je.Message))
		})
	case "Busy":
		return fallo(http.StatusServiceUnavailable, "busy", textos.ProyectoBaseBLlevarOcupado.T)
	case "InvalidArgument", "BlockedPath", "CaseCollision":
		return fallo(http.StatusUnprocessableEntity, "invalid", func(ctx context.Context) string {
			return textos.ProyectoBaseBLlevarRechazo.T(ctx, motivo.LimpioEn(ctx, je.Message))
		})
	}
	return nil
}
