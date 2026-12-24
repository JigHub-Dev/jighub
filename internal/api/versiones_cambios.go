package api

// Qué trae una versión desde otra: los cambios, las propuestas unidas y los issues que se cerraron. Es lo que la web enseña al
// comparar dos versiones, para quien decide si actualiza.
//
//	GET …/releases/{tag}/changes?since=

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/antesdesubir"
	"jighub/internal/authz"
	"jighub/internal/mensaje"
	"jighub/internal/releases"
	"jighub/internal/store"
)

func init() {
	docs["GET "+projectGroup+"/releases/{tag}/changes"] = opDoc{Tag: tVers, Summary: "Qué trae una versión", Public: true, Perm: authz.ProjectRead, Resp: releaseBringsJSON{},
		Query: []Param{{Name: "since", In: "query", Type: "string", Desc: "Etiqueta de una versión anterior; sin ella, la publicada anterior de su línea."}},
		Desc:  "Los cambios que entraron desde `since` (excluida) hasta `{tag}` (incluida), con las propuestas unidas y los issues cerrados de este proyecto. Lo que se revirtió o se deshizo con una propuesta dentro de ese rango va en `undone`, con `undone_by`, y no cuenta. `{tag}` puede ser `latest`."}
}

type releaseBringsChangeJSON struct {
	Tx       uint64   `json:"tx"`
	Trunk    string   `json:"trunk,omitempty"` // el tronco de tx cuando el cambio solo existe allí
	Motive   string   `json:"motive"`
	Task     string   `json:"task,omitempty"`
	Agent    string   `json:"agent"`
	Human    string   `json:"human,omitempty"`
	Labels   []string `json:"labels,omitempty"`
	Reverted bool     `json:"reverted,omitempty"`
	// UndoneBy va en `undone`: el @N que lo dejó sin efecto; UndoneByTrunk, su tronco si no es principal.
	UndoneBy      uint64 `json:"undone_by,omitempty"`
	UndoneByTrunk string `json:"undone_by_trunk,omitempty"`
	// De aquí abajo van solo en un cambio subido con jig desde otro jig (origen.go); la fecha es la del origen.
	CreatedAt *time.Time `json:"created_at,omitempty"`
	declaredMarksJSON
}

type releaseBringsRefJSON struct {
	Number int32  `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Author string `json:"author,omitempty"`
}

type releaseBringsJSON struct {
	Tag       string                    `json:"tag"`
	Since     string                    `json:"since,omitempty"` // vacío: es la primera versión de su línea
	Total     int                       `json:"total"`
	Reverted  int                       `json:"reverted"`
	Truncated bool                      `json:"truncated,omitempty"`
	Changes   []releaseBringsChangeJSON `json:"changes"`
	Proposals []releaseBringsRefJSON    `json:"proposals"`
	Issues    []releaseBringsRefJSON    `json:"issues"`
	Agents    []releases.Contributor    `json:"agents"`
	People    []releases.Contributor    `json:"people"`
	URL       string                    `json:"url"` // la comparación en la web
	// Undone son los cambios del rango deshechos dentro de él: no están en la versión ni cuentan en `total`.
	Undone []releaseBringsChangeJSON `json:"undone,omitempty"`
	// Upgrade es lo que conviene mirar antes de actualizar de `since` a esta.
	Upgrade antesdesubir.Notes `json:"upgrade"`
}

// declaredItem es la marca de lo que la versión cuenta como subido con jig; lo demás lo pone declaredMarks.
func declaredItem(it releases.Item) declaredMarksJSON {
	if !it.Declared {
		return declaredMarksJSON{}
	}
	return declaredMarksJSON{State: stateDeclared}
}

// relNamed es la versión que se llama así (`latest`: la última), si quien pregunta puede verla.
func (a *API) relNamed(w http.ResponseWriter, r *http.Request, c caller, p store.Project, tag string) (releases.Release, bool) {
	var rel releases.Release
	var err error
	if tag == "latest" {
		var last *releases.Release
		if last, err = a.rel.Rels.Latest(r.Context(), p.ID); err == nil && last != nil {
			return *last, true
		}
		if err == nil {
			err = releases.ErrNotFound
		}
	} else {
		rel, err = a.rel.Rels.Get(r.Context(), p.ID, tag)
	}
	if err == nil && rel.Draft && !a.can(r.Context(), c, authz.ProjectLand, p) {
		err = releases.ErrNotFound
	}
	if err != nil {
		a.failRel(w, err)
		return rel, false
	}
	return rel, true
}

func (a *API) relBrings(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	to, good := a.relNamed(w, r, c, p, r.PathValue("tag"))
	if !good {
		return
	}
	var from *releases.Release
	if since := strings.TrimSpace(r.URL.Query().Get("since")); since != "" {
		x, good := a.relNamed(w, r, c, p, since)
		if !good {
			return
		}
		from = &x
	}
	sum, from, err := a.rel.Rels.Brings(r.Context(), p, cp, to, from)
	if err != nil {
		a.failRel(w, err)
		return
	}
	base := a.base(org, p)
	out := releaseBringsJSON{Tag: to.Tag, Total: sum.Total, Reverted: sum.Reverted, Truncated: sum.Truncated,
		Changes: []releaseBringsChangeJSON{}, Proposals: []releaseBringsRefJSON{}, Issues: []releaseBringsRefJSON{},
		Agents: sum.Agents, People: sum.People, URL: base + "/versiones/" + url.PathEscape(to.Tag)}
	if from != nil {
		out.Since = from.Tag
		out.URL = base + "/versiones/comparar?" + url.Values{"de": {from.Tag}, "a": {to.Tag}}.Encode()
	}
	var undoneTxs []int64
	for _, it := range sum.Undone {
		out.Undone = append(out.Undone, releaseBringsChangeJSON{Tx: it.Tx, Trunk: it.Trunk, Motive: mensaje.Titulo(it.Motive), Agent: it.Agent, Human: mensaje.SinCorreos(it.Human), UndoneBy: it.UndoneBy, UndoneByTrunk: it.UndoneByTrunk, CreatedAt: it.At, declaredMarksJSON: declaredItem(it)})
		if it.Trunk == "" {
			undoneTxs = append(undoneTxs, int64(it.Tx))
		}
	}
	if len(undoneTxs) > 0 { // lo que la moderación ocultó tampoco se nombra aquí
		props, err := a.d.Q.ReleaseNoteProposals(r.Context(), store.ReleaseNoteProposalsParams{ProjectID: p.ID, Txs: undoneTxs})
		if err != nil {
			a.failRel(w, err)
			return
		}
		for _, x := range props {
			for i := range out.Undone {
				if x.Hidden && out.Undone[i].Trunk == "" && out.Undone[i].Tx == uint64(x.MergedTx) {
					out.Undone[i].Motive = ""
				}
			}
		}
	}
	var txs []int64 // los @N de principal que siguen dentro: de ellos cuelgan las propuestas y los issues
	for _, g := range sum.Tasks {
		for _, it := range g.Items {
			out.Changes = append(out.Changes, releaseBringsChangeJSON{Tx: it.Tx, Trunk: it.Trunk, Motive: mensaje.Titulo(it.Motive), Task: g.Task, Agent: it.Agent, Human: mensaje.SinCorreos(it.Human), Labels: it.Labels, Reverted: it.Reverted, CreatedAt: it.At, declaredMarksJSON: declaredItem(it)})
			if it.Trunk == "" && !it.Reverted {
				txs = append(txs, int64(it.Tx))
			}
		}
	}
	slices.SortStableFunc(out.Changes, func(x, y releaseBringsChangeJSON) int {
		if x.Trunk != y.Trunk {
			return strings.Compare(x.Trunk, y.Trunk)
		}
		return int(int64(y.Tx) - int64(x.Tx))
	})
	if len(txs) > 0 {
		props, err := a.d.Q.ReleaseNoteProposals(r.Context(), store.ReleaseNoteProposalsParams{ProjectID: p.ID, Txs: txs})
		if err != nil {
			a.failRel(w, err)
			return
		}
		hidden := map[uint64]bool{}
		for _, x := range props {
			if x.Hidden { // de lo que la moderación ocultó no se cuenta nada, ni el motivo, que lleva su título
				hidden[uint64(x.MergedTx)] = true
				continue
			}
			out.Proposals = append(out.Proposals, releaseBringsRefJSON{Number: x.Number, Title: x.Title, Author: x.AuthorName, URL: base + "/propuestas/" + strconv.Itoa(int(x.Number))})
		}
		for i := range out.Changes {
			if out.Changes[i].Trunk == "" && hidden[out.Changes[i].Tx] {
				out.Changes[i].Motive = ""
			}
		}
		closed, err := a.d.Q.ReleaseNoteIssues(r.Context(), store.ReleaseNoteIssuesParams{ProjectID: p.ID, Txs: txs})
		if err != nil {
			a.failRel(w, err)
			return
		}
		for _, x := range closed { // vienen por número; uno cerrado por varios cambios sale una vez
			if n := len(out.Issues); n > 0 && out.Issues[n-1].Number == x.Number {
				continue
			}
			out.Issues = append(out.Issues, releaseBringsRefJSON{Number: x.Number, Title: x.Title, URL: base + "/issues/" + strconv.Itoa(int(x.Number))})
		}
	}
	var declared []uint64
	for _, c := range slices.Concat(out.Changes, out.Undone) {
		if c.Trunk == "" && c.State == stateDeclared {
			declared = append(declared, c.Tx)
		}
	}
	marks := a.declaredMarks(r.Context(), p, declared)
	for _, list := range [][]releaseBringsChangeJSON{out.Changes, out.Undone} {
		for i, c := range list {
			if m, ok := marks[c.Tx]; ok && c.Trunk == "" {
				list[i].declaredMarksJSON = m
			}
		}
	}
	out.Upgrade = a.releaseUpgrade(r.Context(), p, to, from, sum.Tasks, out.Changes)
	ok(w, out)
}
