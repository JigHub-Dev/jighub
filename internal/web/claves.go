package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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
	vbase.AuditLabels[audit.SecretMarked] = "Marcó una clave filtrada"
	vbase.AuditLabels[audit.SecretSettings] = "Cambió los ajustes de claves filtradas"
}

// wireClaves arma el servicio, le deja revisar lo que jighub hace entrar y conecta la API.
func (s *Server) wireClaves(huellas []byte) {
	s.claves = &claves.Service{Q: s.q, JD: s.jd, Key: huellas, Dir: notify.AuthzDirectory{Q: s.q, A: s.authz}}
	if s.pool != nil {
		s.claves.Own = func(ctx context.Context, raw string, project uuid.UUID, path string) error {
			return tokens.NotePublished(ctx, s.pool, raw, project, path)
		}
	}
	if s.jd != nil {
		s.jd.Guard = s.claves
		s.accounts.Secrets = s.claves
	}
	s.api.SetSecrets(s.claves)
}

// Secrets es el servicio de claves filtradas, para su trabajo en segundo plano.
func (s *Server) Secrets() *claves.Service { return s.claves }

func secretRowOf(base string, f store.ListLeakedSecretsRow) vcodigo.SecretRow {
	id := f.ID.String()
	line := strconv.Itoa(int(f.Line))
	row := vcodigo.SecretRow{ID: id, Label: claves.Label(f.Rule), Hint: f.Hint, Where: f.Path + ", línea " + line,
		MarkedBy: f.StateByHandle, Found: f.FoundAt.Time, MarkedAt: f.StateAt.Time, Held: f.Tx == 0}
	switch {
	case f.Tx > 0 && f.Trunk != "": // en otro tronco: su @N no es el de estas páginas
		row.Where += " (" + jigd.Ref(f.Trunk, uint64(f.Tx)) + ")"
	case f.Tx > 0:
		tx := strconv.FormatInt(f.Tx, 10)
		row.TxLabel, row.TxHref = "@"+tx, base+"/cambio/"+tx
		row.FileHref = base + "/archivo/@" + tx + "/" + vbase.EscPath(f.Path) + "#L" + line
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
	reopen := []vcodigo.SecretAction{{State: claves.StateOpen, Label: "Volver a abrir"}}
	switch {
	case f.State == claves.StateFalse:
		row.PillKind, row.PillIcon, row.PillText, row.Actions = "neutro", "x", "Falsa alarma", reopen
	case f.State == claves.StateRotated:
		row.PillKind, row.PillIcon, row.PillText, row.Actions = "ok", "check", "Ya cambiada", reopen
	case f.Tx == 0:
		row.PillKind, row.PillIcon, row.PillText = "aviso", "shield-check", "Retenida, no entró"
		row.Note = "El proyecto retuvo el cambio. Si es una falsa alarma, márcala y que lo repitan."
		row.Actions = []vcodigo.SecretAction{{State: claves.StateFalse, Label: "Es falsa alarma"}}
	default:
		row.PillKind, row.PillIcon, row.PillText = "peligro", "triangle-alert", "Abierta"
		row.Note = claves.Advice(f.Rule)
		row.Actions = []vcodigo.SecretAction{{State: claves.StateRotated, Label: "Ya la cambié"}, {State: claves.StateFalse, Label: "Es falsa alarma"}}
	}
	return row
}

func (s *Server) secretsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	pg, err := s.dbPage(ctx, ref, u, "claves", "Claves", vbase.Crumb{Label: "Claves"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, msg := s.avisoTake(w, r); msg != "" {
		pg.FlashKind, pg.Flash = kind, msg
	}
	vm := vcodigo.SecretsVM{Page: pg, CanManage: pg.CanSettings}
	if err := s.loadSecrets(r, ref, u.ID, &vm); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer los hallazgos", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	if (vm.Hold || vm.CanManage) && vm.Flash == "" && !reglaclaves.For(ctx, s.jd, ref.Project.JigdProject).Holds() {
		vm.FlashKind, vm.Flash = "aviso", "En este proyecto la retención de claves no se aplica: la sustituyen las reglas [scan] de jig.toml."
	}
	w.Header().Set("Cache-Control", "no-store") // dice dónde hay claves: que no quede guardado
	s.render(w, r, http.StatusOK, vcodigo.SecretsView(vm))
}

func (s *Server) loadSecrets(r *http.Request, ref vbase.ProjectRef, viewer uuid.UUID, vm *vcodigo.SecretsVM) error {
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
			err := closer.Check(ctx, store.LeakedSecret{Tx: f.Tx, Trunk: f.Trunk, Agent: f.Agent, Human: f.Human})
			switch {
			case errors.Is(err, claves.ErrOwn):
				row.Block()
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

func (s *Server) secretsMark(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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

func (s *Server) secretsSettings(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
