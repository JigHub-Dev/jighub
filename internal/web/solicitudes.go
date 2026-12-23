package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/antes"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/jigd"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Solicitar revisión a personas o agentes y revisores sugeridos por CODEOWNERS (docs/CONVERSACION.md, «Solicitar revisión»).

const (
	pathsPerOwner   = 4 // rutas que se ven de cada responsable antes de «y N más»
	codeownersLimit = 256 << 10
)

// OwnerPath es una ruta del cambio con la zona delicada que la cubre, si hay una.
type OwnerPath struct {
	Path    string
	Zone    string
	Unknown bool // no se pudo saber si está en una zona
}

// SuggestedOwner es un responsable que CODEOWNERS asigna a rutas de este cambio.
type SuggestedOwner struct {
	Name   string
	Kind   string // user | agent; vacío si no es nadie del proyecto
	Paths  []OwnerPath
	Status string // "" (se puede pedir) | pendiente | revisó | tu (eres tú) | parte (no puede dar el visto bueno) | sin-cuenta
	Resp   string // quien responde por el agente
}

// Shown son las rutas que se ven; Rest las que quedan tras «y N más».
func (o SuggestedOwner) Shown() []OwnerPath {
	if len(o.Paths) <= pathsPerOwner+1 {
		return o.Paths
	}
	return o.Paths[:pathsPerOwner]
}

func (o SuggestedOwner) Rest() []OwnerPath {
	if len(o.Paths) <= pathsPerOwner+1 {
		return nil
	}
	return o.Paths[pathsPerOwner:]
}

// SolicitudesVM es lo que la página de un cambio pinta de solicitudes de revisión y revisores sugeridos.
type SolicitudesVM struct {
	Pending   []review.Request
	People    []review.Person  // a quien aún se puede pedir (quien puede pedir ve el selector)
	Suggested []SuggestedOwner // responsables de CODEOWNERS de las rutas tocadas
	Unowned   int              // rutas del cambio sin responsable
	HasFile   bool             // el proyecto tiene CODEOWNERS
	Partial   bool             // el cambio pasa de los topes: las sugerencias salen de una parte
	// CODEOWNERS no se leyó entero: no se sugiere a nadie y se dice por qué (CutWhy) y, si se sabe, en qué línea.
	CutWhy  string
	CutLine int
	LeftCut *codeowners.File // este cambio toca CODEOWNERS y lo deja sin poder leerse entero
	Zoned   []OwnerPath      // rutas del cambio que caen en una zona delicada de jig
	// ZonesUnknown son las rutas de las que no se pudo saber si caen en una zona (ZonesWhy): se revisan como si cayeran.
	ZonesUnknown int
	ZonesWhy     string
	CanAsk       bool
	NoOne        bool // todos los que quedan tienen parte en el cambio: no hay a quién pedírsela
}

// cutText dice dónde y por qué no se leyó entero un CODEOWNERS.
func cutText(line int, why string) string {
	if line == 0 {
		return why
	}
	return why + " (se pasa en la línea " + strconv.Itoa(line) + ")"
}

// PendingNames son los nombres de quienes tienen una solicitud pendiente.
func (v SolicitudesVM) PendingNames() []string {
	out := make([]string, len(v.Pending))
	for i, r := range v.Pending {
		out[i] = r.Name
	}
	return out
}

// codeownersOf lee el CODEOWNERS de la raíz en @tx; nil solo si no existe. Lo que no se puede leer entero sale con Cut, nunca
// como si no hubiera archivo.
func (s *Server) codeownersOf(ctx context.Context, p store.Project, tx uint64) *codeowners.File {
	f, err := memo(s.cache, "codeowners:"+scopeKey(ctx, p)+":"+strconv.FormatUint(tx, 10), 2*time.Minute, func() (*codeowners.File, error) {
		b, info, err := s.jd.ReadHead(ctx, p.JigdProject, tx, "CODEOWNERS", codeownersLimit)
		switch {
		case jigd.IsNotFound(err):
			return nil, nil
		case err != nil:
			return nil, err
		case info.Size > codeownersLimit || len(b) > codeownersLimit:
			line := 1 + bytes.Count(b[:min(len(b), codeownersLimit)], []byte("\n"))
			return codeowners.Unread(line, "pesa más de "+strconv.Itoa(codeownersLimit>>10)+" KB"), nil
		case int64(len(b)) < info.Size:
			return codeowners.Unread(0, "llegó incompleto"), nil
		}
		return codeowners.Parse(string(b)), nil
	})
	if err != nil {
		return codeowners.Unread(0, "no se pudo leer ahora") // memo no guarda el error: la siguiente visita lo vuelve a intentar
	}
	return f
}

// loadSolicitudes arma las solicitudes y los revisores sugeridos de un cambio para quien mira.
func (s *Server) loadSolicitudes(ctx context.Context, ref ProjectRef, u *store.User, c Change, reviewers []string) (SolicitudesVM, error) {
	var vm SolicitudesVM
	cp := convProject(ref)
	reqs, err := s.reviews.Requests(ctx, cp, c.Show.Tx)
	if err != nil {
		return vm, err
	}
	pending := map[string]bool{}
	for _, r := range reqs {
		if r.Pending() {
			vm.Pending = append(vm.Pending, r)
			pending[strings.ToLower(r.Name)] = true
		}
	}
	vm.CanAsk = u != nil && s.can(ctx, u, authz.ProjectLand, ref)
	if !vm.CanAsk {
		return vm, nil
	}
	people, err := s.reviews.Candidates(ctx, cp)
	if err != nil {
		return vm, err
	}
	me := strings.ToLower(u.Handle)
	party, err := s.reviews.Parties(ctx, cp, c.Show.Tx, people)
	if errors.Is(err, review.ErrNoLand) { // todavía sin indexar: pedirla tampoco se puede
		party = nil
	} else if err != nil {
		return vm, err
	}
	excluded := false // alguien a quien se podría pedir se quedó fuera por tener parte
	known := map[string]review.Person{}
	for _, p := range people {
		key := strings.ToLower(p.Name)
		known[key] = p
		switch {
		case key == me || pending[key]:
		case party[key]:
			excluded = true
		default:
			vm.People = append(vm.People, p)
		}
	}
	vm.NoOne = len(vm.People) == 0 && excluded
	reviewed := map[string]bool{}
	for _, name := range reviewers {
		// Una revisión firmada en jig con el nombre de antes es de la misma cuenta.
		if _, ok := known[strings.ToLower(name)]; !ok {
			name = s.currentOwner(ctx, ref.Org, name)
		}
		reviewed[strings.ToLower(name)] = true
	}

	// Un renombre llega como borrado y alta (`show` de jig no los junta y AllChanges los parte): el origen va entre estas rutas.
	paths := make([]string, 0, len(c.Files))
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
	vm.ZonesUnknown, vm.ZonesWhy = zones.Missing(), zones.Why
	if rest := c.Show.Files - len(c.Files); rest > 0 { // si jig recorta la lista, el resto tampoco se miró
		vm.ZonesUnknown, vm.ZonesWhy = vm.ZonesUnknown+rest, "jig no dio la lista entera"
	}
	ownerPathOf := func(p string) OwnerPath {
		o := OwnerPath{Path: p, Unknown: zones.Unknown(p)}
		if n := zones.Note(p); n != nil {
			o.Zone = n.Name()
		}
		return o
	}
	// El cambio que agranda el archivo lo dice en su propia página, aunque después se haya arreglado en la punta.
	if slices.Contains(paths, "CODEOWNERS") {
		if after := s.codeownersOf(ctx, ref.Project, c.Show.Tx); after != nil && after.Cut {
			vm.LeftCut = after
		}
	}
	for _, p := range paths {
		if o := ownerPathOf(p); o.Zone != "" {
			vm.Zoned = append(vm.Zoned, o)
		}
	}
	co := s.codeownersOf(ctx, ref.Project, c.Tip)
	if co == nil {
		return vm, nil
	}
	vm.HasFile = true
	if co.Cut {
		vm.CutWhy, vm.CutLine = co.CutWhy, co.CutLine
		return vm, nil
	}
	groups, unowned, partial := co.Suggest(paths)
	vm.Unowned, vm.Partial = len(unowned), partial
	// CODEOWNERS puede nombrar a alguien, o a un equipo, como se llamaba antes.
	for _, g := range s.currentOwners(ctx, ref.Org, groups) {
		o := SuggestedOwner{Name: g.Owner}
		for _, p := range g.Paths {
			o.Paths = append(o.Paths, ownerPathOf(p))
		}
		key := strings.ToLower(g.Owner)
		who, isKnown := known[key]
		if isKnown {
			o.Kind, o.Resp = who.Kind, who.Responsible
		}
		switch {
		case key == me:
			o.Status = "tu"
		case pending[key]:
			o.Status = "pendiente"
		case reviewed[key]:
			o.Status = "revisó"
		case party[key]:
			o.Status = "parte"
		case !isKnown:
			o.Status = "sin-cuenta"
		}
		vm.Suggested = append(vm.Suggested, o)
	}
	// Quien más rutas toca, primero; a igualdad, por nombre.
	sort.SliceStable(vm.Suggested, func(i, j int) bool {
		if len(vm.Suggested[i].Paths) != len(vm.Suggested[j].Paths) {
			return len(vm.Suggested[i].Paths) > len(vm.Suggested[j].Paths)
		}
		return strings.ToLower(vm.Suggested[i].Name) < strings.ToLower(vm.Suggested[j].Name)
	})
	return vm, nil
}

// currentOwner es cómo se llama hoy un responsable (`persona` u `org/equipo`) escrito con un nombre de antes. Lo que no se
// reconoce se queda como está escrito: sale como «sin cuenta» y no pasa a ser de nadie más.
func (s *Server) currentOwner(ctx context.Context, org store.Organization, name string) string {
	if o, team, ok := strings.Cut(name, "/"); ok {
		if mine, err := antes.OrgSlugs(ctx, s.q, org.ID, org.Slug); err == nil && slices.Contains(mine, strings.ToLower(o)) {
			return org.Slug + "/" + team
		}
		return name
	}
	if u, err := antes.User(ctx, s.q, name); err == nil && !strings.EqualFold(u.Handle, name) {
		return u.Handle
	}
	return name
}

// currentOwners pone a cada grupo de CODEOWNERS su nombre de hoy y junta los que resultan ser el mismo.
func (s *Server) currentOwners(ctx context.Context, org store.Organization, groups []codeowners.Group) []codeowners.Group {
	at := map[string]int{}
	out := make([]codeowners.Group, 0, len(groups))
	for _, g := range groups {
		g.Owner = s.currentOwner(ctx, org, g.Owner)
		i, ok := at[strings.ToLower(g.Owner)]
		if !ok {
			at[strings.ToLower(g.Owner)] = len(out)
			g.Paths = slices.Clone(g.Paths)
			out = append(out, g)
			continue
		}
		for _, p := range g.Paths {
			if !slices.Contains(out[i].Paths, p) {
				out[i].Paths = append(out[i].Paths, p)
			}
		}
	}
	return out
}

// ---------- escrituras ----------

func (s *Server) postReviewRequest(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.notFound(w, r)
		return
	}
	who := strings.TrimSpace(r.FormValue("equipo"))
	var created bool
	var err error
	if who != "" { // un equipo: «org/equipo»
		var asked []string
		asked, err = s.reviews.RequestTeam(r.Context(), convProject(ref), tx, convActor(u), who, r.FormValue("nota"), r.FormValue("uno") != "", func(t store.User) bool {
			return s.authz.Can(r.Context(), actorOf(&t), authz.ProjectLand, authz.ProjectRes(ref.Project))
		})
		if created = len(asked) > 0; created {
			s.auditTeamReview(r, ref, u, "change", strconv.FormatUint(tx, 10))
		}
	} else {
		_, created, err = s.reviews.Request(r.Context(), convProject(ref), tx, convActor(u), r.FormValue("quien"), r.FormValue("nota"))
	}
	switch {
	case errors.Is(err, review.ErrNoTeam):
		s.done(w, r, ref, "rev-sin-equipo", "solicitudes")
	case errors.Is(err, review.ErrNoneInTeam):
		s.done(w, r, ref, "rev-equipo-nadie", "solicitudes")
	case errors.Is(err, review.ErrNoLand):
		s.notFound(w, r)
	case err != nil:
		s.done(w, r, ref, flashFor(err), "solicitudes")
	case !created:
		s.done(w, r, ref, "ya-pedida", "solicitudes")
	default:
		s.done(w, r, ref, "pedida", "solicitudes")
	}
}

// auditTeamReview anota que se pidió revisión a un equipo sobre una propuesta o un cambio.
func (s *Server) auditTeamReview(r *http.Request, ref ProjectRef, u store.User, kind, id string) {
	p := ref.Project
	s.audit.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: audit.ReviewTeamRequested, ResourceKind: kind, ResourceID: p.Slug + ":" + id}.By(reopenActor(r.Context(), &u)))
}

func (s *Server) withdrawReviewRequest(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if err := s.reviews.Withdraw(r.Context(), convProject(ref), id, convActor(u)); err != nil {
		if errors.Is(err, review.ErrNotYourRequest) {
			s.fail(w, r, http.StatusForbidden, "No se retiró la solicitud", firstUpper(err.Error())+".")
			return
		}
		s.done(w, r, ref, flashFor(err), "solicitudes")
		return
	}
	s.done(w, r, ref, "retirada", "solicitudes")
}

func init() { auditLabels[audit.ReviewTeamRequested] = "Pidió revisión a un equipo" }
