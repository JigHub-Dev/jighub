package web

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/revert"
	"jighub/internal/store"
)

// Revertir un cambio desde su página (docs/CODIGO.md, «Revertir un cambio»). La regla está en internal/revert: aquí, quién puede,
// la página que enseña qué se deshace y la confirmación con el motivo.

// maxRevertDiffs es cuántos archivos enseñan su diff en la página; del resto se dice qué les pasa.
const maxRevertDiffs = 30

func init() {
	flashTexts["revertido-ok"] = [2]string{"ok", "La reversión entró al tronco. El cambio revertido sigue en la historia y este lo enlaza."}
	auditLabels["code.revert"] = "Revirtió un cambio"
}

func (s *Server) registerRevertir(p *http.ServeMux) {
	const b = "/{org}/{proj}/cambio/{tx}/revertir"
	p.HandleFunc("GET "+b, s.project(s.revertOpen))
	// writer(project.propose) pone el tope del cuerpo y los bloqueos de la comunidad, como al editar; revertGate exige `project.land`.
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectPropose, s.revertPost)))
	s.registerRevertirVarios(p)
}

// forgetReverted olvida lo guardado al revertir @tx: la punta se movió y sin ello la página del cambio nuevo diría que «todavía no
// existe» y la de @tx, que nadie lo ha revertido.
func (s *Server) forgetReverted(p store.Project, tx uint64) {
	s.cache.drop("status:"+jigKey(p), "refresh:"+jigKey(p), "show:"+jigKey(p)+":"+strconv.FormatUint(tx, 10))
}

func (s *Server) reverter() revert.Service { return revert.Service{JD: s.jd, Q: s.q} }

// revertHref es el botón «Revertir» de la página de @tx; vacío para quien no puede.
func (s *Server) revertHref(r *http.Request, ref ProjectRef, u *store.User, tx uint64) string {
	if u == nil || tx <= 1 || ref.Project.ArchivedAt.Valid || !s.can(r.Context(), u, authz.ProjectLand, ref) || s.otroTronco(r, ref.Project) != "" {
		return ""
	}
	return txHref(ref.Base(), tx) + "/revertir"
}

// RevertirFile es lo que le pasa a un archivo al revertir.
type RevertirFile struct {
	Path, What     string
	Lines          []DiffLine // del archivo como lo dejó @N a como vuelve a quedar
	Added, Removed int
	Hidden         int
	Note           string
}

// RevertirVM es la página que enseña una reversión y la confirma.
type RevertirVM struct {
	Page
	Tx                 uint64
	Motive             string // el de @N
	Project            string // «/organización/proyecto»
	Action, CancelHref string
	Reason, Alert      string
	Key                string // identifica este envío: repetido, jig contesta lo de la primera vez
	Nothing            string // por qué no hay nada que revertir
	Clashes            []proposals.Clash
	Later              []uint64 // los @N posteriores que chocan, del más nuevo al más viejo
	Zones              []string
	Files              []RevertirFile
	// Blocked dice por qué aquí no se revierte solo (revisión exigida); vacío si se puede.
	Blocked string
}

// OpenFiles dice si los diffs salen desplegados: con pocos archivos.
func (vm RevertirVM) OpenFiles() bool { return len(vm.Files) <= 5 }

// RevertirPendingVM es la página de una reversión que una zona protegida retuvo.
type RevertirPendingVM struct {
	Page
	Tx            uint64
	Approval      string
	ApprovalsHref string
	CanApprove    bool
	BackHref      string
}

func (s *Server) revertGate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (uint64, bool) {
	switch {
	case u == nil:
		s.toLogin(w, r)
		return 0, false
	case !s.can(r.Context(), u, authz.ProjectLand, ref):
		s.deny(w, r, ref)
		return 0, false
	case ref.Project.ArchivedAt.Valid:
		s.fail(w, r, http.StatusForbidden, "Este proyecto está archivado", "Un proyecto archivado es de solo lectura. Quien es dueño puede reabrirlo en Ajustes → Avanzado.")
		return 0, false
	}
	if t := s.otroTronco(r, ref.Project); t != "" {
		s.fail(w, r, http.StatusNotFound, "Revertir solo cubre principal", "En el tronco "+t+" se revierte con jig.")
		return 0, false
	}
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
	}
	return tx, ok
}

// revertFail responde a un fallo que no deja ni pintar la página de la reversión.
func (s *Server) revertFail(w http.ResponseWriter, r *http.Request, err error) {
	if e := revert.Explain(err); e != nil && !jigd.IsNotFound(err) {
		s.fail(w, r, e.Status, "No se puede revertir desde aquí", e.Msg)
		return
	}
	s.jigdFail(w, r, err)
}

// revertVM arma la página. plan es nil si @tx ya no tiene nada que deshacer (why dice por qué).
func (s *Server) revertVM(ctx context.Context, ref ProjectRef, u store.User, tx uint64, plan *revert.Plan) (RevertirVM, error) {
	n := "@" + strconv.FormatUint(tx, 10)
	base := txHref(ref.Base(), tx)
	pg, err := s.projectPage(ctx, ref, &u, "tronco", "Revertir "+n,
		Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: n, Href: base}, Crumb{Label: "Revertir"})
	if err != nil {
		return RevertirVM{}, err
	}
	vm := RevertirVM{Page: pg, Tx: tx, Project: ref.Base(), Action: base + "/revertir", CancelHref: base, Key: rand.Text()}
	if plan != nil {
		vm.Motive = plan.Motive
		s.titleMotives(ctx, ref.Project.ID, &vm.Motive)
		vm.Files, err = s.revertFiles(ctx, ref.Project.JigdProject, *plan)
	}
	return vm, err
}

// revertFiles dice, archivo por archivo, qué se deshace: el diff va de como lo dejó @N a como estaba antes.
func (s *Server) revertFiles(ctx context.Context, project string, plan revert.Plan) ([]RevertirFile, error) {
	out := make([]RevertirFile, 0, len(plan.Changes))
	diffCtx, cancel := context.WithTimeout(ctx, 10*time.Second) // comparar, en total, para toda la página
	defer cancel()
	for i, c := range plan.Changes {
		f := RevertirFile{Path: c.Path}
		from := c.Path
		switch c.Op {
		case "add":
			f.What = "se borra: lo creó este cambio"
		case "delete":
			f.What = "vuelve: este cambio lo borró"
		case "rename":
			from = c.From
			f.What = "vuelve a llamarse " + c.From
		default:
			f.What = "vuelve a como estaba"
		}
		if i >= maxRevertDiffs {
			out = append(out, f)
			continue
		}
		now, err := s.editSnapshot(ctx, project, plan.Tx, c.Path)
		if err != nil {
			return nil, err
		}
		was, err := s.editSnapshot(ctx, project, plan.Parent, from)
		if err != nil {
			return nil, err
		}
		switch {
		case was.Kind == "symlink" || now.Kind == "symlink":
			f.Note = "Es un enlace simbólico."
		case now.TooBig || was.TooBig || editableText(now.Content) != "" || editableText(was.Content) != "":
			f.Note = "Binario o de más de 1 MiB: vuelve entero a la versión anterior, sin diff."
		default:
			f.Lines, f.Added, f.Removed, f.Hidden = diffOf(diffCtx, toLF(string(now.Content)), toLF(string(was.Content)))
			if len(f.Lines) == 0 {
				f.Note = "Sin cambios de texto."
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// showClashes pone en la página los choques y qué cambios posteriores habría que revertir antes.
func (vm *RevertirVM) showClashes(clashes []proposals.Clash) {
	vm.Clashes = clashes
	for _, c := range clashes {
		for _, tx := range c.Txs {
			if !slices.Contains(vm.Later, tx) {
				vm.Later = append(vm.Later, tx)
			}
		}
	}
	slices.Sort(vm.Later)
	slices.Reverse(vm.Later)
}

// revertPreview lee el plan y lo ensaya, y pinta la página con lo que pasaría; alert y reason son de un envío anterior.
func (s *Server) revertPreview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, tx uint64, status int, reason, alert string) {
	ctx := r.Context()
	svc := s.reverter()
	var shown *revert.Plan
	var preview revert.Preview
	nothing := ""
	plan, err := svc.Prepare(ctx, ref.Project.JigdProject, tx)
	var own *revert.Error
	switch {
	case errors.As(err, &own) && own.Code == revert.CodeNothing:
		nothing = own.Msg
	case err != nil:
		s.revertFail(w, r, err)
		return
	default:
		if preview, err = svc.Rehearse(ctx, ref.Project.JigdProject, plan, u); err != nil {
			s.revertFail(w, r, err)
			return
		}
		shown = &plan
		if preview.Nothing {
			shown, nothing = nil, revert.Nothing(tx).Msg
		}
	}
	vm, err := s.revertVM(ctx, ref, u, tx, shown)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Reason, vm.Alert, vm.Nothing, vm.Zones = reason, alert, nothing, preview.Zones
	if shown != nil {
		var review *jigd.ReviewError
		switch err := s.jd.CheckRevert(ctx, ref.Project.JigdProject, tx); {
		case errors.As(err, &review):
			vm.Blocked, vm.Alert = review.UserMessage(), ""
		case err != nil:
			s.jigdFail(w, r, err)
			return
		}
	}
	vm.showClashes(preview.Clashes)
	s.render(w, r, status, revertPage(vm))
}

func (s *Server) revertOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	tx, ok := s.revertGate(w, r, ref, u)
	if !ok {
		return
	}
	if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiadas vistas previas seguidas", overRate(w, r, view, u.ID.String(), editViews))
		return
	}
	s.revertPreview(w, r, ref, *u, tx, http.StatusOK, "", "")
}

func (s *Server) revertPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	tx, ok := s.revertGate(w, r, ref, &u)
	if !ok {
		return
	}
	reason := strings.TrimSpace(r.PostFormValue("motivo"))
	if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Has hecho muchos cambios seguidos", overRate(w, r, save, u.ID.String(), editSaves))
		return
	}
	if msg := revert.CheckReason(reason); msg != "" {
		s.revertPreview(w, r, ref, u, tx, http.StatusUnprocessableEntity, reason, msg)
		return
	}
	// Los frenos de entrada (tokens/puerta.go): `revert` no pasa por la guardia de `land`, se pregunta aquí.
	if err := s.entryAllowed(ctx, ref.Project.JigdProject, "", 0); err != nil {
		var shut *jigd.ClosedGate
		if !errors.As(err, &shut) {
			s.logErr(r, err)
			s.revertFail(w, r, err)
			return
		}
		s.revertPreview(w, r, ref, u, tx, http.StatusForbidden, reason, shut.Motivo)
		return
	}
	svc := s.reverter()
	plan, err := svc.Prepare(ctx, ref.Project.JigdProject, tx)
	if err != nil {
		s.revertFail(w, r, err)
		return
	}
	out, err := svc.Apply(ctx, ref.Project, plan, u, reason, r.PostFormValue("envio"))
	if err != nil {
		var clash *revert.ClashError
		var own *revert.Error
		switch {
		case errors.As(err, &clash):
			vm, verr := s.revertVM(ctx, ref, u, tx, &plan)
			if verr != nil {
				s.jigdFail(w, r, verr)
				return
			}
			vm.Reason = reason
			vm.showClashes(clash.Clashes)
			s.render(w, r, http.StatusConflict, revertPage(vm))
		case errors.As(err, &own) && own.Code == revert.CodeNothing:
			vm, verr := s.revertVM(ctx, ref, u, tx, nil)
			if verr != nil {
				s.jigdFail(w, r, verr)
				return
			}
			vm.Nothing = own.Msg
			s.render(w, r, http.StatusConflict, revertPage(vm))
		default:
			e := revert.Explain(err)
			if e == nil {
				s.logErr(r, err)
				s.jigdFail(w, r, err)
				return
			}
			s.revertPreview(w, r, ref, u, tx, e.Status, reason, e.Msg)
		}
		return
	}
	detail := map[string]any{"reverts": tx, "proyecto": ref.Project.Slug}
	if out.Pending {
		detail["pending"], detail["approval"] = true, out.Approval
	} else {
		detail["tx"] = out.Tx
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
	s.forgetReverted(ref.Project, tx)
	if !out.Pending {
		s.setFlash(w, "revertido-ok")
		http.Redirect(w, r, txHref(ref.Base(), out.Tx), http.StatusSeeOther)
		return
	}
	pg, err := s.projectPage(ctx, ref, &u, "tronco", "Reversión retenida", Crumb{Label: "Reversión retenida"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, revertPendingPage(RevertirPendingVM{Page: pg, Tx: tx, Approval: out.Approval, ApprovalsHref: ref.Base() + "/aprobaciones",
		CanApprove: s.can(ctx, &u, authz.ProjectApprove, ref), BackHref: txHref(ref.Base(), tx)}))
}
