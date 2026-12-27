package web

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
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
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Solicitar revisión a personas o agentes y revisores sugeridos por CODEOWNERS (docs/CONVERSACION.md, «Solicitar revisión»).

// codeownersOf lee el CODEOWNERS de la raíz en @tx; nil solo si no existe. Lo que no se puede leer entero sale con Cut, nunca
// como si no hubiera archivo.
func (s *Server) codeownersOf(ctx context.Context, p store.Project, tx uint64) *codeowners.File {
	f, err := memo(s.cache, "codeowners:"+s.ambito(ctx, p)+":"+strconv.FormatUint(tx, 10), 2*time.Minute, func() (*codeowners.File, error) {
		b, info, err := s.jd.ReadHead(ctx, p.JigdProject, tx, "CODEOWNERS", vbase.CodeownersLimit)
		switch {
		case jigd.IsNotFound(err):
			return nil, nil
		case err != nil:
			return nil, err
		case info.Size > vbase.CodeownersLimit || len(b) > vbase.CodeownersLimit:
			line := 1 + bytes.Count(b[:min(len(b), vbase.CodeownersLimit)], []byte("\n"))
			return codeowners.Unread(line, textos.OrgGCodeownersPesa.T(textos.EntregaAES(), vbase.CodeownersLimit>>10)), nil
		case int64(len(b)) < info.Size:
			return codeowners.Unread(0, textos.OrgGCodeownersIncompleto.T(textos.EntregaAES())), nil
		}
		return codeowners.Parse(string(b)), nil
	})
	if err != nil {
		return codeowners.Unread(0, textos.OrgGCodeownersNoLeido.T(textos.EntregaAES())) // memo no guarda el error: la siguiente visita lo vuelve a intentar
	}
	return f
}

// loadSolicitudes arma las solicitudes y los revisores sugeridos de un cambio para quien mira. Lo de jig y las zonas se pide
// con solo, el contexto que no se junta con otras lecturas.
func (s *Server) loadSolicitudes(ctx, solo context.Context, ref vbase.ProjectRef, reviews *review.Service, u *store.User, c vbase.Change, reviewers []string) (vbase.SolicitudesVM, error) {
	var vm vbase.SolicitudesVM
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
	party, err := reviews.Parties(ctx, cp, c.Show.Tx, people)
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
	var former []string
	for _, name := range reviewers {
		if _, ok := known[strings.ToLower(name)]; ok {
			reviewed[strings.ToLower(name)] = true
		} else {
			former = append(former, name)
		}
	}
	// Una revisión firmada en jig con el nombre de antes es de la misma cuenta.
	for _, name := range s.currentNames(ctx, ref.Org, former) {
		reviewed[strings.ToLower(name)] = true
	}

	// Un renombre llega como borrado y alta (`show` de jig no los junta y AllChanges los parte): el origen va entre estas rutas.
	paths := make([]string, 0, len(c.Files))
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	zones := s.askZones(solo, ref.Project, paths, zoneAskTime)
	vm.ZonesUnknown, vm.ZonesWhy = zones.Missing(), zones.Why
	if rest := c.Show.Files - len(c.Files); rest > 0 { // si jig recorta la lista, el resto tampoco se miró
		vm.ZonesUnknown, vm.ZonesWhy = vm.ZonesUnknown+rest, textos.OrgGJigNoDioLista.T(textos.EntregaAES())
	}
	ownerPathOf := func(p string) vbase.OwnerPath {
		o := vbase.OwnerPath{Path: p, Unknown: zones.Unknown(p)}
		if n := zones.Note(p); n != nil {
			o.Zone = n.Name()
		}
		return o
	}
	// El cambio que agranda el archivo lo dice en su propia página, aunque después se haya arreglado en la punta.
	if slices.Contains(paths, "CODEOWNERS") {
		if after := s.codeownersOf(solo, ref.Project, c.Show.Tx); after != nil && after.Cut {
			vm.LeftCut = after
		}
	}
	for _, p := range paths {
		if o := ownerPathOf(p); o.Zone != "" {
			vm.Zoned = append(vm.Zoned, o)
		}
	}
	co := s.codeownersOf(solo, ref.Project, c.Tip)
	if co == nil {
		return vm, nil
	}
	vm.HasFile = true
	if co.Cut {
		vm.CutWhy, vm.CutLine = co.CutWhyIn(ctx), co.CutLine
		return vm, nil
	}
	groups, unowned, partial := co.Suggest(paths)
	vm.Unowned, vm.Partial = len(unowned), partial
	// CODEOWNERS puede nombrar a alguien, o a un equipo, como se llamaba antes.
	for _, g := range s.currentOwners(ctx, ref.Org, groups) {
		o := vbase.SuggestedOwner{Name: g.Owner}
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
			o.Status = "revisó" // idioma: no (código de estado)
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

// currentNames dice cómo se llaman hoy unos responsables (`persona` u `org/equipo`) escritos quizá con un nombre de antes,
// en el mismo orden y leyendo una sola vez. Lo que no se reconoce se queda como está escrito: sale como «sin cuenta» y no
// pasa a ser de nadie más.
func (s *Server) currentNames(ctx context.Context, org store.Organization, names []string) []string {
	out := slices.Clone(names)
	var people []string
	teams := false
	for _, name := range names {
		if strings.Contains(name, "/") {
			teams = true
		} else {
			people = append(people, strings.ToLower(name))
		}
	}
	users, err := antes.Users(ctx, s.q, people)
	if err != nil {
		slog.WarnContext(ctx, "codeowners: no se pudieron leer los nombres de las cuentas", "error", err) // idioma: no (registro)
	}
	var mine []string
	if teams {
		if mine, err = antes.OrgSlugs(ctx, s.q, org.ID, org.Slug); err != nil {
			slog.WarnContext(ctx, "codeowners: no se pudieron leer los nombres de la organización", "error", err) // idioma: no (registro)
		}
	}
	for i, name := range names {
		if o, team, ok := strings.Cut(name, "/"); ok {
			if slices.Contains(mine, strings.ToLower(o)) {
				out[i] = org.Slug + "/" + team
			}
		} else if u, ok := users[strings.ToLower(name)]; ok && !strings.EqualFold(u.Handle, name) {
			out[i] = u.Handle
		}
	}
	return out
}

// currentOwners pone a cada grupo de CODEOWNERS su nombre de hoy y junta los que resultan ser el mismo.
func (s *Server) currentOwners(ctx context.Context, org store.Organization, groups []codeowners.Group) []codeowners.Group {
	at := map[string]int{}
	out := make([]codeowners.Group, 0, len(groups))
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = g.Owner
	}
	names = s.currentNames(ctx, org, names)
	for n, g := range groups {
		g.Owner = names[n]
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

func (s *Server) postReviewRequest(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
func (s *Server) auditTeamReview(r *http.Request, ref vbase.ProjectRef, u store.User, kind, id string) {
	p := ref.Project
	s.audit.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: audit.ReviewTeamRequested, ResourceKind: kind, ResourceID: p.Slug + ":" + id}.By(reopenActor(r.Context(), &u)))
}

func (s *Server) withdrawReviewRequest(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if err := s.reviews.Withdraw(r.Context(), convProject(ref), id, convActor(u)); err != nil {
		if errors.Is(err, review.ErrNotYourRequest) {
			s.fail(w, r, http.StatusForbidden, textos.OrgGNoSeRetiro.T(r.Context()), firstUpper(idioma.Mensaje(r.Context(), err))+".")
			return
		}
		s.done(w, r, ref, flashFor(err), "solicitudes")
		return
	}
	s.done(w, r, ref, "retirada", "solicitudes")
}

func init() { vbase.AuditText(string(audit.ReviewTeamRequested), textos.OrgGPidioRevisionEquipo) }
