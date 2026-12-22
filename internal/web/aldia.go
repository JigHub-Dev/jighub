package web

// «Traer lo nuevo» de un derivado: la frase de la portada, la pantalla que enseña lo que entraría y el botón que lo entra como un
// cambio normal (internal/proposals/aldia.go). Escribir en el derivado y leer el original se deciden con los datos del momento, al
// pintar y otra vez justo antes de entrar.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

var errNoOrigin = errString("No hay un original a la vista del que traer.")

// PullVM es la pantalla «Traer lo nuevo».
type PullVM struct {
	Page
	Ref        ProjectRef
	OriginName string // vacío: no hay un original del que traer, y no se dice por qué
	OriginHref string
	Pull       proposals.Pull
	Problem    string   // por qué no se puede calcular ese rango
	Zones      []string // zonas protegidas que tocan los archivos que entran: al pulsar queda esperando aprobación
	ZonePaths  []string // cuáles de los que entran están en ellas
	ZoneUnsure string   // aviso de que de alguno no se pudo saber: se trata como si tocara una zona
	Config     []PullConfigVM
	ReviewHeld bool // el proyecto exige revisión: se enseña lo que hay, sin botón de traer
}

// PullConfigVM es lo que cambia en un jig.toml, en texto: es donde están las órdenes que ejecuta el servidor.
type PullConfigVM struct {
	Path   string
	Lines  []DiffLine
	Hidden int
	Cut    bool // el diff no se ve entero (sin comparar o recortado): no se puede decidir sobre él desde aquí
}

// configChoice dice si la casilla de jig.toml se puede ofrecer: otra organización, algo que traer y todo lo que cambia a la vista.
func (vm PullVM) configChoice() bool {
	return vm.Pull.Foreign && len(vm.Config) > 0 && !slices.ContainsFunc(vm.Config, func(c PullConfigVM) bool { return c.Cut })
}

// configApart es lo excluido que se podría traer marcando la casilla; configClashing, lo que choca y no.
func (vm PullVM) configApart() []string    { return vm.excludedIf(true) }
func (vm PullVM) configClashing() []string { return vm.excludedIf(false) }

func (vm PullVM) excludedIf(mergeable bool) []string {
	var out []string
	for _, p := range vm.Pull.Excluded {
		if slices.ContainsFunc(vm.Pull.Config, func(c proposals.ConfigChange) bool { return c.Path == p }) == mergeable {
			out = append(out, p)
		}
	}
	return out
}

var visibilityOpen = map[string]int{authz.VisPrivate: 0, authz.VisInternal: 1, authz.VisPublic: 2}

// pullable dice si del original o puede pasar contenido al derivado p: de una organización a otra solo lo público, y nunca a un
// derivado más visible que él.
func pullable(p, o store.Project) bool {
	if o.OrgID != p.OrgID && o.Visibility != authz.VisPublic {
		return false
	}
	return visibilityOpen[p.Visibility] <= visibilityOpen[o.Visibility]
}

// pullOrigin es el original del que u puede traer a p; si no, nil, sin distinguir por qué.
func (s *Server) pullOrigin(ctx context.Context, p store.Project, u *store.User) (*store.Project, *store.Organization) {
	o, org := s.visibleOrigin(ctx, p, u)
	if o == nil || !pullable(p, *o) {
		return nil, nil
	}
	return o, org
}

// originAhead completa la portada del derivado: cuántos cambios va por delante el original. Quien llama ya comprobó que u lo ve.
// Si algo falla, la portada se queda sin la frase.
func (s *Server) originAhead(ctx context.Context, ref ProjectRef, o store.Project, u *store.User, ov *OriginVM) {
	if !pullable(ref.Project, o) {
		return
	}
	writes := u != nil && !ref.Project.ArchivedAt.Valid && s.can(ctx, u, authz.ProjectLand, ref)
	// Solo quien puede escribir apunta de paso lo que se aprobó: mirar la portada, menos aún sin cuenta, no escribe nada.
	var st proposals.PullState
	var err error
	if writes {
		st, err = s.props.Synced(ctx, ref.Project, o)
	} else {
		st.Synced, err = s.props.SyncedNow(ctx, ref.Project, o)
	}
	if err != nil {
		slog.WarnContext(ctx, "no se pudo saber hasta dónde está al día un derivado", "proyecto", ref.Project.ID, "error", err)
		return
	}
	if st.Synced == 0 {
		return
	}
	lr, err := s.jd.Log(ctx, o.JigdProject, 0, 0, 1)
	if err != nil || lr.Tip <= st.Synced {
		return
	}
	ov.Ahead = int(lr.Tip - st.Synced)
	if writes {
		ov.PullHref = ref.Base() + "/traer"
	}
}

func aheadText(n int) string {
	return "El original va " + plural(n, "cambio", "cambios") + " por delante."
}

func pullOpLabel(op string) string {
	switch op {
	case "add":
		return "Nuevo"
	case "delete":
		return "Se borra"
	}
	return "Cambia"
}

func (s *Server) pullForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	if ref.Project.ArchivedAt.Valid || !s.can(ctx, u, authz.ProjectLand, ref) {
		s.fail(w, r, http.StatusForbidden, "No puedes traer cambios a este proyecto", "Hace falta permiso de escritura y que el proyecto no esté archivado.")
		return
	}
	vm := PullVM{Ref: ref, ReviewHeld: s.reviewHeld(ctx, ref)}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Traer lo nuevo", Crumb{Label: "Derivados", Href: ref.Base() + "/derivados"}, Crumb{Label: "Traer lo nuevo"})
	status := http.StatusOK
	if o, org := s.pullOrigin(ctx, ref.Project, u); o != nil {
		vm.OriginName, vm.OriginHref = org.Slug+"/"+o.Slug, "/"+org.Slug+"/"+o.Slug
		until, _ := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("hasta")), "@"), 10, 64)
		pull, err := s.props.PreviewPull(ctx, ref.Project, *o, until)
		vm.Pull = pull
		switch {
		case proposals.IsUserError(err):
			vm.Problem, status = err.Error(), http.StatusUnprocessableEntity
		case err != nil:
			s.logErr(r, err)
			s.jigdFail(w, r, err)
			return
		}
		for _, c := range pull.Config {
			lines, added, removed, hidden := diffOf(ctx, strings.ReplaceAll(c.Before, "\r\n", "\n"), strings.ReplaceAll(c.After, "\r\n", "\n"))
			vm.Config = append(vm.Config, PullConfigVM{Path: c.Path, Lines: lines, Hidden: hidden,
				Cut: hidden > 0 || added+removed == 0 && len(lines) > 0}) // sin comparar llega como un aviso de una línea
		}
		// Aviso antes de pulsar. Quien decide es jig al entrar, con su política de ese momento.
		paths := make([]string, 0, len(pull.Files))
		for _, f := range pull.Files {
			paths = append(paths, f.Path, f.OldPath)
		}
		zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
		for _, path := range paths {
			if n := zones.Note(path); n != nil {
				vm.Zones = appendNew(vm.Zones, n.Zones...)
				vm.ZonePaths = appendNew(vm.ZonePaths, path)
			}
		}
		vm.ZoneUnsure = zones.Unsure("lo que entra")
	}
	s.render(w, r, status, pullView(vm))
}

// zoneHoldText dice, antes de pulsar, que el cambio no va a entrar directo.
func zoneHoldText(zones, paths []string) string {
	const most = 5
	list := strings.Join(paths[:min(len(paths), most)], ", ")
	if len(paths) > most {
		list += " y " + strconv.Itoa(len(paths)-most) + " más"
	}
	name := "la zona protegida "
	if len(zones) > 1 {
		name = "las zonas protegidas "
	}
	return "No entra directo. Toca " + name + strings.Join(zones, ", ") + " (" + list + "): al pulsar queda esperando en «Aprobaciones» y entra cuando lo apruebe alguien que no haya puesto nada en él."
}

// pullHistory es lo que queda en el historial de jig del derivado. Lo lee quien lee ese proyecto, vea o no el original, y no se
// reescribe (D118): el nombre y el rango solo se escriben de un original público.
func pullHistory(o store.Project, name string, from, to uint64) (motive, notes string) {
	if o.Visibility != authz.VisPublic || o.JigdDoubtMs != nil {
		return "Trae lo nuevo del original", ""
	}
	return fmt.Sprintf("Trae @%d..@%d de %s", from, to, name), fmt.Sprintf("Lo nuevo de [%s](/%s) entre @%d y @%d.", name, name, from, to)
}

// pullAllowed es la comprobación que se repite justo antes de entrar: la sesión, el derivado y el original tal como estén entonces.
func (s *Server) pullAllowed(r *http.Request, ref ProjectRef, u store.User, origin store.Project) func(context.Context) error {
	return func(ctx context.Context) error {
		now, ok := s.currentUser(r)
		if !ok || now.ID != u.ID {
			return errString("Tu sesión se cerró. No entró nada.")
		}
		p, err := s.q.GetProjectByID(ctx, ref.Project.ID)
		if err != nil {
			return err
		}
		if p.JigdDoubtMs != nil {
			return errString("Primero hay que decidir si el proyecto que tiene jig es este mismo. No entró nada.")
		}
		if p.ArchivedAt.Valid {
			return errString("El proyecto se archivó y es de solo lectura. No entró nada.")
		}
		err = s.authz.Recheck(ctx, &u.ID, authz.ProjectLand, authz.ProjectRes(p))
		if errors.Is(err, authz.ErrRevoked) || err == nil && !s.can(ctx, &now, authz.ProjectLand, ProjectRef{Org: ref.Org, Project: p}) {
			return errString("Ya no tienes permiso para escribir en este proyecto. No entró nada.")
		}
		if err != nil {
			return err
		}
		if blocked, _ := s.com.BlockedInProject(ctx, p.ID, now); blocked || s.com.CheckOrgBlock(ctx, p, now) != nil {
			return errString("Quien mantiene este proyecto limitó tu participación. No entró nada.")
		}
		o, _ := s.pullOrigin(ctx, p, &now)
		if o == nil || o.ID != origin.ID || o.JigdDoubtMs != nil {
			return errNoOrigin
		}
		err = s.authz.Recheck(rls.WithOrg(ctx, o.OrgID), &u.ID, authz.ProjectRead, authz.ProjectRes(*o))
		if errors.Is(err, authz.ErrRevoked) {
			return errNoOrigin
		}
		if err != nil {
			return err
		}
		if authz.DiskFull() {
			return errString(authz.DiskFullMessage)
		}
		return nil
	}
}

func (s *Server) pullPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	to := ref.Base() + "/traer"
	if !s.formOrFail(w, r) {
		return
	}
	o, org := s.pullOrigin(ctx, ref.Project, &u)
	if o == nil {
		s.finish(w, r, to, errNoOrigin, "")
		return
	}
	from, e1 := strconv.ParseUint(formVal(r, "desde"), 10, 64)
	until, e2 := strconv.ParseUint(formVal(r, "hasta"), 10, 64)
	if e1 != nil || e2 != nil || until <= from {
		s.finish(w, r, to, errString("Vuelve a mirar lo que entraría y pulsa otra vez."), "")
		return
	}
	motive, notes := pullHistory(*o, org.Slug+"/"+o.Slug, from, until)
	agent, human := s.webIdentity(ctx, u)
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	out, err := s.props.ApplyPull(ctx, ref.Project, *o, proposals.PullRequest{
		From: from, To: until, Agent: agent, Human: human,
		Motive:     motive,
		Notes:      notes,
		Allowed:    s.pullAllowed(r, ref, u, *o),
		WithConfig: formVal(r, "con_jig") == "1",
		Hold: func(ctx context.Context, bytes int64) (func(bool), error) {
			done, err := s.space.HoldLand(ctx, ref.Org.ID, ref.Project.ID, bytes)
			if err != nil {
				_, msg := s.uploadSpaceMessage(ctx, r, ref, u, true, bytes, err)
				return nil, errString(msg)
			}
			return done, nil
		},
	})
	var said errString
	switch {
	case errors.As(err, &said):
		s.finish(w, r, to, said, "")
		return
	case tope.RetryIn(err) > 0:
		s.finish(w, r, to, err, "")
		return
	case proposals.IsUserError(err):
		s.finish(w, r, to, errString(err.Error()), "")
		return
	case err != nil:
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &ref.Org.ID, Action: "project.pull_upstream", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"origin": o.ID.String(), "desde": from, "hasta": until, "tx": out.Tx, "aprobacion": out.Approval, "excluidos": out.Excluded, "con_jig": formVal(r, "con_jig") == "1"}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	left := ""
	if len(out.Excluded) > 0 {
		left = " Se dejó fuera " + strings.Join(out.Excluded, ", ") + ": sigue como estaba en tu derivado."
	}
	switch {
	case out.Nothing:
		s.finish(w, r, ref.Base(), nil, fmt.Sprintf("El derivado ya tenía ese contenido: queda al día hasta el @%d del original.", until)+left)
	case out.Approval != "":
		s.finish(w, r, ref.Base()+"/aprobaciones", nil, "El cambio toca una zona protegida: espera aprobación y todavía no entró."+left)
	default:
		s.registrarAutoria(ctx, ref.Project.ID, out.Tx, u.ID, u.ID)
		s.finish(w, r, ref.Base()+"/cambio/"+strconv.FormatUint(out.Tx, 10), nil, "Lo nuevo del original ya entró."+left)
	}
}
