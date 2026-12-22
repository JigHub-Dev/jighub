package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Claves filtradas (internal/claves): la página del proyecto, marcar un hallazgo y los ajustes. Ver pide poder entrar cambios
// (no basta con que el proyecto sea público: la lista señalaría las claves a cualquiera); marcar y ajustar, mantener el proyecto.

// secretRows son los hallazgos que enseña la página; los demás están en la API.
const secretRows = 200

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/claves", s.project(s.secretsPage))
		p.HandleFunc("POST /{org}/{proj}/claves/ajustes", s.project(s.writer(authz.ProjectSettings, s.secretsSettings)))
		p.HandleFunc("POST /{org}/{proj}/claves/{id}", s.project(s.writer(authz.ProjectSettings, s.secretsMark)))
	})
	auditLabels[audit.SecretMarked] = "Marcó una clave filtrada"
	auditLabels[audit.SecretSettings] = "Cambió los ajustes de claves filtradas"
}

// wireClaves arma el servicio, le deja revisar lo que jighub hace entrar y conecta la API.
func (s *Server) wireClaves(master []byte) {
	s.claves = &claves.Service{Q: s.q, JD: s.jd, Key: claves.Key(master), Dir: notify.AuthzDirectory{Q: s.q, A: s.authz}}
	if s.jd != nil {
		s.jd.Guard = s.claves
	}
	s.api.SetSecrets(s.claves)
}

// Secrets es el servicio de claves filtradas, para su trabajo en segundo plano.
func (s *Server) Secrets() *claves.Service { return s.claves }

// navSecrets añade «Claves» bajo Seguridad: a quien mantiene el proyecto y a quien ya está en la página.
func navSecrets(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "seguridad" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "claves", Label: "Claves", Icon: "key-round", Href: base + "/claves"})
		}
	}
	return sections
}

// SecretAction es un botón de una fila.
type SecretAction struct{ State, Label string }

// SecretRow es un hallazgo en la página.
type SecretRow struct {
	ID, Label, Hint, Where, FileHref, TxLabel, TxHref, Author, Note, MarkedBy string
	PillKind, PillIcon, PillText                                              string
	Found, MarkedAt                                                           time.Time
	Held                                                                      bool // retenida: no entró
	Actions                                                                   []SecretAction
	Blocked                                                                   string // por qué quien mira no tiene botones
}

// block quita los botones de una clave abierta que quien mira escribió y no puede cerrar.
func (row *SecretRow) block() {
	if row.Held {
		row.Note = "El proyecto retuvo el cambio. Si es una falsa alarma, cuando la marquen repítelo."
	}
	row.Actions = nil
	row.Blocked = "La escribiste tú: la marca otra persona que mantenga el proyecto."
}

// SecretsVM es el dato de la página.
type SecretsVM struct {
	Page
	Rows                              []SecretRow
	Open, Hidden                      int64
	CanManage, Detect, Hold, Full     bool
	Scanned                           bool
	ScannedTip, HistoryLeft           int64
	SkippedBinary, SkippedLarge, Deps int32
	Unchecked                         []string
	UncheckedCount                    int32
}

// Unread dice qué se saltó porque el proyecto no lo entregó o no cabía revisarlo entero; vacío si nada.
func (vm SecretsVM) Unread() string {
	if vm.UncheckedCount == 0 {
		return ""
	}
	list := strings.Join(vm.Unchecked, "; ")
	if more := int(vm.UncheckedCount) - len(vm.Unchecked); more > 0 {
		list += "; y " + strconv.Itoa(more) + " más"
	}
	return "Quedó sin revisar entero, porque el proyecto no lo entregó o trae demasiadas coincidencias: " + list + ". No lo des por revisado: míralo a mano."
}

// Progress dice hasta dónde se revisó.
func (vm SecretsVM) Progress() string {
	switch {
	case !vm.Detect:
		return "La búsqueda está apagada: lo que se vea aquí es de cuando estaba encendida."
	case !vm.Scanned:
		return "Todavía no se revisó este proyecto. Empieza solo en unos minutos."
	}
	// Con sitios saltados no se dice «revisado»: se recorrió, y el aviso de abajo nombra lo que falta.
	verb, gap := "Revisado", ""
	if vm.UncheckedCount > 0 {
		verb, gap = "Recorrido", " Hay partes sin revisar."
	}
	tip := strconv.FormatInt(vm.ScannedTip, 10)
	if vm.HistoryLeft > 0 {
		return verb + " lo que entró hasta @" + tip + ". De la historia anterior queda por mirar desde @" +
			strconv.FormatInt(vm.HistoryLeft, 10) + " hacia atrás." + gap
	}
	return verb + " hasta @" + tip + ", historia incluida." + gap
}

// Skipped dice qué no se miró; vacío si se miró todo.
func (vm SecretsVM) Skipped() string {
	var parts []string
	if n := int(vm.SkippedBinary); n > 0 {
		parts = append(parts, plural(n, "binario", "binarios"))
	}
	if n := int(vm.SkippedLarge); n > 0 {
		parts = append(parts, plural(n, "de más de 1 MiB", "de más de 1 MiB"))
	}
	if n := int(vm.Deps); n > 0 {
		parts = append(parts, plural(n, "de dependencias o generado", "de dependencias o generados"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Archivos que no se miraron, contados por versión: " + strings.Join(parts, ", ") + "."
}

func secretRowOf(base string, f store.ListLeakedSecretsRow) SecretRow {
	id := f.ID.String()
	line := strconv.Itoa(int(f.Line))
	row := SecretRow{ID: id, Label: claves.Label(f.Rule), Hint: f.Hint, Where: f.Path + ", línea " + line,
		MarkedBy: f.StateByHandle, Found: f.FoundAt.Time, MarkedAt: f.StateAt.Time, Held: f.Tx == 0}
	if f.Tx > 0 {
		tx := strconv.FormatInt(f.Tx, 10)
		row.TxLabel, row.TxHref = "@"+tx, base+"/cambio/"+tx
		row.FileHref = base + "/archivo/@" + tx + "/" + escPath(f.Path) + "#L" + line
	}
	if f.Agent != "" {
		row.Author = ui.NombreVisible(f.Agent)
	}
	if f.Human != "" && f.Human != f.Agent {
		if row.Author != "" {
			row.Author += " (" + f.Human + ")"
		} else {
			row.Author = f.Human
		}
	}
	reopen := []SecretAction{{claves.StateOpen, "Volver a abrir"}}
	switch {
	case f.State == claves.StateFalse:
		row.PillKind, row.PillIcon, row.PillText, row.Actions = "neutro", "x", "Falsa alarma", reopen
	case f.State == claves.StateRotated:
		row.PillKind, row.PillIcon, row.PillText, row.Actions = "ok", "check", "Ya cambiada", reopen
	case f.Tx == 0:
		row.PillKind, row.PillIcon, row.PillText = "aviso", "shield-check", "Retenida, no entró"
		row.Note = "El proyecto retuvo el cambio. Si es una falsa alarma, márcala y que lo repitan."
		row.Actions = []SecretAction{{claves.StateFalse, "Es falsa alarma"}}
	default:
		row.PillKind, row.PillIcon, row.PillText = "peligro", "triangle-alert", "Abierta"
		row.Note = claves.Advice(f.Rule)
		row.Actions = []SecretAction{{claves.StateRotated, "Ya la cambié"}, {claves.StateFalse, "Es falsa alarma"}}
	}
	return row
}

func (s *Server) secretsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.can(ctx, u, authz.ProjectLand, ref) {
		s.fail(w, r, http.StatusForbidden, "La lista de claves es de quien contribuye",
			"La ven quienes pueden entrar cambios en este proyecto. Pídele acceso a quien lo mantiene.")
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "claves", "Claves", Crumb{Label: "Claves"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		pg.FlashKind, pg.Flash = kind, msg
	}
	vm := SecretsVM{Page: pg, CanManage: pg.CanSettings}
	if err := s.loadSecrets(r, ref, u.ID, &vm); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer los hallazgos", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	w.Header().Set("Cache-Control", "no-store") // dice dónde hay claves: que no quede guardado
	s.render(w, r, http.StatusOK, secretsView(vm))
}

func (s *Server) loadSecrets(r *http.Request, ref ProjectRef, viewer uuid.UUID, vm *SecretsVM) error {
	ctx, id := r.Context(), ref.Project.ID
	var err error
	if vm.Detect, vm.Hold, err = s.claves.Settings(ctx, id); err != nil {
		return err
	}
	st, err := s.q.GetSecretScanState(ctx, id)
	switch {
	case err == nil && st.JigProject == ref.Project.JigdProject:
		vm.Scanned, vm.ScannedTip, vm.HistoryLeft = true, st.ScannedTip, st.HistoryNext
		vm.SkippedBinary, vm.SkippedLarge, vm.Deps = st.SkippedBinary, st.SkippedLarge, st.SkippedDeps
		vm.Unchecked, vm.UncheckedCount = st.Unchecked, st.UncheckedCount
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	count, err := s.q.CountLeakedSecrets(ctx, id)
	if err != nil {
		return err
	}
	rows, err := s.q.ListLeakedSecrets(ctx, store.ListLeakedSecretsParams{ProjectID: id, MaxRows: secretRows})
	if err != nil {
		return err
	}
	closer := s.claves.Closer(ref.Project, viewer)
	for _, f := range rows {
		row := secretRowOf(ref.Base(), f)
		if vm.CanManage && f.State == claves.StateOpen {
			err := closer.Check(ctx, store.LeakedSecret{Tx: f.Tx, Agent: f.Agent, Human: f.Human})
			switch {
			case errors.Is(err, claves.ErrOwn):
				row.block()
			case err != nil:
				return err
			}
		}
		vm.Rows = append(vm.Rows, row)
	}
	vm.Open, vm.Full = count.OpenCount, count.OpenCount >= claves.MaxOpen
	vm.Hidden = max(count.Total-int64(len(rows)), 0)
	return nil
}

func (s *Server) secretsMark(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	row, err := s.claves.Mark(r.Context(), ref.Project, id, formVal(r, "estado"), u.ID)
	switch {
	case errors.Is(err, claves.ErrOwn):
		s.fail(w, r, http.StatusForbidden, "La marca otra persona", "Esta clave la escribiste tú: la marca otra persona que mantenga el proyecto.")
		return
	case errors.Is(err, claves.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, claves.ErrState):
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudo marcar", "Falló la escritura en la base de datos. Inténtalo en unos segundos.")
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: audit.SecretMarked, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		IP: clientIP(r), Detail: map[string]any{"proyecto": ref.Project.Slug, "estado": row.State, "tipo": row.Rule, "archivo": row.Path}}.By(authz.ActorOf(u)))
	msg := map[string]string{claves.StateFalse: "Marcada como falsa alarma.", claves.StateRotated: "Marcada como ya cambiada.", claves.StateOpen: "Vuelta a abrir."}
	s.avisoSet(w, "ok", msg[row.State])
	http.Redirect(w, r, ref.Base()+"/claves#c-"+id.String(), http.StatusSeeOther)
}

func (s *Server) secretsSettings(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	detect, hold := r.PostFormValue("detectar") != "", r.PostFormValue("retener") != ""
	if err := s.claves.SetSettings(r.Context(), ref.Project.ID, detect, hold); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudieron guardar los ajustes", "Falló la escritura en la base de datos. Inténtalo en unos segundos.")
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: audit.SecretSettings, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		IP: clientIP(r), Detail: map[string]any{"proyecto": ref.Project.Slug, "buscar": detect || hold, "retener": hold}}.By(authz.ActorOf(u)))
	msg := "Ajustes guardados."
	if hold && !detect {
		msg = "Ajustes guardados. Retener necesita buscar: quedaron los dos encendidos."
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, ref.Base()+"/claves", http.StatusSeeOther)
}
