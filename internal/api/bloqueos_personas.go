package api

// Bloqueos personales de la cuenta del token: a quién tiene bloqueado, bloquear y desbloquear. Es lo mismo que el botón del
// perfil y Ajustes → Bloqueados. Solo una persona, con `user.blocks` marcado; cada una ve y cambia los suyos.

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

const blocksPath = "/api/v1/user/blocks"

type blockedAccountJSON struct {
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name"`
	Kind        string    `json:"kind"`
	BlockedAt   time.Time `json:"blocked_at"`
}

type blockListJSON struct {
	Blocks []blockedAccountJSON `json:"blocks"`
}

type blockJSON struct {
	Handle  string `json:"handle"`
	Blocked bool   `json:"blocked"`
}

func (a *API) registerUserBlocks() {
	a.handle("GET "+blocksPath, a.need(a.blockList))
	a.handle("PUT "+blocksPath+"/{user}", a.need(a.blockSet(true)))
	a.handle("DELETE "+blocksPath+"/{user}", a.need(a.blockSet(false)))
}

// blocker deja pasar a la persona con el permiso, sobre su propia cuenta; si no, ya contestó.
func (a *API) blocker(w http.ResponseWriter, r *http.Request, c caller) (*community.Service, store.User, bool) {
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Los bloqueos los hace una persona. Pídeselo a quien responde por ti.")
		return nil, store.User{}, false
	}
	com, good := a.community(w)
	if !good {
		return nil, store.User{}, false
	}
	u, good := a.self(w, r, c, authz.UserBlocks)
	return com, u, good
}

func (a *API) blockList(w http.ResponseWriter, r *http.Request, c caller) {
	_, u, good := a.blocker(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListUserBlocks(r.Context(), community.Root(u))
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := blockListJSON{Blocks: make([]blockedAccountJSON, 0, len(rows))}
	for _, b := range rows {
		out.Blocks = append(out.Blocks, blockedAccountJSON{Handle: b.Handle, DisplayName: b.DisplayName, Kind: b.Kind, BlockedAt: b.CreatedAt.Time})
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

func (a *API) blockSet(block bool) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		com, u, good := a.blocker(w, r, c)
		if !good {
			return
		}
		tie := community.TieNone
		if !block {
			tie = community.TieBlock // se puede desbloquear a quien ya no se ve
		}
		who, _, good := a.profileTarget(w, r, com, c.actor, tie)
		if !good {
			return
		}
		var err error
		if block {
			err = com.BlockUser(r.Context(), u, who)
		} else {
			err = com.UnblockUser(r.Context(), u, community.Root(who))
		}
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		ok(w, blockJSON{Handle: who.Handle, Blocked: block})
	}
}

func init() {
	crossOrg["GET "+blocksPath] = "a quién tiene bloqueado la persona: es de su cuenta, no de una organización"
	crossOrg["PUT "+blocksPath+"/{user}"] = "bloqueo personal, sin organización"
	crossOrg["DELETE "+blocksPath+"/{user}"] = "bloqueo personal, sin organización"
	const who = "Solo una persona, con un token que lleve `user.blocks`; un agente recibe 403."
	docs["GET "+blocksPath] = opDoc{Tag: tCommunity, Summary: "A quién tienes bloqueado", Perm: authz.UserBlocks, Resp: blockListJSON{},
		Desc: who + " Solo tus bloqueos, los más recientes primero."}
	docs["PUT "+blocksPath+"/{user}"] = opDoc{Tag: tCommunity, Summary: "Bloquear a una cuenta", Perm: authz.UserBlocks, Resp: blockJSON{},
		Desc: who + " Alcanza a quien responde por esa cuenta y a todos sus agentes, y dejáis de seguiros. Quitar el bloqueo no devuelve los seguimientos."}
	docs["DELETE "+blocksPath+"/{user}"] = opDoc{Tag: tCommunity, Summary: "Desbloquear a una cuenta", Perm: authz.UserBlocks, Resp: blockJSON{}, Desc: who}
}
