package web

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	vbase.AuditText(audit.VerifyCancelled, textos.EntregaCAudCorridaCancelada)
}

// cancelNote busca si la última cancelación es posterior a lo que se está enseñando.
func (s *Server) cancelNote(ctx context.Context, p store.Project, vm vcuentas.VerifyVM, member bool) *vcuentas.CancelNote {
	since := time.Now().Add(-7 * 24 * time.Hour)
	switch {
	case vm.Running:
		if vm.RunSince.IsZero() {
			return nil
		}
		since = vm.RunSince
	case vm.LastRun != nil && vm.LastRun.At.After(since):
		since = vm.LastRun.At
	}
	row, err := s.q.LastProjectAction(ctx, store.LastProjectActionParams{ResourceID: p.ID.String(), Action: audit.VerifyCancelled, At: tstz(since)})
	if err != nil {
		return nil
	}
	note := &vcuentas.CancelNote{At: row.At.Time, Stopping: vm.Running}
	if member {
		note.Who = row.Who
	}
	return note
}

// forgetVerify olvida lo que la web tenía guardado del verificador: la corrida se canceló, por la web o por la API.
func (s *Server) forgetVerify(p store.Project) {
	j := p.JigdProject
	s.cache.drop("status:"+j, "verifyfull:"+j, "runs:"+j+"#", "refresh:"+j)
}

// cancelVerify detiene la corrida en marcha. Puede hacerlo quien mantiene el proyecto (la clase de jig para pedirla es `admin`).
func (s *Server) cancelVerify(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, textos.EntregaCNoCancelasLaCorrida.T(ctx), textos.EntregaCHayQueMantener.T(ctx))
		return
	}
	ctx, cancel := jigd.Uncut(ctx) // jig puede detener la corrida aunque se corte la petición, y tiene que constar
	defer cancel()
	res, err := s.jd.VerifyCancel(ctx, ref.Project.JigdProject)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	result := "nada"
	if res.Cancelled {
		result = "cancelada"
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.VerifyCancelled, ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
			Detail: map[string]any{"punta": res.Tip, "fase": res.Phase}}.By(actorOf(u)))
	}
	s.forgetVerify(ref.Project)
	http.Redirect(w, r, ref.Base()+"/verificacion?corrida="+result, http.StatusSeeOther)
}
