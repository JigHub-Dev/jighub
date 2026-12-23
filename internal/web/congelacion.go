package web

// Ventanas de congelación de un proyecto (docs/diseno/VENTANAS-DE-CONGELACION.md): la página donde se ven, se ponen y se
// quitan, el pase para saltárselas y el aviso de las páginas del código. Lo que de verdad frena está en congelacion_puerta.go.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/congelacion", s.project(s.freezePage))
		p.HandleFunc("POST /{org}/{proj}/congelacion", s.project(s.freezeAdd))
		p.HandleFunc("POST /{org}/{proj}/congelacion/{id}/quitar", s.project(s.freezeEnd))
		p.HandleFunc("POST /{org}/{proj}/congelacion/{id}/pase", s.project(s.freezePass))
	})
	auditLabels[audit.FreezeCreated] = "Puso una ventana de congelación"
	auditLabels[audit.FreezeEnded] = "Quitó una ventana de congelación"
	auditLabels[audit.FreezePass] = "Abrió un pase para saltarse una congelación"
	auditLabels[audit.FreezeEntered] = "Entró un cambio durante una congelación, con pase"
	auditLabels[audit.FreezeBlocked] = "Una congelación frenó una entrada o un pase"
}

// FreezeVM es la página «Congelación» de un proyecto.
type FreezeVM struct {
	Page
	Ref    ProjectRef
	Rows   []FreezeRow
	Manage bool
	// Trunks son los troncos abiertos además del principal, para elegir cuál congelar.
	Trunks []string
	// ByNetwork: jighub habla con jig por red, así que una ventana de todo el proyecto también frena a `jig`.
	ByNetwork bool
	// ByTrunk: además jig entiende el permiso por tronco, así que la de un solo tronco también le frena.
	ByTrunk bool
	// Enforced: jig aplica las ventanas, así que frena todo, también por su socket. NoPasses: y ahí un pase no sirve.
	Enforced, NoPasses bool
	// ProposalsOpen: la de todo el proyecto deja subir versiones de propuestas, porque jig las deja fuera.
	ProposalsOpen bool
	// Removing son las quitadas que jig aún puede estar aplicando.
	Removing []FreezeRow
	Form     FreezeForm
	Error    string
}

// FreezeForm es lo escrito al poner una ventana, para no perderlo si se rechaza.
type FreezeForm struct {
	Trunk, From, Until, Reason, Exempt string
}

// FreezeRow es una ventana en la página.
type FreezeRow struct {
	ID, Scope, From, Until, Reason, By string
	Active, Network                    bool
	// Jig: jig la aplica. Pending: tiene que aplicarla y aún no la tiene; JigError dice por qué, si no la aceptó.
	Jig, Pending bool
	JigError     string
	CanPass      bool
	MyPass       string // hasta cuándo vale el pase abierto de quien mira
	Exempt       []string
	Passes       []FreezePassRow
}

// FreezePassRow es un pase abierto.
type FreezePassRow struct{ Handle, Reason, Until string }

// freezeInputLayouts son las formas en que un navegador manda un campo de fecha y hora.
var freezeInputLayouts = []string{"2006-01-02T15:04", "2006-01-02T15:04:05"}

// freezeTime lee lo escrito como UTC; vacío es el instante cero y lo mal escrito también devuelve false.
func freezeTime(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, true
	}
	for _, l := range freezeInputLayouts {
		if t, err := time.Parse(l, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func freezeScope(trunk string) string {
	if trunk == "" {
		return "Todo el proyecto"
	}
	return "Tronco «" + trunk + "»"
}

func (s *Server) freezeVM(ctx context.Context, ref ProjectRef, u *store.User) (FreezeVM, error) {
	pg, err := s.dbPage(ctx, ref, u, "tronco", "Congelación", Crumb{Label: "Congelación"})
	if err != nil {
		return FreezeVM{}, err
	}
	pg.NoFreezeBanner = true
	vm := FreezeVM{Page: pg, Ref: ref, ByNetwork: s.freeze.ByNetwork, ByTrunk: s.freeze.BlocksJig(ctx, congelacion.Principal)}
	actor := actorOf(u)
	res := authz.ProjectRes(ref.Project)
	member := u != nil && s.authz.Can(ctx, actor, authz.ProjectLand, res)
	vm.Manage = u != nil && actor.IsHuman() && s.authz.Can(ctx, actor, authz.ProjectSettings, res) && !ref.Project.ArchivedAt.Valid
	windows, err := s.freeze.List(ctx, ref.Project.ID)
	if err != nil {
		return FreezeVM{}, err
	}
	vm.Enforced = s.freeze.Enforcement(ctx) == congelacion.ByJig
	vm.NoPasses = s.freeze.PassUseless(ctx)
	vm.ProposalsOpen = s.freeze.ProposalsOpen(ctx)
	now := s.freeze.Now()
	removing, err := s.freeze.Removing(ctx, ref.Project.ID)
	if err != nil {
		return FreezeVM{}, err
	}
	for _, w := range removing {
		vm.Removing = append(vm.Removing, FreezeRow{ID: w.ID.String(), Scope: freezeScope(w.Trunk), From: congelacion.When(w.Starts),
			Until: congelacion.When(w.Ends), Reason: w.Reason, Pending: true})
	}
	for _, w := range windows {
		row := FreezeRow{ID: w.ID.String(), Scope: freezeScope(w.Trunk), From: congelacion.When(w.Starts), Until: congelacion.When(w.Ends),
			Reason: w.Reason, Active: w.Active(now), Network: s.freeze.BlocksJig(ctx, w.Trunk)}
		row.Jig, row.Pending, row.JigError = w.Jig, w.Pending, w.JigError
		if member { // quién puede saltársela y por qué lo hizo es de quienes meten cambios aquí
			row.By, row.Exempt = w.CreatedBy, w.ExemptHandles
			for _, p := range w.Passes {
				row.Passes = append(row.Passes, FreezePassRow{Handle: p.Handle, Reason: p.Reason, Until: congelacion.When(p.Expires)})
				if p.Handle == u.Handle {
					row.MyPass = congelacion.When(p.Expires)
				}
			}
			row.CanPass = !vm.NoPasses && actor.IsHuman() && w.Open(now) && slices.Contains(w.Exempt, actor.ID)
		}
		vm.Rows = append(vm.Rows, row)
	}
	if vm.Manage && s.freeze.TrunkNames != nil {
		if names, err := s.freeze.TrunkNames(ctx, ref.Project.JigdProject); err == nil {
			for _, n := range names {
				if n != congelacion.Principal && !strings.HasPrefix(n, "propuesta/") {
					vm.Trunks = append(vm.Trunks, n)
				}
			}
		}
	}
	return vm, nil
}

func (s *Server) freezeShow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, status int, form FreezeForm, problem string) {
	vm, err := s.freezeVM(r.Context(), ref, u)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las ventanas de congelación", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		vm.FlashKind, vm.Flash = kind, msg
	}
	vm.Form, vm.Error = form, problem
	s.render(w, r, status, freezePageView(vm))
}

func (s *Server) freezePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.freezeShow(w, r, ref, u, http.StatusOK, FreezeForm{}, "")
}

func (s *Server) freezeAdd(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	f := FreezeForm{Trunk: formVal(r, "tronco"), From: formVal(r, "desde"), Until: formVal(r, "hasta"), Reason: formVal(r, "motivo"), Exempt: formVal(r, "excepciones")}
	from, good := freezeTime(f.From)
	until, good2 := freezeTime(f.Until)
	if !good || !good2 {
		s.freezeShow(w, r, ref, u, statusRejected, f, "Escribe las fechas como día y hora, en UTC.")
		return
	}
	who := strings.FieldsFunc(f.Exempt, func(x rune) bool { return x == ',' || x == ';' || unicode.IsSpace(x) })
	win, err := s.freeze.Create(r.Context(), c, ref.Project, congelacion.Input{Trunk: f.Trunk, Starts: from, Ends: until, Reason: f.Reason, Exempt: who})
	if err != nil {
		switch accounts.KindOf(err) {
		case accounts.KindForbidden:
			s.fail(w, r, http.StatusForbidden, "No puedes poner ventanas aquí", err.Error())
		case 0:
			s.logErr(r, err)
			s.freezeShow(w, r, ref, u, http.StatusInternalServerError, f, "No se pudo guardar la ventana. No cambió nada.")
		default:
			s.freezeShow(w, r, ref, u, statusRejected, f, err.Error())
		}
		return
	}
	msg := "Ventana puesta hasta el " + congelacion.When(win.Ends) + "."
	switch {
	case win.Pending:
		msg += " Aún no está aplicada en jig: se reintenta sola. La web y la API de jighub ya la respetan."
	case win.Jig:
		msg += " jig la aplica: frena también lo que entre con jig."
	case win.Trunk != "" && !s.freeze.BlocksJig(r.Context(), win.Trunk):
		msg += " Frena la web y la API de jighub; lo que entre con jig no se frena."
	}
	s.finish(w, r, ref.Base()+"/congelacion", nil, msg)
}

func (s *Server) freezeEnd(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.freeze.End(r.Context(), c, ref.Project, id)
	done := "Ventana quitada."
	if err == nil {
		if left, lerr := s.freeze.Removing(r.Context(), ref.Project.ID); lerr == nil && slices.ContainsFunc(left, func(x congelacion.Window) bool { return x.ID == id }) {
			done = "Ventana quitada en jighub, pero jig aún no la quitó y puede seguir frenando. Se reintenta sola."
		}
	}
	s.finish(w, r, ref.Base()+"/congelacion", err, done)
}

func (s *Server) freezePass(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	pass, err := s.freeze.OpenPass(r.Context(), c, ref.Project, id, formVal(r, "motivo"))
	done := ""
	if err == nil {
		done = "Pase abierto hasta el " + congelacion.When(pass.Expires) + ". Vale para lo que hagas con tu cuenta."
		if pass.Pending {
			done += " jig aún no lo sabe: se reintenta solo y, hasta entonces, puede rechazar tus cambios."
		}
	}
	s.finish(w, r, ref.Base()+"/congelacion", err, done)
}

// ---------- el aviso ----------

type ctxFreeze struct{}

// freezeNav son las pantallas donde se avisa: las del código, el tronco y las propuestas.
var freezeNav = []string{"inicio", "codigo", "tronco", "troncos", "versiones", "cola", "propuestas", "aprobaciones"}

// withFreeze deja en el contexto cómo saber si hay que avisar; solo se lee si la página pinta el aviso.
func (s *Server) withFreeze(r *http.Request, ref ProjectRef) *http.Request {
	if s.freeze == nil {
		return r
	}
	read := func(ctx context.Context) *ui.Banner {
		windows, err := s.freeze.List(ctx, ref.Project.ID)
		if err != nil {
			return nil // el aviso no rompe la página; la puerta frena igual
		}
		now := s.freeze.Now()
		w, ok := congelacion.Notice(windows, now)
		if !ok {
			return nil
		}
		what := "el proyecto"
		if w.Trunk != "" {
			what = "el tronco «" + w.Trunk + "»"
		}
		text := "Congelado " + what + " hasta el " + congelacion.When(w.Ends) + ": " + w.Reason
		if w.Starts.After(now) {
			text = "El " + congelacion.When(w.Starts) + " se congela " + what + ": " + w.Reason
		}
		switch {
		case w.Pending:
			text += " (aún sin aplicar en jig)"
		case w.Trunk != "" && !w.Jig && !s.freeze.BlocksJig(ctx, w.Trunk):
			text += " (lo que entre con jig no se frena)"
		}
		return &ui.Banner{Kind: "aviso", Text: text, Href: ref.Base() + "/congelacion", Link: "Ver la ventana"}
	}
	return r.WithContext(context.WithValue(r.Context(), ctxFreeze{}, read))
}

func freezeBanner(ctx context.Context, active string) *ui.Banner {
	read, ok := ctx.Value(ctxFreeze{}).(func(context.Context) *ui.Banner)
	if !ok || !slices.Contains(freezeNav, active) {
		return nil
	}
	return read(ctx)
}
