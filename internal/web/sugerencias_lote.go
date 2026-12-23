package web

// «Aplicar varias sugerencias» (docs/diseno/SUGERENCIAS-JUNTAS.md): la lista de las sugerencias abiertas de una propuesta o de un
// @N, para marcar las que entran juntas en una sola versión o un solo cambio. Los permisos son los de «Aplicar sugerencia»
// (sugerencias.go) y la lectura de cada una al enviar, la misma (suggestionFor): se aplica solo lo que se vio.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/md"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func init() {
	for k, v := range map[string][2]string{
		"sugerencias-version": {"ok", "Sugerencias aplicadas en una versión nueva de la propuesta."},
		"sugerencias-tronco":  {"ok", "Sugerencias aplicadas: este es el cambio que entró."},
		"sugerencias-espera":  {"ok", "Las sugerencias tocan una zona protegida: quedaron esperando aprobación y entrarán cuando alguien las apruebe."},
	} {
		flashTexts[k] = v
	}
}

// SuggestionItem es una sugerencia abierta de la lista.
type SuggestionItem struct {
	ID      string
	Rev     int
	Path    string
	Where   string // «ruta:12» o «ruta:10–14»
	By      string
	Href    string // su comentario
	Lines   []DiffLine
	Checked bool
	Block   int // cuál de los bloques del comentario
	Blocks  int // cuántos tiene: con más de uno son alternativas para las mismas líneas y entra como mucho una
}

// Value es lo que manda su casilla: cuál es, qué revisión del comentario se vio y, si no es el primero, qué bloque.
func (it SuggestionItem) Value() string {
	v := it.ID + ":" + strconv.Itoa(it.Rev)
	if it.Block > 0 {
		v += ":" + strconv.Itoa(it.Block)
	}
	return v
}

// SuggestionsVM es la página de aplicar varias.
type SuggestionsVM struct {
	Page
	Action  string
	Back    string // la propuesta o el cambio
	Version int    // la versión de la propuesta que se mira; 0 sobre un cambio
	Items   []SuggestionItem
	More    bool // hay hilos más antiguos que no se miraron
	Alert   string
	Blocked string // por qué aquí no se puede aplicar ahora («» si se puede)
	Zone    *ZoneNote
	Unsure  string
	Why     string // el motivo escrito, para no perderlo si no entra
	// SecretPaths parecen llevar una clave y piden casilla; Confirmed, las ya marcadas en un envío anterior.
	SecretPaths, Confirmed []string
}

// openSuggestions son las sugerencias sin resolver de la conversación sub, un elemento por bloque.
func (s *Server) openSuggestions(ctx context.Context, sub conv.Subject, u store.User, back string) (items []SuggestionItem, more bool, err error) {
	open, more, err := s.props.OpenSuggestions(ctx, sub, &u.ID)
	if err != nil {
		return nil, false, err
	}
	for _, o := range open {
		it := suggestionItem(o.Root, o.Original, o.Lines, back)
		it.Block, it.Blocks = o.Block, o.Blocks
		items = append(items, it)
	}
	return items, more, nil
}

func suggestionItem(root conv.Comment, original string, lines []string, back string) SuggestionItem {
	a := root.Anchor
	where := a.Path + ":" + strconv.Itoa(a.Line)
	if first := a.First(); first < a.Line {
		where = a.Path + ":" + strconv.Itoa(first) + "–" + strconv.Itoa(a.Line)
	}
	it := SuggestionItem{ID: root.ID.String(), Rev: root.Rev, Path: a.Path, Where: md.MarkHidden(where), By: root.Author.Name, Href: back + "#c-" + root.ID.String()}
	// Quien aplica ve también lo que no se vería.
	for _, l := range strings.Split(original, "\n") {
		it.Lines = append(it.Lines, DiffLine{Kind: '-', Text: md.MarkHidden(l)})
	}
	for _, l := range lines {
		it.Lines = append(it.Lines, DiffLine{Kind: '+', Text: md.MarkHidden(l)})
	}
	return it
}

// renderSuggestions pinta la lista. picked son las casillas que venían marcadas; nil marca todas las que quepan, menos las de
// comentarios con varios bloques, que se eligen a mano.
func (s *Server) renderSuggestions(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, sub conv.Subject, vm SuggestionsVM, picked []string, status int) {
	ctx := r.Context()
	active, title := "tronco", "Aplicar sugerencias de "+sub.Key
	crumbs := []Crumb{{Label: "@" + sub.Key, Href: vm.Back}, {Label: "Sugerencias"}}
	if vm.Version > 0 {
		active, title = "propuestas", "Aplicar sugerencias de #"+sub.Key
		crumbs = []Crumb{{Label: "Propuestas", Href: ref.Base() + "/propuestas"}, {Label: "#" + sub.Key, Href: vm.Back}, {Label: "Sugerencias"}}
	}
	pg, err := s.projectPage(ctx, ref, &u, active, title, crumbs...)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page, vm.Action = pg, vm.Back+"/sugerencias"
	if vm.Items, vm.More, err = s.openSuggestions(ctx, sub, u, vm.Back); err != nil {
		if s.overLimit(w, r, err) {
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	var paths []string
	checked := 0
	for i := range vm.Items {
		it := &vm.Items[i]
		if picked == nil {
			it.Checked = it.Blocks == 1 && checked < proposals.MaxSuggestions
		} else {
			it.Checked = slices.Contains(picked, it.Value())
		}
		if it.Checked {
			checked++
		}
		paths = append(paths, it.Path)
	}
	if len(paths) > 0 {
		vm.Zone, vm.Unsure = s.editZone(ctx, ref.Project, paths...)
	}
	s.render(w, r, status, suggestionsPage(vm))
}

// suggestionsOpen es la puerta de las dos listas: con sesión y en un proyecto que se pueda escribir.
func (s *Server) suggestionsOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if ref.Project.ArchivedAt.Valid {
		s.fail(w, r, http.StatusForbidden, "Este proyecto está archivado", "Un proyecto archivado es de solo lectura.")
		return false
	}
	return true
}

func (s *Server) propSuggestionsVM(ref ProjectRef, pr proposals.Proposal) SuggestionsVM {
	vm := SuggestionsVM{Back: ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number), Version: pr.Rev}
	switch {
	case pr.State != proposals.StateOpen:
		vm.Blocked = "La propuesta ya no está abierta: no admite versiones nuevas."
	case pr.PendingApproval != "":
		vm.Blocked = "La propuesta espera la aprobación de una zona protegida: no admite versiones nuevas hasta que se decida."
	}
	return vm
}

func (s *Server) propSuggestions(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.suggestionsOpen(w, r, ref, u) {
		return
	}
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, *u, pr) {
		s.deny(w, r, ref)
		return
	}
	s.renderSuggestions(w, r, ref, *u, propSubject(s, r.Context(), ref, pr.Number), s.propSuggestionsVM(ref, pr), r.URL.Query()["s"], http.StatusOK)
}

func (s *Server) changeSuggestions(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.suggestionsOpen(w, r, ref, u) {
		return
	}
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if !s.can(r.Context(), u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	// Se marca lo que quien mira puede aplicar; lo que impide la instalación se dice antes de enviar.
	vm := SuggestionsVM{Back: txHref(ref.Base(), tx), Blocked: s.suggestionBlocked(r.Context(), ref, u)(true)}
	s.renderSuggestions(w, r, ref, *u, landSubject(ref, tx), vm, r.URL.Query()["s"], http.StatusOK)
}

// pickedSuggestions lee las casillas del formulario y cada sugerencia tal como se vio.
func (s *Server) pickedSuggestions(r *http.Request, sub conv.Subject, u store.User, picked []string) ([]proposals.Suggestion, error) {
	picks := make([]proposals.SuggestionPick, 0, len(picked))
	for _, v := range picked {
		comment, rest, _ := strings.Cut(v, ":")
		revText, blockText, more := strings.Cut(rest, ":")
		if !more {
			blockText = "0"
		}
		id, block := suggestionRef(comment, blockText)
		rev, err := strconv.Atoi(revText)
		if err != nil {
			rev = -1
		}
		picks = append(picks, proposals.SuggestionPick{ID: id, Block: block, Rev: rev})
	}
	return s.props.PickSuggestions(r.Context(), sub, u.ID, picks)
}

// isSecretRefusal dice si aplicar se detuvo por lo que parece una clave.
func isSecretRefusal(err error) bool {
	var no *escritura.Refusal
	return errors.As(err, &no) && no.Code == "possible_secret"
}

// suggestionsFailed vuelve a la lista con el porqué y lo que estaba marcado.
func (s *Server) suggestionsFailed(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, sub conv.Subject, vm SuggestionsVM, picked []string, err error) {
	if s.overLimit(w, r, err) {
		return
	}
	if !proposals.IsUserError(err) && !isSecretRefusal(err) {
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	vm.Alert = err.Error()
	var no *escritura.Refusal
	if errors.As(err, &no) {
		vm.SecretPaths, vm.Confirmed = no.Paths, r.PostForm["secreto"]
		vm.Alert = "Todavía no se aplicó nada: parece que hay claves en " + strings.Join(no.Paths, ", ") +
			". Si son de verdad, no las apliques y cámbialas en su proveedor. Si no lo son, marca las casillas de abajo y vuelve a enviar."
	}
	if picked == nil {
		picked = []string{}
	}
	s.renderSuggestions(w, r, ref, u, sub, vm, picked, limitStatus(w, r, err, statusRejected))
}

func (s *Server) propSuggestionsApply(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	// La memoria se pide antes del cerrojo: con él en la mano no se espera.
	ctx, release, err := s.props.ReserveChange(r.Context(), pr)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	r = r.WithContext(ctx)
	sub := propSubject(s, ctx, ref, pr.Number)
	defer s.props.LockSuggestions(sub.Project.ID, sub.Kind, sub.Key)()
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No pude leer el formulario", "Vuelve a abrir la lista e inténtalo otra vez.")
		return
	}
	picked := r.PostForm["s"]
	why := r.PostFormValue("motivo")
	r = r.WithContext(proposals.WithSecretsAllowed(proposals.WithWhy(r.Context(), why), r.PostForm["secreto"]))
	sgs, err := s.pickedSuggestions(r, sub, u, picked)
	var next proposals.Proposal
	if err == nil {
		version, _ := strconv.Atoi(r.PostFormValue("version"))
		next, err = s.props.ApplySuggestion(r.Context(), ref.Project, u, pr.Number, version, sgs...)
	}
	if err != nil {
		vm := s.propSuggestionsVM(ref, pr)
		vm.Why = why
		s.suggestionsFailed(w, r, ref, u, sub, vm, picked, err)
		return
	}
	for _, sg := range sgs {
		s.suggestionDone(r, sub, u, sg.ID, proposals.AppliedNote(fmt.Sprintf("en la versión %d de la propuesta", next.Rev), len(sgs)))
	}
	s.setFlash(w, "sugerencias-version")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

func (s *Server) changeSuggestionsApply(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No pude leer el formulario", "Vuelve a abrir la lista e inténtalo otra vez.")
		return
	}
	picked := r.PostForm["s"]
	ctx, release, err := proposals.ReserveFiles(r.Context(), min(len(picked), proposals.MaxSuggestions)) // antes del cerrojo
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	r = r.WithContext(ctx)
	sub := landSubject(ref, tx)
	defer s.props.LockSuggestions(sub.Project.ID, sub.Kind, sub.Key)()
	change := txHref(ref.Base(), tx)
	blocked := s.suggestionBlocked(ctx, ref, &u)
	why := r.PostFormValue("motivo")
	r = r.WithContext(proposals.WithSecretsAllowed(proposals.WithWhy(r.Context(), why), r.PostForm["secreto"]))
	vm := SuggestionsVM{Back: change, Blocked: blocked(true), Why: why}
	sgs, err := s.pickedSuggestions(r, sub, u, picked)
	var out proposals.AppliedChange
	var by []string
	if err == nil {
		own := true
		for i := range sgs {
			sgs[i].At = tx
			own = own && sgs[i].By == u.Handle
			if !slices.Contains(by, sgs[i].By) {
				by = append(by, sgs[i].By)
			}
		}
		// Lo mismo que apaga el botón de una sola: sin revisión exigida y, con la de otra persona, pudiendo anotar quién la escribió.
		if veto := blocked(own); veto != "" {
			err = &proposals.Error{Msg: veto}
		} else {
			out, err = s.props.ApplySuggestionToChange(r.Context(), ref.Project, u, sgs...)
		}
	}
	if err != nil {
		s.suggestionsFailed(w, r, ref, u, sub, vm, picked, err)
		return
	}
	paths := make([]string, 0, len(sgs))
	for _, sg := range sgs {
		paths = append(paths, sg.Path)
	}
	slices.Sort(paths)
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "code.suggestion", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"paths": slices.Compact(paths), "from_tx": tx, "tx": out.Tx, "approval": out.Approval, "suggested_by": strings.Join(by, ", "), "count": len(sgs)},
		IP:     clientIP(r)}.By(authz.ActorOf(u)))
	where, flash, to := fmt.Sprintf("en @%d", out.Tx), "sugerencias-tronco", txHref(ref.Base(), out.Tx)
	if out.Approval != "" {
		where, flash, to = "al enviarla al tronco, donde espera la aprobación de una zona protegida", "sugerencias-espera", change
	}
	for _, sg := range sgs {
		s.suggestionDone(r, sub, u, sg.ID, proposals.AppliedNote(where, len(sgs)))
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, to, http.StatusSeeOther)
}
