package api

// Trasladar una discusión a otro proyecto de la misma organización (internal/issues/traslado_discusion.go). Es de quien
// mantiene los dos (project.settings); a un agente se le pide a él y a quien responde por él.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const discussionTransferPath = discussionsBase + "/{number}/transfer"

func init() {
	docs["POST "+projectGroup+"/discussions/{number}/transfer"] = opDoc{Tag: tDiscs, Summary: "Trasladar una discusión a otro proyecto", Perm: authz.ProjectSettings, Body: discussionTransferIn{}, Resp: discussionTransferOut{}, Status: 201,
		Desc: "`project` es el slug del destino, de la misma organización. Pasan las respuestas, reacciones, votos, encuesta, respuesta aceptada y seguidores; lo oculto y lo borrado, no. La de origen queda cerrada y sin contenido y su dirección lleva a la nueva. `category` (slug) es opcional. Si el destino lo lee más gente (de privado a público), sin `confirm_visibility` responde 409 `confirm_visibility` y no cambia nada. **Solo quien mantiene los dos proyectos** (persona, o agente cuyo responsable mantiene)."}
}

func (a *API) registerDiscussionTransfer() {
	a.handle("POST "+discussionTransferPath, a.need(a.discussionTransfer))
}

type discussionTransferIn struct {
	Project           string `json:"project"`            // slug del destino
	Category          string `json:"category,omitempty"` // slug de la categoría del destino
	ConfirmVisibility bool   `json:"confirm_visibility,omitempty"`
}

type discussionTransferOut struct {
	Org             string   `json:"org"`
	Project         string   `json:"project"`
	Number          int      `json:"number"`
	URL             string   `json:"url"`
	Category        string   `json:"category"`
	CarriedComments int      `json:"carried_comments"`
	LostLabels      []string `json:"lost_labels,omitempty"`
	AnswerLost      bool     `json:"answer_lost,omitempty"` // la respuesta aceptada estaba oculta o borrada
	TransferredFrom string   `json:"transferred_from"`      // «proyecto#n» de origen
}

func (a *API) discussionTransfer(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if a.iss.Issues == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de issues no está disponible.")
		return
	}
	ctx := r.Context()
	if !a.d.Authz.CanBacked(ctx, c.actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	var in discussionTransferIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Project == "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `project`: el proyecto al que se traslada.", campoerr.Dato{Field: "project", Expected: "el slug del proyecto de destino"})
		return
	}
	dest, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: in.Project})
	if sinLeer(w, r, err) {
		return
	}
	if err != nil || !a.can(ctx, c, authz.ProjectRead, dest) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto en la organización o no tienes acceso.")
		return
	}
	if !a.d.Authz.CanBacked(ctx, c.actor, authz.ProjectSettings, authz.ProjectRes(dest)) {
		a.deny(w, r, c, authz.ProjectSettings, "project", dest.ID.String())
		return
	}
	if dest.DiscussionsOn { // un destino sin discusiones todavía no tiene categorías
		if _, err := a.com.Com.Categories(ctx, dest.ID); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las categorías del destino.")
			return
		}
	}
	dcp := conv.Project{ID: dest.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: dest.Slug}
	res, err := a.iss.Issues.TransferDiscussion(ctx, cp, int(d.Number), dcp, c.convActor(), issues.DiscussionMoveInput{Category: in.Category, ConfirmWider: in.ConfirmVisibility})
	if err != nil {
		a.failDiscussionTransfer(w, err)
		return
	}
	a.au.Log(ctx, audit.Event{
		OrgID: &org.ID, Action: audit.DiscussionTransferred, ResourceKind: "discussion", IP: c.ip,
		ResourceID: p.ID.String() + ":" + strconv.Itoa(int(d.Number)),
		Detail:     map[string]any{"destino": org.Slug + "/" + dest.Slug + "#" + strconv.Itoa(res.Number), "origen": "api"},
	}.By(c.actor))
	out := discussionTransferOut{
		Org: org.Slug, Project: dest.Slug, Number: res.Number, URL: a.discussionURL(org, dest, int32(res.Number)), Category: res.Category,
		CarriedComments: res.Comments, LostLabels: res.LostLabels, AnswerLost: res.AnswerLost, TransferredFrom: p.Slug + "#" + strconv.Itoa(int(d.Number)),
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) failDiscussionTransfer(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, issues.ErrDiscussionNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
	case errors.Is(err, issues.ErrDiscussionSame), errors.Is(err, issues.ErrDiscussionProject), errors.Is(err, issues.ErrDiscussionCategory):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
	case errors.Is(err, issues.ErrDiscussionWider):
		failDetails(w, http.StatusConflict, "confirm_visibility",
			err.Error()+". Si quien te lo pide lo acepta, repite con `confirm_visibility`: true (en `jh`, --publicar).", withSet(nil, "confirm_visibility", true))
	case errors.Is(err, issues.ErrDiscussionMoved), errors.Is(err, issues.ErrDiscussionChanged):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrDiscussionHidden), errors.Is(err, issues.ErrDiscussionReported): // su texto ya dice qué hacer
		fail(w, http.StatusConflict, "conflict", err.Error()+".")
	default:
		a.failConv(w, err)
	}
}

// discussionMoves pone en la ficha de dónde vino la discusión y a dónde fue, solo con proyectos que quien llama lee.
func (a *API) discussionMoves(ctx context.Context, out *discussionJSON, org store.Organization, cp conv.Project, number int32) error {
	if a.iss.Issues == nil {
		return nil
	}
	m, moved, err := a.iss.Issues.DiscussionMovedTo(ctx, cp.ID, int(number))
	if err != nil {
		return err
	}
	if moved && conv.CanRead(ctx, cp.ID, m.ToProjectID) {
		out.MovedTo = &movedJSON{Project: m.ToProject, Number: m.ToNumber,
			URL: a.discussionURL(org, store.Project{ID: m.ToProjectID, OrgID: org.ID, Slug: m.ToProject}, int32(m.ToNumber))}
	}
	info, err := a.iss.Issues.DiscussionTransferInfo(ctx, cp, int(number))
	if err != nil {
		return err
	}
	if f := info.From; f != nil && !f.Hidden {
		out.MovedFrom = &movedJSON{Project: f.Project, Number: f.Number, URL: a.discussionURL(org, store.Project{OrgID: org.ID, Slug: f.Project}, int32(f.Number))}
	}
	return nil
}
