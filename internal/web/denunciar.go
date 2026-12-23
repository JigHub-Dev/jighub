package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/fragmentos"
	"jighub/internal/obs"
	"jighub/internal/store"
)

// /reportar: un solo formulario para lo que no tiene el suyo (issues, propuestas, organizaciones, aplicaciones, adjuntos, listas
// y colecciones) y el formulario público para quien no tiene cuenta. No manda correo por cada envío.

func init() {
	reserved["reportar"] = true
	rlsMaint["reportar"] = "reportar un abuso: lo reportado puede ser de cualquier organización; authz decide si quien reporta lo ve"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /reportar", s.publicReportForm)
		g.HandleFunc("POST /reportar", s.publicReportPost)
	})
}

// PublicReportVM es el formulario de /reportar.
type PublicReportVM struct {
	Page
	Address string
	Reasons []community.Reason
	Reason  string
	Detail  string
	Contact string
	Sent    bool
	Anon    bool
	Error   string
}

// reportHref es el enlace para reportar la página path.
func reportHref(path string) string { return "/reportar?direccion=" + url.QueryEscape(path) }

// localAddress deja la dirección reportada como la escribió y, si es de esta instalación, su ruta: la única que la cola enlaza.
func (s *Server) localAddress(raw string) (address, path string) {
	address = strings.TrimSpace(raw)
	rest := strings.TrimPrefix(address, strings.TrimRight(s.cfg.BaseURL, "/"))
	if !strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, "//") || strings.ContainsAny(rest, "\\\r\n\t") {
		return address, ""
	}
	return rest, rest
}

func (s *Server) publicReportVM(r *http.Request) PublicReportVM {
	vm := PublicReportVM{Page: Page{Title: "Reportar un abuso", Visitante: true}, Reasons: community.ReportReasons, Reason: "spam"}
	vm.Anon = true
	if u, ok := s.currentUser(r); ok {
		vm.Page.User, vm.Page.Visitante, vm.Anon = &u, false, false
	}
	return vm
}

func (s *Server) publicReportForm(w http.ResponseWriter, r *http.Request) {
	vm := s.publicReportVM(r)
	vm.Address = clipStr(r.URL.Query().Get("direccion"), 500)
	vm.Sent = r.URL.Query().Get("enviado") == "1"
	s.render(w, r, http.StatusOK, publicReportPage(vm))
}

func (s *Server) publicReportPost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.formOrFail(w, r) {
		return
	}
	vm := s.publicReportVM(r)
	vm.Address, vm.Reason, vm.Detail, vm.Contact = formVal(r, "direccion"), formVal(r, "motivo"), formVal(r, "detalle"), clipStr(formVal(r, "contacto"), 200)
	again := func(msg string) {
		vm.Error = msg
		s.render(w, r, http.StatusUnprocessableEntity, publicReportPage(vm))
	}
	address, path := s.localAddress(vm.Address)
	if address == "" || len(address) > 500 || !community.ValidReason(vm.Reason) {
		again("Escribe la dirección de lo que reportas (hasta 500 caracteres) y elige un motivo.")
		return
	}
	var err error
	if vm.Anon {
		if s.anonReports != nil && !s.anonReports.allow(clientIP(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(time.Hour.Seconds())))
			s.fail(w, r, http.StatusTooManyRequests, "Ya enviaste varios reportes desde esta dirección", "Los recibimos. Puedes enviar más dentro de una hora, o entrar con tu cuenta.")
			return
		}
		detail := vm.Detail
		if vm.Contact != "" {
			detail = "Contacto: " + vm.Contact + "\n" + detail
		}
		// Un fragmento se reconoce también sin cuenta, para que la cola pueda ocultarlo.
		var target []community.ReportInput
		if strings.Contains(address, fragmentsPath+"/") {
			target = []community.ReportInput{s.reportTarget(ctx, nil, address, path)}
		}
		err = s.com.ReportAnonymous(ctx, address, path, vm.Reason, detail, target...)
	} else {
		in := s.reportTarget(ctx, vm.Page.User, address, path)
		in.Reporter, in.Reason, in.Detail = *vm.Page.User, vm.Reason, vm.Detail
		_, err = s.com.Report(ctx, in)
	}
	if vm.Anon && errors.Is(err, community.ErrQuota) { // la cola sin cuenta está llena: que quede otra vía
		msg := "Ahora no podemos recibir más reportes sin cuenta. Entra con la tuya para enviarlo."
		if s.cfg.AbuseContact != "" {
			msg = "Ahora no podemos recibir más reportes sin cuenta. Escribe a " + s.cfg.AbuseContact + " o entra con tu cuenta."
		}
		s.fail(w, r, http.StatusTooManyRequests, "No pudimos recibir el reporte", msg)
		return
	}
	if err != nil {
		if !community.IsUser(err) {
			slog.Error("no se pudo guardar un reporte", "error", err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar el reporte", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
		vm.Error = err.Error() // el cupo del día es un 429 con Retry-After; lo demás, 422
		s.render(w, r, limitStatus(w, r, err, http.StatusUnprocessableEntity), publicReportPage(vm))
		return
	}
	http.Redirect(w, r, "/reportar?enviado=1", http.StatusSeeOther)
}

// reportTarget dice qué es lo que hay en path y quién responde de ello. Lo que quien reporta no puede ver, y lo que no se
// reconoce, va como una dirección suelta a quien administra la instalación: la respuesta es la misma.
func (s *Server) reportTarget(ctx context.Context, u *store.User, address, path string) community.ReportInput {
	out := community.ReportInput{Kind: "url", TargetID: address, Label: address, Href: path}
	parsed, err := url.Parse(path)
	// La dirección de un fragmento no se guarda: se tapa la llave, se reconozca o no lo reportado.
	if strings.Contains(address, fragmentsPath+"/") {
		out.TargetID, out.Label, out.Href = obs.Redact(address), obs.Redact(address), ""
	}
	if path == "" || err != nil {
		return out
	}
	part := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	switch {
	case len(part) == 2 && part[0] == "fragmentos":
		// Solo lo que quien reporta puede leer. `#c-<id>` apunta a un comentario.
		svc := s.frags()
		if f, err := svc.Get(ctx, fragmentos.Of(u), part[1]); err == nil {
			out.Kind, out.TargetID, out.Label, out.TargetUser = "snippet", f.ID.String(), "el fragmento «"+f.Title()+"» de @"+f.OwnerHandle, &f.Owner
			out.Href = reportedHref(f.ID)
			if id, err := uuid.Parse(strings.TrimPrefix(parsed.Fragment, "c-")); err == nil {
				if c, err := svc.CommentByID(ctx, id); err == nil && c.Snippet == f.ID {
					out.Kind, out.TargetID, out.Label, out.TargetUser = "snippet-comment", c.ID.String(), "un comentario de @"+c.AuthorName+" en «"+f.Title()+"»", c.AuthorID
					out.Href += "#c-" + c.ID.String()
				}
			}
		}
		return out
	case len(part) == 3 && part[0] == "oauth" && part[1] == "apps":
		if a, err := s.q.GetOAuthAppAunqueRetirada(ctx, part[2]); err == nil {
			out.Kind, out.TargetID, out.Label, out.Href = "app", a.ID.String(), "la aplicación «"+a.Name+"» ("+a.ClientID+")", ""
			out.TargetUser = a.OwnerUserID
			if out.TargetUser == nil {
				out.TargetUser = a.CreatedBy
			}
		}
		return out
	case len(part) == 2 && part[0] == "u":
		if who, err := s.userByHandle(ctx, part[1]); err == nil && s.canSeeProfile(ctx, u, who) {
			out.Kind, out.TargetID, out.Label, out.TargetUser = "user", who.ID.String(), "@"+who.Handle, &who.ID
		}
		return out
	case len(part) == 2 && part[0] == "colecciones":
		if c, err := s.com.CollectionBySlug(ctx, part[1]); err == nil {
			out.Kind, out.TargetID, out.Label = "collection", c.ID.String(), "la colección «"+c.Title+"»"
		}
		return out
	case len(part) == 4 && part[2] == "listas" && (part[0] == "u" || part[0] == "orgs"):
		// Una lista privada no se reconoce: la respuesta no dice si existe.
		var owner community.Owner
		var by *uuid.UUID
		if part[0] == "u" {
			who, err := s.userByHandle(ctx, part[1])
			if err != nil || !s.canSeeProfile(ctx, u, who) {
				return out
			}
			owner, by = community.UserOwner(who.ID), &who.ID
		} else {
			org, _, err := s.com.OrgTarget(ctx, actorOf(u), part[1], community.TieNone)
			if err != nil {
				return out
			}
			owner = community.OrgOwner(org.ID)
		}
		if l, err := s.com.ListBySlug(ctx, owner, part[3]); err == nil && l.Public {
			out.Kind, out.TargetID, out.Label, out.TargetUser = "list", l.ID.String(), "la lista «"+l.Name+"»", by
		}
		return out
	case len(part) == 1:
		if org, _, err := s.com.OrgTarget(ctx, actorOf(u), part[0], community.TieNone); err == nil {
			out.Kind, out.TargetID, out.Label = "org", org.ID.String(), "la organización "+org.Slug
		}
		return out
	case len(part) < 2:
		return out
	}
	org, err := s.q.GetOrgBySlug(ctx, part[0])
	if err != nil {
		return out
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: part[1]})
	if err != nil || !s.can(ctx, u, authz.ProjectRead, ProjectRef{Org: org, Project: p}) {
		return out
	}
	name := org.Slug + "/" + p.Slug
	if len(part) == 2 {
		out.Kind, out.TargetID, out.Label, out.TargetUser = "project", p.ID.String(), name, p.CreatedBy
		return out
	}
	// Lo de dentro de un proyecto lo atiende quien lo mantiene (o la instalación, si es la denunciada: community.Escalates).
	out.Project, out.TargetUser = &p.ID, p.CreatedBy
	if len(part) == 5 && part[2] == "paquetes" {
		if pkg, err := s.pkgs.Get(ctx, org.ID, part[3], part[4]); err == nil && pkg.ProjectID == p.ID {
			out.Kind, out.TargetID, out.Label = "package", pkg.ID.String(), "el paquete @"+org.Slug+"/"+pkg.Name
		}
	}
	if len(part) == 6 && part[2] == "wiki" && part[3] == "-" && part[4] == "imagen" {
		if id, err := uuid.Parse(part[5]); err == nil {
			if img, err := s.q.GetWikiImageUploader(ctx, store.GetWikiImageUploaderParams{ProjectID: p.ID, ID: id}); err == nil {
				out.Kind, out.TargetID, out.Label, out.TargetUser = "wiki-image", id.String(), "la imagen «"+img.Name+"» de la wiki de "+name, img.UploadedBy
			}
		}
	}
	// Una sugerencia a la wiki solo la reconoce quien la puede leer (quien mantiene).
	if len(part) == 6 && part[2] == "wiki" && part[3] == "-" && part[4] == "sugerencias" {
		if n, err := strconv.ParseInt(part[5], 10, 32); err == nil {
			if v, err := s.wiki.Suggestion(ctx, p, wikiWho(u), int32(n)); err == nil {
				out.Kind, out.TargetID, out.Label, out.TargetUser = "wiki-suggestion", p.ID.String()+":"+part[5], "la sugerencia "+part[5]+" a la wiki de "+name, v.AuthorID
			}
		}
	}
	if len(part) == 4 {
		switch part[2] {
		case "ofrecimientos":
			// Solo lo reconoce quien lo puede leer: quien lo hizo o quien mantiene.
			if id, err := uuid.Parse(part[3]); err == nil && u != nil {
				if o, err := s.com.HelpOfferByID(ctx, p, id); err == nil &&
					(o.UserID == u.ID || o.RootID == u.ID || s.can(ctx, u, authz.ProjectSettings, ProjectRef{Org: org, Project: p})) {
					out.Kind, out.TargetID, out.Label, out.TargetUser = "help-offer", id.String(), "el ofrecimiento de @"+o.Handle+" en "+name, &o.UserID
				}
			}
		case "issues", "propuestas":
			n, err := strconv.ParseInt(part[3], 10, 32)
			if err != nil {
				return out
			}
			if part[2] == "issues" {
				if i, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(n)}); err == nil {
					out.Kind, out.TargetID, out.Label, out.TargetUser = "issue", p.ID.String()+":"+part[3], name+"#"+part[3], i.AuthorID
				}
			} else if pr, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(n)}); err == nil {
				out.Kind, out.TargetID, out.Label, out.TargetUser = "proposal", p.ID.String()+":"+part[3], "la propuesta "+part[3]+" de "+name, pr.AuthorID
			}
		case "versiones":
			if rel, err := s.q.GetRelease(ctx, store.GetReleaseParams{ProjectID: p.ID, Lower: part[3]}); err == nil {
				out.Kind, out.TargetID, out.Label, out.TargetUser = "attachment", rel.ID.String(), "los adjuntos de "+name+" "+rel.Tag, rel.CreatedByID
			}
		}
	}
	return out
}
