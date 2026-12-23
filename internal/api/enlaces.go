package api

// Enlazar a mano un cambio, un issue o una propuesta con lo demás que admite la web: «@12», «#7», «proyecto@3». Leer pide leer
// el proyecto; poner y quitar, project.land, como en la web.
//
//	GET|POST /api/v1/projects/{org}/{project}/changes/{tx}/links        DELETE …/links/{id}
//	GET|POST /api/v1/projects/{org}/{project}/issues/{number}/links     DELETE …/links/{id}
//	GET|POST /api/v1/projects/{org}/{project}/proposals/{number}/links  DELETE …/links/{id}
//
// «Citado desde»: quién escribió `@12`, `#7` u `org/proyecto#7` apuntando aquí, solo de lo que quien llama puede leer.
//
//	GET /api/v1/projects/{org}/{project}/{changes/{tx}|issues/{number}|proposals/{number}}/cited-by

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

type linkJSON struct {
	ID       int64  `json:"id"`
	Rel      string `json:"rel"`      // relates | fixes | follows
	Incoming bool   `json:"incoming"` // lo puso el otro lado: se quita desde allí
	Kind     string `json:"kind"`
	Ref      string `json:"ref"` // @12, #7, proyecto@3
	Title    string `json:"title,omitempty"`
	URL      string `json:"url"`
}

type linksOut struct {
	Links []linkJSON `json:"links"`
}

type linkIn struct {
	Target string `json:"target"`        // @12, #7 o proyecto@3
	Rel    string `json:"rel,omitempty"` // relates (por defecto) | fixes | follows
}

// linkOn es de qué son los enlaces: el nombre de su tipo en las conversaciones.
type linkOn string

const (
	linksOfChange   linkOn = "land"
	linksOfIssue    linkOn = "issue"
	linksOfProposal linkOn = "proposal"
)

func (a *API) registerLinks() {
	b := "/api/v1/projects/{org}/{project}"
	for _, x := range []struct {
		path string
		on   linkOn
	}{{"/changes/{tx}/links", linksOfChange}, {"/issues/{number}/links", linksOfIssue}, {"/proposals/{number}/links", linksOfProposal}} {
		a.handle("GET "+b+x.path, a.any(a.readable(a.linkList(x.on))))
		a.handle("POST "+b+x.path, a.need(a.readable(a.linkAdd(x.on))))
		a.handle("DELETE "+b+x.path+"/{id}", a.need(a.readable(a.linkRemove(x.on))))
	}
	a.handle("GET "+b+"/changes/{tx}/cited-by", a.any(a.citedBy("land")))
	a.handle("GET "+b+"/issues/{number}/cited-by", a.any(a.citedBy("issue")))
	a.handle("GET "+b+"/proposals/{number}/cited-by", a.any(a.citedBy("proposal")))
}

type citedByJSON struct {
	Ref         string    `json:"ref"` // @12, #7, proyecto#7
	Kind        string    `json:"kind"`
	Title       string    `json:"title,omitempty"`
	URL         string    `json:"url"`
	FromComment bool      `json:"from_comment"` // está en un comentario o una descripción, no en el motivo de un cambio
	At          time.Time `json:"at"`
}

type citationsOut struct {
	CitedBy []citedByJSON `json:"cited_by"`
}

func (a *API) citedBy(kind string) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		_, sub, good := a.linkSubject(w, r, c, linkOn(kind), false)
		if !good {
			return
		}
		list, err := a.iss.Conv.CitedBy(r.Context(), sub)
		if err != nil {
			a.failConv(w, err)
			return
		}
		out := citationsOut{CitedBy: []citedByJSON{}}
		for _, x := range list {
			out.CitedBy = append(out.CitedBy, citedByJSON{Ref: x.Label, Kind: x.KindLabel, Title: x.Title, URL: a.webURL(x.Href), FromComment: x.FromComment, At: x.At})
		}
		ok(w, out)
	}
}

// linkSubject lee el cambio, el issue o la propuesta de la ruta. write pide project.land antes de decir si existe.
func (a *API) linkSubject(w http.ResponseWriter, r *http.Request, c caller, on linkOn, write bool) (store.Project, conv.Subject, bool) {
	none := conv.Subject{}
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return p, none, false
	}
	if a.iss.Conv == nil || a.iss.Issues == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los enlaces no están disponibles.")
		return p, none, false
	}
	if write && !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return p, none, false
	}
	if on == linksOfChange {
		tx, good := txParam(w, r)
		if !good {
			return p, none, false
		}
		if !a.landExists(r.Context(), p, tx) {
			fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
			return p, none, false
		}
		return p, a.landSubject(cp, tx), true
	}
	if on == linksOfProposal {
		n, err := strconv.Atoi(r.PathValue("number"))
		key, found := strconv.Itoa(n), false
		if err != nil || n < 1 {
			fail(w, http.StatusNotFound, "not_found", "No existe esa propuesta.")
			return p, none, false
		}
		if k, ok := a.iss.Conv.KindOf(string(on)); ok && k.Exists != nil {
			if found, err = k.Exists(r.Context(), a.d.Q, p.ID, key); err != nil {
				a.failConv(w, err)
				return p, none, false
			}
		}
		if !found {
			fail(w, http.StatusNotFound, "not_found", "No existe esa propuesta.")
			return p, none, false
		}
		return p, conv.Subject{Project: cp, Kind: string(on), Key: key}, true
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return p, none, false
	}
	if _, err := a.iss.Issues.Get(r.Context(), cp, n); err != nil {
		a.failIssue(w, err)
		return p, none, false
	}
	return p, issues.Subject(cp, n), true
}

func (a *API) linksDone(w http.ResponseWriter, r *http.Request, p store.Project, sub conv.Subject) {
	list, err := a.iss.Conv.Links(r.Context(), sub)
	if err != nil {
		a.failLink(w, err)
		return
	}
	out := linksOut{Links: []linkJSON{}}
	for _, l := range list {
		// Con los issues apagados, sus enlaces no se enseñan.
		if p.IssuesOff && strings.Contains(l.Label, "#") {
			continue
		}
		out.Links = append(out.Links, linkJSON{ID: l.ID, Rel: l.Rel, Incoming: l.Incoming, Kind: l.Kind, Ref: l.Label, Title: l.Title, URL: a.webURL(l.Href)})
	}
	ok(w, out)
}

func (a *API) linkList(on linkOn) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		p, sub, good := a.linkSubject(w, r, c, on, false)
		if !good {
			return
		}
		a.linksDone(w, r, p, sub)
	}
}

func (a *API) linkAdd(on linkOn) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		var in linkIn
		if !readJSON(w, r, &in) {
			return
		}
		p, sub, good := a.linkSubject(w, r, c, on, true)
		if !good {
			return
		}
		if p.IssuesOff && strings.Contains(in.Target, "#") {
			fail(w, http.StatusNotFound, "section_off", "Este proyecto tiene apagada la sección Issues.")
			return
		}
		if in.Rel == "" {
			in.Rel = "relates"
		}
		// Como en la web: quien puede entrar cambios sigue escribiendo en lo bloqueado.
		ctx := conv.WithModerator(r.Context())
		if err := a.iss.Conv.AddLink(ctx, sub, c.convActor(), in.Rel, in.Target); err != nil {
			a.failLink(w, err)
			return
		}
		a.auditLink(r, c, p, audit.LinkAdded, sub, map[string]any{"destino": in.Target, "relación": in.Rel})
		a.linksDone(w, r, p, sub)
	}
}

func (a *API) linkRemove(on linkOn) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		p, sub, good := a.linkSubject(w, r, c, on, true)
		if !good {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fail(w, http.StatusNotFound, "not_found", "No existe ese enlace.")
			return
		}
		if err := a.iss.Conv.RemoveLink(conv.WithModerator(r.Context()), sub, c.convActor(), id); err != nil {
			a.failLink(w, err)
			return
		}
		a.auditLink(r, c, p, audit.LinkRemoved, sub, map[string]any{"enlace": id})
		a.linksDone(w, r, p, sub)
	}
}

func (a *API) auditLink(r *http.Request, c caller, p store.Project, action string, sub conv.Subject, detail map[string]any) {
	detail["proyecto"] = p.Slug
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: sub.Kind, ResourceID: sub.Key, Detail: detail, IP: c.ip}.By(c.actor))
}

func (a *API) failLink(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conv.ErrBadLink):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, conv.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe ese enlace.")
	default:
		a.failConv(w, err)
	}
}

func init() {
	for _, x := range []struct{ path, tag, what string }{{"/changes/{tx}", tConv, "un cambio"}, {"/issues/{number}", tIssues, "un issue"}, {"/proposals/{number}", tConv, "una propuesta"}} {
		docs["GET "+projectGroup+x.path+"/cited-by"] = opDoc{Tag: x.tag, Summary: "Desde dónde se cita " + x.what, Public: true, Perm: authz.ProjectRead, Resp: citationsOut{},
			Desc: "Cambios, issues, propuestas y discusiones que lo nombran, uno por sitio (las 200 citas más recientes). Lo que quien llama no lee no sale ni se cuenta."}
	}
	for _, x := range []struct{ path, tag, what string }{{"/changes/{tx}/links", tConv, "un cambio"}, {"/issues/{number}/links", tIssues, "un issue"}, {"/proposals/{number}/links", tProps, "una propuesta"}} {
		docs["GET "+projectGroup+x.path] = opDoc{Tag: x.tag, Summary: "Enlaces de " + x.what, Public: true, Perm: authz.ProjectRead, Resp: linksOut{},
			Desc: "Los puestos a mano, salientes y entrantes (`incoming`). Los de proyectos que quien llama no lee no salen."}
		docs["POST "+projectGroup+x.path] = opDoc{Tag: x.tag, Summary: "Enlazar " + x.what, Perm: authz.ProjectLand, Body: linkIn{}, Resp: linksOut{},
			Desc: "`target`: `@12`, `#7` o `proyecto@3` (de la misma organización). `rel`: `relates` (por defecto), `fixes` o `follows`. Repetirlo no lo duplica."}
		docs["DELETE "+projectGroup+x.path+"/{id}"] = opDoc{Tag: x.tag, Summary: "Quitar un enlace de " + x.what, Perm: authz.ProjectLand, Resp: linksOut{},
			Desc: "Solo los que salen de aquí; uno entrante se quita desde el otro lado."}
	}
}
