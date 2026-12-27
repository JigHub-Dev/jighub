// Package trunks es el modelo de jighub para Troncos (P1), Marcadores (P2) e Injertos de un proyecto.
//
// Todo lo que jig sabe de un tronco se lee de jig (`trunks`, `markers`, `show`): nombre, propósito, origen, estado, quién lo creó,
// punta, verde, incidente, cierre, injertos y lo que falta por injertar. jighub solo guarda lo que jig no tiene: quién (persona o
// agente) y su responsable es dueño de cada tronco creado desde jighub (para el cupo por responsable) y los ajustes de la página.
// El máximo de troncos abiertos y el cierre por inactividad son de jig (`[trunks]` en jig.toml). Detalle: docs/PROPUESTAS-TRONCOS-VERSIONES.md.
package trunks

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Principal es el nombre del tronco que todo proyecto tiene.
const Principal = jigd.Principal

// Jig es lo que este paquete necesita de jigd. *jigd.Client lo cumple; las pruebas ponen uno falso. Las lecturas de un tronco
// (`Markers`) se hacen sobre el tronco que fije jigd.WithTrunk en el contexto.
type Jig interface {
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	TrunkCreate(ctx context.Context, project string, in jigd.TrunkCreateInput) error
	TrunkClose(ctx context.Context, project string, in jigd.TrunkCloseInput) error
	Markers(ctx context.Context, project string) (jigd.MarkersResult, error)
	MarkCreate(ctx context.Context, project, name, kind string, tx uint64, reason, by string) error
	MarkMove(ctx context.Context, project, name string, tx uint64, reason, by string) error
	MarkDelete(ctx context.Context, project, name, reason, by string) error
}

// porResponsable pone en fila las altas de troncos de un mismo responsable: contar sus abiertos, crear y anotar al dueño.
var porResponsable [32]sync.Mutex

// Service es el servicio de troncos y marcadores.
type Service struct {
	q   store.Querier
	jig Jig
	// OnChange se llama cuando desde jighub se crea o se cierra un tronco, o se crea, mueve o borra un marcador; by es
	// quien lo hizo.
	OnChange func(ctx context.Context, p store.Project, by string, c Change)
}

// New crea el servicio.
func New(q store.Querier, jig Jig) *Service {
	return &Service{q: q, jig: jig}
}

// ---------- estado del tronco principal ----------

// Principal es el estado vivo de `principal` que la web ya leyó de jigd (así este paquete no vuelve a preguntar).
type PrincipalState struct {
	Tip       uint64
	Green     uint64
	GreenFull uint64
	Incident  bool
	Reverts   map[uint64]uint64 // @N revertido -> @N de la reversión
	TipAt     time.Time         // cuándo entró el último cambio (cero si no se sabe)
	Folders   int               // carpetas de trabajo ocupadas
}

// ---------- ajustes ----------

// Settings son los ajustes de jighub sobre los troncos de un proyecto. El máximo de troncos abiertos y el cierre por inactividad no
// están aquí: son de jig (`[trunks] max` e `idle_close` en jig.toml).
type Settings struct {
	PerOwner         int // troncos abiertos que puede tener cada responsable
	PrincipalPurpose string
}

// DefaultPrincipalPurpose es lo que se enseña de `principal` si el proyecto no escribió su propósito.
const DefaultPrincipalPurpose = "Lo que entra con land y lo que se une de las propuestas." // idioma: no: PurposeIn lo traduce

// PurposeIn es t.Purpose en el idioma de ctx: el que jighub pone a `principal` si el proyecto no escribió el suyo se traduce.
func (t Trunk) PurposeIn(ctx context.Context) string {
	if t.Principal && t.Purpose == DefaultPrincipalPurpose {
		return textos.ProyectoBaseBPropositoPrincipal.T(ctx)
	}
	return ProposalPurposeIn(ctx, t.Name, t.Purpose)
}

// proposalPurposeRE es el propósito que jighub escribe en jig al abrir el tronco de una propuesta, con su título o sin él.
var proposalPurposeRE = regexp.MustCompile(`^Propuesta #([0-9]{1,9})(: .*)?$`)

// ProposalPurposeIn dice el propósito de un tronco de propuesta en el idioma de ctx; cualquier otro queda como está.
func ProposalPurposeIn(ctx context.Context, name, purpose string) string {
	m := proposalPurposeRE.FindStringSubmatch(purpose)
	if m == nil || !strings.HasPrefix(name, "propuesta/") {
		return purpose
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return purpose
	}
	return textos.VistaTroncoDePropuesta.T(ctx, n) + m[2]
}

// OwnerIn es t.OwnerName en el idioma de ctx: el dueño de `principal` es el proyecto.
func (t Trunk) OwnerIn(ctx context.Context) string {
	if t.OwnerKind == "system" {
		return textos.ProyectoBaseBElProyecto.T(ctx)
	}
	return t.OwnerName
}

// DefaultSettings son los valores cuando el proyecto no ha cambiado nada.
func DefaultSettings() Settings {
	return Settings{PerOwner: 2}
}

// Settings lee los ajustes del proyecto (los de por defecto si no hay fila).
func (s *Service) Settings(ctx context.Context, projectID uuid.UUID) (Settings, error) {
	r, err := s.q.GetTrunkSettings(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	return Settings{PerOwner: int(r.PerOwner), PrincipalPurpose: r.PrincipalPurpose}, nil
}

// SaveSettings guarda el cupo por responsable y el propósito de `principal`.
func (s *Service) SaveSettings(ctx context.Context, projectID uuid.UUID, st Settings) error {
	if st.PerOwner < 1 || st.PerOwner > 64 {
		return bad(badPerOwner, textos.ProyectoBaseBCupoRango.T)
	}
	if len([]rune(st.PrincipalPurpose)) > 300 {
		return bad(badPrincipal, textos.ProyectoBaseBPropositoLargo.T)
	}
	_, err := s.q.UpsertTrunkSettings(ctx, store.UpsertTrunkSettingsParams{
		ProjectID: projectID, PerOwner: int32(st.PerOwner), PrincipalPurpose: st.PrincipalPurpose,
	})
	return err
}

// Graft es un injerto: los cambios `FromTx..FromTo` de un tronco llevados como `ToTx` al tronco de destino (`graft` de jig).
type Graft struct {
	FromTrunk    string
	FromTx       uint64
	FromTo       uint64 // último cambio llevado (igual a FromTx si fue uno solo)
	FromProposal int    // número de la propuesta si el origen es su tronco corto `propuesta/N`
	ToTrunk      string
	ToTx         uint64
	Exact        bool // el resultado es exactamente el cambio del origen (sin ediciones al resolver)
	Squash       bool
}

var proposalTrunkRE = regexp.MustCompile(`^propuesta/([0-9]+)(?:-r[0-9]+)?$`)

// ProposalOf devuelve el número de propuesta de un tronco corto `propuesta/N` (o `propuesta/N-rK`); 0 si no lo es.
func ProposalOf(trunk string) int {
	m := proposalTrunkRE.FindStringSubmatch(trunk)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func newGraft(from string, a, b uint64, to string, toTx uint64, exact, squash bool) Graft {
	return Graft{FromTrunk: from, FromTx: a, FromTo: b, FromProposal: ProposalOf(from), ToTrunk: to, ToTx: toTx, Exact: exact, Squash: squash}
}

// GraftsOfShow lee de la ficha de un cambio (`show`) de qué tronco entró (`into`, como mucho uno) y adónde se injertó (`out`).
// trunk es el tronco del cambio.
func GraftsOfShow(trunk string, tx uint64, sh jigd.Show) (into, out []Graft) {
	if trunk == "" {
		trunk = Principal
	}
	if g := sh.ServerSaw.GraftedFrom; g != nil {
		into = append(into, newGraft(g.Trunk, g.From, g.To, trunk, tx, g.Exact, g.Squash))
	}
	for _, g := range sh.ServerSaw.GraftedTo {
		out = append(out, newGraft(trunk, g.From, g.To, g.Trunk, g.Tx, g.Exact, g.Squash))
	}
	return into, out
}

// Overview es el cupo del proyecto en jig: troncos abiertos (con `principal`) y el máximo (`[trunks] max`).
type Overview struct {
	Open, Max int
}

// Trunk es un tronco listo para pintar: lo que da jig más lo de jighub (dueño, cupo, aviso).
type Trunk struct {
	Name      string
	Principal bool
	Purpose   string
	State     string // open | closed
	Tip       uint64
	Green     uint64
	GreenFull uint64
	Incident  bool

	OriginTrunk string
	OriginTx    uint64
	Ahead       uint64            // cambios del tronco que faltan por injertar en su origen (nacimiento aparte)
	Pending     []jigd.GraftRange // los tramos que faltan
	PendingTo   string            // el tronco donde faltan
	Behind      uint64            // cambios que `principal` ganó desde que nació de él
	// AheadUnknown: jig no sabe qué falta por injertar (su tronco de origen falta o está roto); Ahead en 0 no quiere decir nada.
	AheadUnknown bool

	OwnerName string // quien lo creó, según jig
	OwnerKind string // user | agent | system
	OwnerOpen int    // troncos abiertos de su responsable (de los creados desde jighub)
	OwnerMax  int

	Keep        bool
	BusyFolders int
	CreatedAt   time.Time
	LastLandAt  time.Time
	ClosesAt    time.Time     // cuándo lo cerrará jig si no entra nada (cero: nunca, o una carpeta trabaja en él)
	IdleClose   time.Duration // plazo de inactividad que le toca (0: no se cierra solo)

	Proposal  int // número de la propuesta de la que nació un tronco corto
	ClosedAt  time.Time
	CloseWhy  string // texto para la persona: injertado, inactivo, cerrado o el motivo que se dio
	GraftedTo string

	GraftsOut []Graft // injertos que salieron de este tronco
	GraftsIn  []Graft // injertos que entraron a este tronco
}

// List devuelve los troncos del proyecto: `principal` primero, luego los abiertos y por último los cerrados.
func (s *Service) List(ctx context.Context, p store.Project, pr PrincipalState) ([]Trunk, Overview, Settings, error) {
	st, err := s.Settings(ctx, p.ID)
	if err != nil {
		return nil, Overview{}, st, err
	}
	res, err := s.jig.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	if err != nil {
		return nil, Overview{}, st, err
	}
	owners, err := s.owners(ctx, p.ID)
	if err != nil {
		return nil, Overview{}, st, err
	}
	// El cupo por responsable cuenta los abiertos de jig que jighub sabe de quién son.
	open := map[uuid.UUID]int{}
	for _, t := range res.Trunks {
		if o, ok := owners[t.Name]; ok && !t.IsClosed() && o.ResponsibleID != nil {
			open[*o.ResponsibleID]++
		}
	}
	out := []Trunk{{
		Name: Principal, Principal: true, Purpose: orDefault(st.PrincipalPurpose, DefaultPrincipalPurpose),
		State: "open", Tip: pr.Tip, Green: pr.Green, GreenFull: pr.GreenFull, Incident: pr.Incident, Keep: true,
		OwnerName: textos.ProyectoBaseBElProyecto.En(idioma.ES), OwnerKind: "system", LastLandAt: pr.TipAt, BusyFolders: pr.Folders,
	}}
	for _, t := range res.Trunks {
		if t.Name == Principal {
			// Lo llevado desde `principal` va en su fila: sin esto no sale en ningún tronco.
			for _, g := range t.GraftedChanges {
				out[0].GraftsOut = append(out[0].GraftsOut, newGraft(Principal, g.From, g.To, g.Trunk, g.Tx, g.Exact, g.Squash))
			}
			continue
		}
		x := Trunk{
			Name: t.Name, Purpose: t.Purpose, State: "open", Tip: t.Tip, Incident: t.Incident != nil, Keep: t.Keep, BusyFolders: t.BusyFolders,
			OwnerName: t.CreatedBy, OwnerKind: "agent", OwnerMax: st.PerOwner, Proposal: ProposalOf(t.Name), GraftedTo: t.GraftedTo,
			CreatedAt: msTime(t.CreatedMs), LastLandAt: msTime(t.LastLandMs), ClosedAt: msTime(t.ClosedMs),
		}
		if t.Green != nil {
			x.Green = *t.Green
		}
		if t.GreenFull != nil {
			x.GreenFull = *t.GreenFull
		}
		if t.Origin != nil {
			x.OriginTrunk, x.OriginTx = t.Origin.Trunk, t.Origin.Tx
		}
		if x.OriginTrunk == Principal && pr.Tip >= x.OriginTx {
			x.Behind = pr.Tip - x.OriginTx
		}
		x.AheadUnknown = t.PendingUnknown
		if g := t.PendingGraft; g != nil {
			x.Ahead, x.Pending, x.PendingTo = g.Count, g.Ranges, g.To
		}
		if t.IdleCloseMs != nil {
			x.IdleClose = time.Duration(*t.IdleCloseMs) * time.Millisecond
		}
		if t.ClosesAtMs != nil {
			x.ClosesAt = msTime(*t.ClosesAtMs)
		}
		for _, g := range t.GraftedChanges {
			x.GraftsOut = append(x.GraftsOut, newGraft(t.Name, g.From, g.To, g.Trunk, g.Tx, g.Exact, g.Squash))
		}
		if o, ok := owners[t.Name]; ok {
			x.OwnerKind = o.OwnerKind
			if o.OwnerName != "" {
				x.OwnerName = o.OwnerName
			}
			if o.ResponsibleID != nil {
				x.OwnerOpen = open[*o.ResponsibleID]
			}
		}
		if x.OwnerName == "" {
			x.OwnerName, x.OwnerKind = "jig", "system"
		}
		if t.IsClosed() {
			x.State = "closed"
			x.CloseWhy = closeWhy(t.ClosedReason, t.GraftedTo)
		}
		out = append(out, x)
	}
	copyGraftsIn(out)
	rest := out[1:]
	sort.SliceStable(rest, func(i, j int) bool {
		if (rest[i].State == "open") != (rest[j].State == "open") {
			return rest[i].State == "open"
		}
		return false
	})
	return out, Overview{Open: res.Open, Max: res.Max}, st, nil
}

// Infos son los troncos del proyecto tal como los da jig, por nombre.
func (s *Service) Infos(ctx context.Context, p store.Project) (map[string]jigd.TrunkInfo, error) {
	res, err := s.jig.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	if err != nil {
		return nil, err
	}
	out := make(map[string]jigd.TrunkInfo, len(res.Trunks))
	for _, t := range res.Trunks {
		out[t.Name] = t
	}
	return out, nil
}

// Graph son los troncos de jig con lo justo para Chain, sin nada de lo que guarda jighub.
func (s *Service) Graph(ctx context.Context, p store.Project) ([]Trunk, error) {
	res, err := s.jig.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	if err != nil {
		return nil, err
	}
	return FromInfos(res.Trunks), nil
}

// copyGraftsIn anota en cada tronco de destino los injertos que salieron de los demás, y deja todos del más nuevo al más viejo.
func copyGraftsIn(ts []Trunk) {
	byName := map[string]int{}
	for i := range ts {
		byName[ts[i].Name] = i
	}
	for i := range ts {
		for _, g := range ts[i].GraftsOut {
			if j, ok := byName[g.ToTrunk]; ok {
				ts[j].GraftsIn = append(ts[j].GraftsIn, g)
			}
		}
	}
	for i := range ts {
		sort.SliceStable(ts[i].GraftsOut, func(a, b int) bool { return ts[i].GraftsOut[a].ToTx > ts[i].GraftsOut[b].ToTx })
		sort.SliceStable(ts[i].GraftsIn, func(a, b int) bool { return ts[i].GraftsIn[a].ToTx > ts[i].GraftsIn[b].ToTx })
	}
}

// closeWhy dice con palabras de la persona por qué se cerró un tronco: el motivo de jig (`grafted`, `idle`, `done` o el texto que se
// dio al cerrarlo).
func closeWhy(reason, graftedTo string) string {
	switch strings.TrimSpace(reason) {
	case "grafted":
		return "injertado"
	case "idle":
		return "inactivo"
	case "", "done":
		if graftedTo != "" {
			return "injertado"
		}
		return "cerrado"
	}
	return strings.TrimSpace(reason)
}

func msTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func orDefault(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func (s *Service) owners(ctx context.Context, projectID uuid.UUID) (map[string]store.TrunkOwner, error) {
	rows, err := s.q.ListTrunkOwners(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.TrunkOwner, len(rows))
	for _, r := range rows {
		out[r.Name] = r
	}
	return out, nil
}

// Actor es quien crea o cierra un tronco, un marcador o una propuesta.
type Actor struct {
	Kind          string // user | agent | system
	ID            *uuid.UUID
	Name          string
	ResponsibleID *uuid.UUID // a quien se le cuenta el cupo; para una persona, ella misma
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,63}$`)
var allDigits = regexp.MustCompile(`^[0-9]+$`)

// ValidTrunkName comprueba el nombre de un tronco (P1 §5.1): minúsculas, números y ._/-, sin parecerse a un @N, y no `principal`.
func ValidTrunkName(n string) error {
	switch {
	case !nameRE.MatchString(n):
		return fraseError{textos.ProyectoBaseBNombreTronco.T}
	case allDigits.MatchString(n):
		return fraseError{textos.ProyectoBaseBTroncoNumeros.T}
	case n == Principal:
		return fraseError{textos.ProyectoBaseBPrincipalYaExiste.T}
	}
	return nil
}

var originRE = regexp.MustCompile(`^([a-z0-9][a-z0-9._/-]{0,63})?@([0-9]+|tip|verde|verde-completo)$`)

// ParseOrigin normaliza lo que se escribe en «Nace en»: vacío (la punta de `principal`), `N` o `@N` (de `principal`), o `tronco@N`
// (también `@verde` o `@tip`). Devuelve la referencia que jig entiende.
func ParseOrigin(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return "", nil
	case allDigits.MatchString(v):
		return Principal + "@" + v, nil
	case !originRE.MatchString(v):
		return "", campoerr.Con(fraseError{textos.ProyectoBaseBNaceEn.T}, badOrigin)
	case strings.HasSuffix(v, "@0"):
		return "", campoerr.Con(fraseError{textos.ProyectoBaseBNaceDesdeUno.T}, badOrigin)
	case strings.HasPrefix(v, "@"):
		return Principal + v, nil
	}
	return v, nil
}

// CreateInput es lo que pide crear un tronco.
type CreateInput struct {
	Name, Purpose string
	Origin        string // lo que devuelve ParseOrigin; vacío = la punta de `principal`
	Keep          bool   // jig no lo cierra por inactividad
}

// Create crea el tronco en jig (`trunk_create`) y recuerda quién es su dueño. El máximo (`[trunks] max`) lo aplica jig: aquí se
// comprueba antes solo para decir el siguiente paso con claridad; el cupo por responsable es de jighub.
func (s *Service) Create(ctx context.Context, p store.Project, who Actor, in CreateInput) error {
	ctx = signedBy(ctx, who)
	if err := ValidTrunkName(in.Name); err != nil {
		return bad(badName, dicho(err))
	}
	if n := len([]rune(in.Purpose)); n < 3 || n > 300 {
		return bad(badPurpose, textos.ProyectoBaseBPropositoTronco.T)
	}
	if who.ResponsibleID != nil { // un enjambre que pide varios a la vez no pasa el cupo
		m := &porResponsable[int(who.ResponsibleID[15])%len(porResponsable)]
		m.Lock()
		defer m.Unlock()
	}
	res, err := s.jig.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	if err != nil {
		return err
	}
	// Un intento anterior pudo crear el tronco en jig y fallar al anotar su dueño: quien lo repite igual se queda con él.
	if t, ok := res.Find(in.Name); ok && !t.IsClosed() && t.CreatedBy == who.Name && t.Purpose == in.Purpose {
		owners, err := s.owners(ctx, p.ID)
		if err != nil {
			return err
		}
		if _, owned := owners[in.Name]; !owned {
			return s.ownTrunk(ctx, p, who, in.Name)
		}
	}
	if res.Max > 0 && res.Open >= res.Max {
		e := trunkLimit(res.Open, res.Max, "")
		e.Resource, e.Limit, e.Used = "open_trunks", res.Max, res.Open
		return e
	}
	if who.ResponsibleID != nil {
		st, err := s.Settings(ctx, p.ID)
		if err != nil {
			return err
		}
		owners, err := s.owners(ctx, p.ID)
		if err != nil {
			return err
		}
		n := 0
		for _, t := range res.Trunks {
			if o, ok := owners[t.Name]; ok && !t.IsClosed() && o.ResponsibleID != nil && *o.ResponsibleID == *who.ResponsibleID {
				n++
			}
		}
		if n >= st.PerOwner {
			e := fallo("TrunkLimit", func(ctx context.Context) string { return textos.ProyectoBaseBCupoLleno.T(ctx, n, st.PerOwner) })
			e.Resource, e.Limit, e.Used = "open_trunks_per_owner", st.PerOwner, n
			return e
		}
	}
	// Desde aquí jig puede crear el tronco aunque se corte la petición, y su dueño tiene que constar: sin él no cuenta en el cupo.
	ctx, cancel := jigd.Uncut(ctx)
	defer cancel()
	if err := s.jig.TrunkCreate(ctx, p.JigdProject, jigd.TrunkCreateInput{Name: in.Name, Purpose: in.Purpose, Origin: in.Origin, Keep: in.Keep, By: who.Name}); err != nil {
		var je *jigd.Error
		if in.Origin != "" && errors.As(err, &je) && je.Code == "NotFound" { // «recarga la página» no arregla un origen mal escrito
			return campoerr.Con(fallo(je.Code, func(ctx context.Context) string { return textos.ProyectoBaseBNoExisteOrigen.T(ctx, in.Origin) }), badOrigin)
		}
		return taken(trunkError(err, res.Open, res.Max), badNameTaken)
	}
	s.changed(ctx, p, who, Change{Type: TrunkCreated, Name: in.Name, Origin: in.Origin})
	return s.ownTrunk(ctx, p, who, in.Name)
}

// ownTrunk anota de quién es un tronco que ya está en jig; un corte de un instante de la base no lo deja sin dueño.
func (s *Service) ownTrunk(ctx context.Context, p store.Project, who Actor, name string) error {
	owner := store.UpsertTrunkOwnerParams{
		ProjectID: p.ID, Name: name, OwnerKind: orDefault(who.Kind, "user"), OwnerID: who.ID, OwnerName: who.Name, ResponsibleID: who.ResponsibleID,
	}
	err := s.q.UpsertTrunkOwner(ctx, owner)
	if err != nil {
		err = s.q.UpsertTrunkOwner(ctx, owner)
	}
	return err
}

// Close cierra un tronco en jig (`trunk_close`): queda como historia, de solo lectura, y no se reabre. graftedTo es el tronco donde
// terminó el trabajo, si lo hubo; reason, el motivo que queda en jig.
func (s *Service) Close(ctx context.Context, p store.Project, who Actor, name, reason, graftedTo string) error {
	ctx = signedBy(ctx, who)
	if name == Principal {
		return bad(badCloseName, textos.ProyectoBaseBPrincipalNoCierra.T)
	}
	if strings.TrimSpace(name) == "" {
		return bad(badCloseName, textos.ProyectoBaseBFaltaTronco.T)
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 200 {
		return bad(badCloseReason, textos.ProyectoBaseBMotivoCierre.T)
	}
	if err := s.jig.TrunkClose(ctx, p.JigdProject, jigd.TrunkCloseInput{Name: name, GraftedTo: graftedTo, Reason: reason, By: who.Name}); err != nil {
		return trunkError(err, 0, 0)
	}
	s.changed(ctx, p, who, Change{Type: TrunkClosed, Name: name, GraftedTo: graftedTo, Reason: reason})
	return nil
}

// trunkLimit es el rechazo por el tope de troncos abiertos; jigMsg, lo que dijo jig, si fue él.
func trunkLimit(open, max int, jigMsg string) *Error {
	return fallo("TrunkLimit", func(ctx context.Context) string {
		if jigMsg != "" {
			return jigMsg + textos.ProyectoBaseBCierraUno.T(ctx)
		}
		return textos.ProyectoBaseBMaxTroncos.T(ctx, open, max)
	})
}

// trunkError traslada los fallos de jig sobre troncos a un *Error con texto para la persona; el resto pasa tal cual.
func trunkError(err error, open, max int) error {
	var je *jigd.Error
	if err == nil || !errors.As(err, &je) {
		return err
	}
	switch je.Code {
	case "TrunkLimit":
		e := trunkLimit(open, max, je.Message)
		if max > 0 {
			e.Resource, e.Limit, e.Used = "open_trunks", max, open
		}
		return e
	case "Closed":
		return fallo(je.Code, textos.ProyectoBaseBTroncoCerrado.T)
	case "Conflict":
		return fallo(je.Code, textos.ProyectoBaseBTroncoRepetido.T)
	case "NotFound":
		return &Error{Msg: jigd.Plain(err), Code: je.Code}
	case "InvalidArgument", "Forbidden":
		return &Error{Msg: jigd.Plain(err), Code: je.Code}
	}
	return err
}

// signedBy dice en el contexto que lo que se pida a jig lo hace who: por red, el token es suyo y jighub solo lo da si puede.
func signedBy(ctx context.Context, who Actor) context.Context {
	return jigd.WithIdentity(ctx, jigd.Identity{Handle: who.Name})
}
