package api

// La prueba de un pedido (internal/issues/pedido_prueba.go): qué cambia para quien usa el producto, capturas antes y después,
// un enlace para probarlo y los @N que demuestra. Cada pedido tiene como mucho una vigente. La lee quien puede leer el
// proyecto; la escribe y la quita quien puede entrar cambios. Las capturas son archivos de «Lo que te dejó».
//
//	GET, POST, DELETE  .../requests/{number}/proof     la del pedido de un issue
//	GET, POST, DELETE  .../auto-requests/{tx}/proof    la del pedido automático que tiene ese @N

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// proofBody: 4000 caracteres escapados, el enlace y diez capturas.
const proofBody = 128 << 10

type proofShotIn struct {
	Caption string `json:"caption,omitempty"`
	Before  string `json:"before,omitempty"` // nombre de un archivo ya dejado en el pedido; sin él, es algo nuevo
	After   string `json:"after"`
}

type proofIn struct {
	What    string        `json:"what"`
	TryURL  string        `json:"try_url,omitempty"`
	Changes []uint64      `json:"changes,omitempty"` // sin ellos, todos los del pedido que siguen puestos
	Shots   []proofShotIn `json:"shots,omitempty"`
}

type proofFileJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"` // lo puso quien lo dejó: es un dato
	Rev  int    `json:"rev"`
	URL  string `json:"url,omitempty"`
	Gone bool   `json:"gone,omitempty"` // lo quitaron: no hay url
}

type proofShotJSON struct {
	Caption string         `json:"caption"`
	Before  *proofFileJSON `json:"before,omitempty"`
	After   *proofFileJSON `json:"after,omitempty"`
	Same    bool           `json:"same"` // antes y después son los mismos bytes
}

// proofJSON sin prueba es solo `state`. Con ella, las listas van aunque estén vacías (omitzero solo calla las nulas).
type proofJSON struct {
	State    string          `json:"state"` // none | current | outdated | reverted
	Rev      int             `json:"rev,omitempty"`
	What     string          `json:"what,omitempty"`
	TryURL   string          `json:"try_url,omitempty"`
	Changes  []uint64        `json:"changes,omitzero"`
	Missing  []uint64        `json:"missing,omitzero"`  // entraron en el pedido y la prueba no los cubre
	Reverted []uint64        `json:"reverted,omitzero"` // cubiertos y ahora deshechos
	Shots    []proofShotJSON `json:"shots,omitzero"`
	By       string          `json:"by,omitempty"`
	Agent    *bool           `json:"agent,omitempty"`
	At       time.Time       `json:"at,omitzero"`
}

// proofFile es un archivo de la prueba, con la dirección de la versión que la prueba nombra.
func (a *API) proofFile(org store.Organization, p store.Project, f *issues.ProofFile) *proofFileJSON {
	if f == nil {
		return nil
	}
	out := &proofFileJSON{ID: f.ID.String(), Name: f.Name, Rev: f.Rev, Gone: f.Gone}
	if !f.Gone {
		out.URL = a.base(org, p) + "/pedido-archivo/" + out.ID + "?rev=" + strconv.Itoa(f.Rev)
	}
	return out
}

func (a *API) proof(org store.Organization, p store.Project, x issues.Proof) proofJSON {
	if x.State == "none" {
		return proofJSON{State: x.State}
	}
	out := proofJSON{State: x.State, Rev: x.Rev, What: x.What, TryURL: x.TryURL, By: x.By, Agent: &x.Agent, At: x.At,
		Changes: append([]uint64{}, x.Changes...), Missing: append([]uint64{}, x.Missing...), Reverted: append([]uint64{}, x.Reverted...),
		Shots: make([]proofShotJSON, 0, len(x.Shots))}
	for _, s := range x.Shots {
		out.Shots = append(out.Shots, proofShotJSON{Caption: s.Caption, Before: a.proofFile(org, p, s.Before), After: a.proofFile(org, p, s.After), Same: s.Same})
	}
	return out
}

func (a *API) requestProofGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ref, good := a.requestFileRef(w, r, p)
	if !good {
		return
	}
	x, err := a.iss.Issues.Proof(r.Context(), cp, ref)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	ok(w, a.proof(org, p, x))
}

func (a *API) requestProofWrite(w http.ResponseWriter, r *http.Request, c caller) {
	r, org, p, cp, good := a.requestFileWriter(w, r, c)
	if !good {
		return
	}
	ref, good := a.requestFileRef(w, r, p)
	if !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	var in proofIn
	if !readBody(w, r, &in, bodyRules{max: proofBody, strict: true}) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	by, err := a.leftBy(r.Context(), c)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	proof := issues.ProofIn{What: in.What, TryURL: in.TryURL, Changes: in.Changes}
	for _, s := range in.Shots {
		proof.Shots = append(proof.Shots, issues.ProofShotIn{Caption: s.Caption, Before: s.Before, After: s.After})
	}
	x, err := a.iss.Issues.Prove(r.Context(), cp, by, ref, proof)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	ok(w, a.proof(org, p, x))
}

func (a *API) requestProofRemove(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, p, cp, good := a.requestFileWriter(w, r, c)
	if !good {
		return
	}
	ref, good := a.requestFileRef(w, r, p)
	if !good {
		return
	}
	by, err := a.leftBy(r.Context(), c)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	if err := a.iss.Issues.Unprove(r.Context(), cp, by, ref, a.can(r.Context(), c, authz.ProjectSettings, p)); err != nil {
		a.failRequestFile(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
