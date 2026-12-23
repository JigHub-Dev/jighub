package api

// Fijar una discusión arriba de la lista, por el `pinned` de PATCH (en la web es el botón de quien modera). Es ordenar, como
// cambiar de categoría: la persona que mantiene o el agente que puede cambiar los ajustes (discussionOrganizer).

import (
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// pinDiscussion fija o suelta d. Ya está comprobado que quien llama mantiene. Devuelve false si ya contestó.
func (a *API) pinDiscussion(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, p store.Project, d store.Discussion, pinned bool) bool {
	changed, err := a.d.Q.SetDiscussionPinned(r.Context(), store.SetDiscussionPinnedParams{ProjectID: d.ProjectID, Number: d.Number, Pinned: pinned})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo cambiar la discusión.")
		return false
	}
	if changed == 0 && pinned { // la ocultaron desde que se leyó
		fail(w, http.StatusUnprocessableEntity, "invalid", "Una discusión oculta no se puede fijar.")
		return false
	}
	action := "discussion.unpin"
	if pinned {
		action = "discussion.pin"
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + strconv.Itoa(int(d.Number)), IP: c.ip}.By(c.actor))
	return true
}
