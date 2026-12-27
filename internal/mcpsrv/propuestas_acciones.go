package mcpsrv

// Lo que se hace con una propuesta ya abierta: unirla, cerrarla o reabrirla, borrador o lista, revisores y etiquetas.
// Todo lo decide /api/v1: los permisos, los topes y la auditoría son los de la web y de `jh`.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mergeProposalInput struct {
	Project    string   `json:"project" jsonschema:"org/proyecto"`
	Proposal   int      `json:"proposal" jsonschema:"número de la propuesta"`
	Version    int      `json:"version" jsonschema:"la versión que revisaste (la da get_review); si ya hay otra, no se une"`
	Title      string   `json:"title,omitempty" jsonschema:"el título que revisaste; si ya es otro, no se une"`
	CloseFixes []string `json:"close_fixes,omitempty" jsonschema:"issues que confirmas cerrar, como 3 u otro#3; sin la lista no se cierra ninguno"`
	WhenGreen  bool     `json:"when_green,omitempty" jsonschema:"true: no une ahora; queda pedido y se une sola cuando pase su verificación previa"`
	// OverrideReason: ver proposals/unir_encima.go; un agente no puede.
	OverrideReason string `json:"override_reason,omitempty" jsonschema:"unir pese a cambios pedidos: solo una persona y solo si te lo dijo"`
}

type proposalStateInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Proposal int    `json:"proposal" jsonschema:"número de la propuesta"`
	Action   string `json:"action" jsonschema:"close, reopen, ready (lista para revisar), draft, cancel_auto_merge o revert (abre otra propuesta que deshace una ya unida)"`
	Reason   string `json:"reason,omitempty" jsonschema:"con close: el motivo, que se publica como comentario antes de cerrar; con revert: por qué se deshace"`
	idemInput
}

type proposalListInput struct {
	Project  string   `json:"project" jsonschema:"org/proyecto"`
	Proposal int      `json:"proposal" jsonschema:"número de la propuesta"`
	Add      []string `json:"add,omitempty"`
	Remove   []string `json:"remove,omitempty"`
	// One solo lo usan los revisores.
	One bool `json:"one,omitempty" jsonschema:"con un equipo en add: a una sola persona"`
	// Again solo lo usan los revisores.
	Again bool `json:"again,omitempty" jsonschema:"solo en revisores: pedirla otra vez a quien pidió cambios o perdió su visto bueno antes de la versión de ahora"`
}

func registerProposalActions(srv *mcp.Server, s *session) {
	registerProposalSuggestions(srv, s)  // propuestas_sugerencias.go
	registerRestore(srv, s)              // restaurar.go
	registerMove(srv, s)                 // mover.go
	registerReplace(srv, s)              // reemplazar.go
	registerFormatOnly(srv, s)           // marcar_formato.go
	registerSplit(srv, s)                // propuestas_repartir.go
	registerProposalMilestone(srv, s)    // hito_propuesta.go
	registerProposalDependencies(srv, s) // propuestas_depende.go
	registerBackport(srv, s)             // llevar_al_unir.go
	add(srv, "merge_proposal", "Unir una propuesta", "Une al tronco la versión que revisaste (o when_green). Únela solo si te lo pidieron. Valen las zonas protegidas y revisiones de la web. Pide project.land.", false, s.mergeProposal)
	addCreate(srv, "set_proposal_state", "Cerrar, reabrir o marcar una propuesta", "Cierra, reabre, marca lista o borrador, cancela la unión automática o, con revert, abre otra propuesta que deshace una unida. La tuya, o cualquiera si puedes unir.", s.setProposalState)
	add(srv, "set_proposal_reviewers", "Revisores de una propuesta", "Pide o retira revisiones (handles sin @; en add, organización/equipo). Con again, la pide otra vez a quien pidió cambios o perdió su visto bueno antes de la versión de ahora. Sin nada, a quién se pidió. Un agente solo retira las suyas.", false, s.setProposalReviewers)
	add(srv, "set_proposal_assignees", "Responsables de una propuesta", "Asigna (add) o quita (remove) responsables, personas o agentes, por su nombre sin @. Sin add ni remove dice quién la tiene. Pide project.land.", false, s.setProposalAssignees)
	add(srv, "set_proposal_labels", "Etiquetas de una propuesta", "Pone (add) y quita (remove) etiquetas del proyecto; las demás se quedan. Pide project.land.", false, s.setProposalLabels)
}

// proposalPath es la ruta de la API de una propuesta.
func proposalPath(project string, n int) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	if n < 1 {
		return "", errors.New("falta «proposal», el número de la propuesta")
	}
	return base + "/proposals/" + strconv.Itoa(n), nil
}

func (s *session) mergeProposal(ctx context.Context, in mergeProposalInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	if in.Version < 1 {
		return "", errors.New("falta «version»: la versión de la propuesta que revisaste (la da get_review)")
	}
	body := map[string]any{"version": in.Version}
	if in.Title != "" {
		body["title"] = in.Title
	}
	if len(in.CloseFixes) > 0 {
		body["close_fixes"] = in.CloseFixes
	}
	if in.OverrideReason != "" {
		body["override_reason"] = in.OverrideReason
	}
	name := in.Project + "#" + strconv.Itoa(in.Proposal)
	if in.WhenGreen {
		var out struct {
			Note string `json:"fixes_note"`
		}
		if err := s.post(ctx, path+"/auto-merge", body, &out); err != nil {
			return "", err
		}
		return withNote(fmt.Sprintf("Quedó pedido: %s se unirá sola cuando la verificación previa quede en verde.", name), out.Note), nil
	}
	var out struct {
		Tx       uint64 `json:"tx"`
		Pending  bool   `json:"pending_approval"`
		Note     string `json:"fixes_note"`
		Next     string `json:"next"`
		Proposal struct {
			Pending string `json:"pending_approval"`
		} `json:"proposal"`
		Warnings []string `json:"warnings"`
	}
	if err := s.post(ctx, path+"/merge", body, &out); err != nil {
		return "", err
	}
	if out.Pending {
		said := fmt.Sprintf("%s no entró todavía: espera la aprobación %s.", name, oneLine(out.Proposal.Pending, 40))
		return withNote(withHeldNext(ctx, said, out.Next), out.Note), nil
	}
	said := fmt.Sprintf("Unida %s en @%d.", name, out.Tx)
	return withNote(withWarnings(ctx, said, out.Warnings), out.Note), nil
}

// withWarnings añade los avisos con que entró; van marcados porque citan rutas del proyecto.
func withWarnings(ctx context.Context, said string, warnings []string) string {
	if len(warnings) == 0 {
		return said
	}
	t := newText(ctx, textInput{})
	t.line("%s", said)
	t.open()
	for _, w := range warnings {
		t.line("Aviso: %s", t.inline(w, 300))
	}
	t.close()
	return t.finish()
}

// withHeldNext añade qué hacer con lo que retiene una zona protegida; va marcado porque nombra zonas, que son texto del proyecto.
func withHeldNext(ctx context.Context, said, next string) string {
	if next == "" {
		return said
	}
	t := newText(ctx, textInput{})
	t.line("%s", said)
	t.open()
	t.line("%s", t.inline(next, 800))
	t.close()
	return t.finish()
}

// withNote añade por qué no se cierra algún issue; la nota la escribe jighub, sin texto ajeno.
func withNote(said, note string) string {
	if note == "" {
		return said
	}
	return said + "\n" + oneLine(note, 400)
}

func (s *session) setProposalState(ctx context.Context, in proposalStateInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	name := "La propuesta " + in.Project + "#" + strconv.Itoa(in.Proposal)
	method, said := http.MethodPost, ""
	var done []string
	switch in.Action {
	case "close":
		// La API cierra sin motivo: se publica antes como comentario, igual que `jh propuesta cerrar --texto`.
		if reason := strings.TrimSpace(in.Reason); reason != "" {
			if err := s.post(ctx, path+"/comments", map[string]any{"body": reason}, nil); err != nil {
				return "", fmt.Errorf("al publicar el motivo, y por eso no se cerró: %w", err)
			}
			done = append(done, "publicado el motivo como comentario (al repetir, quita «reason»)")
		}
		path, said = path+"/close", name+" quedó cerrada."
	case "reopen":
		path, said = path+"/reopen", name+" quedó reabierta."
	case "ready":
		path, said = path+"/ready", name+" quedó lista para revisión."
	case "draft":
		path, said = path+"/draft", name+" vuelve a ser un borrador."
	case "cancel_auto_merge":
		method, path, said = http.MethodDelete, path+"/auto-merge", name+" ya no se unirá sola."
	case "revert":
		var made struct {
			Number  int    `json:"number"`
			URL     string `json:"url"`
			Already bool   `json:"already_open"`
		}
		if err := s.post(ctx, path+"/revert", map[string]any{"reason": in.Reason}, &made); err != nil {
			return "", err
		}
		said = fmt.Sprintf("Se abrió la propuesta %s#%d, que deshace la #%d. No entra nada hasta que se revise y se una.", in.Project, made.Number, in.Proposal)
		if made.Already {
			said = fmt.Sprintf("Ya estaba abierta la propuesta %s#%d, que deshace la #%d: no se abrió otra.", in.Project, made.Number, in.Proposal)
		}
		if made.URL != "" {
			said += "\n" + oneLine(made.URL, 300)
		}
		return said + "\nSíguela con get_review (proposal=" + strconv.Itoa(made.Number) + ") o wait_for.", nil
	default:
		return "", errors.New("«action» es close, reopen, ready, draft, cancel_auto_merge o revert")
	}
	if err := s.call(ctx, method, path, nil, nil); err != nil {
		return "", aMedias(err, done)
	}
	return said, nil
}

// listEntry comprueba un nombre que va como tramo de una ruta.
func listEntry(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "." || v == ".." {
		return "", errors.New("hay un nombre vacío o que no vale en «add» o «remove»")
	}
	return v, nil
}

func (s *session) setProposalReviewers(ctx context.Context, in proposalListInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	path += "/reviewers"
	if err := listEntries("@", in.Add, in.Remove); err != nil {
		return "", err
	}
	var done []string
	for _, who := range in.Add {
		who, err := listEntry(strings.TrimPrefix(who, "@"))
		if err != nil {
			return "", err
		}
		body := map[string]any{"user": who}
		if in.One && strings.Contains(who, "/") {
			body["one"] = true
		}
		if err := s.post(ctx, path, body, nil); err != nil {
			return "", aMedias(fmt.Errorf("al pedir la revisión a %s: %w", oneLine(who, 80), err), done)
		}
		done = append(done, "pedida la revisión a "+oneLine(who, 80))
	}
	again := ""
	if in.Again {
		var r struct {
			AskedAgain []string `json:"asked_again"`
		}
		if err := s.post(ctx, path, map[string]any{"again": true}, &r); err != nil {
			return "", aMedias(fmt.Errorf("al volver a pedir la revisión: %w", err), done)
		}
		again = "A nadie que volver a pedírsela: nadie quedó atrás de esta versión, o ya la tiene pendiente."
		if len(r.AskedAgain) > 0 {
			again = "Pedida otra vez a: " + oneLine(strings.Join(r.AskedAgain, ", "), 400)
		}
		done = append(done, "vuelta a pedir la revisión")
	}
	for _, who := range in.Remove {
		who, err := listEntry(strings.TrimPrefix(who, "@"))
		if err != nil {
			return "", err
		}
		if err := s.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(who), nil, nil); err != nil {
			return "", aMedias(fmt.Errorf("al retirar la petición a %s: %w", oneLine(who, 80), err), done)
		}
		done = append(done, "retirada la petición a "+oneLine(who, 80))
	}
	var out struct {
		Reviewers []struct {
			User     string `json:"user"`
			Answered bool   `json:"answered"`
		} `json:"reviewers"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return sinReleer(done, err)
	}
	t := newText(ctx, textInput{})
	if again != "" {
		t.line("%s", again)
	}
	if len(out.Reviewers) == 0 {
		t.line("%s", s.dice("Revisión pedida a: nadie."))
	}
	for _, r := range out.Reviewers {
		state := "pendiente"
		if r.Answered {
			state = "comentó"
		}
		t.line("@%s: %s", t.inline(r.User, 80), state)
	}
	return t.finish(), nil
}

func (s *session) setProposalAssignees(ctx context.Context, in proposalListInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	path += "/assignees"
	if err := listEntries("@", in.Add, in.Remove); err != nil {
		return "", err
	}
	var done []string
	for _, who := range in.Add {
		who, err := listEntry(strings.TrimPrefix(who, "@"))
		if err != nil {
			return "", err
		}
		if err := s.post(ctx, path, map[string]any{"user": who}, nil); err != nil {
			return "", aMedias(fmt.Errorf("al asignar a %s: %w", oneLine(who, 80), err), done)
		}
		done = append(done, "asignado "+oneLine(who, 80))
	}
	for _, who := range in.Remove {
		who, err := listEntry(strings.TrimPrefix(who, "@"))
		if err != nil {
			return "", err
		}
		if err := s.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(who), nil, nil); err != nil {
			return "", aMedias(fmt.Errorf("al quitar a %s: %w", oneLine(who, 80), err), done)
		}
		done = append(done, "quitado "+oneLine(who, 80))
	}
	var out struct {
		Assignees []struct {
			Handle string `json:"handle"`
			Kind   string `json:"kind"`
		} `json:"assignees"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return sinReleer(done, err)
	}
	t := newText(ctx, textInput{})
	if len(out.Assignees) == 0 {
		t.line("%s", s.dice("Asignada a: nadie."))
	}
	for _, a := range out.Assignees {
		t.line("@%s (%s)", t.inline(a.Handle, 80), map[bool]string{true: "agente", false: "persona"}[a.Kind == "agent"])
	}
	return t.finish(), nil
}

func (s *session) setProposalLabels(ctx context.Context, in proposalListInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	if len(in.Add)+len(in.Remove) == 0 {
		return "", errors.New("di qué etiquetas van en «add» o en «remove»")
	}
	if err := listEntries("", in.Remove, in.Add); err != nil {
		return "", err
	}
	// La API las pone de una en una: si una falla, se dice cuál y qué quedó hecho.
	var done []string
	for _, step := range []struct {
		method string
		names  []string
	}{{http.MethodDelete, in.Remove}, {http.MethodPut, in.Add}} {
		for _, label := range step.names {
			label, err := listEntry(label)
			if err != nil {
				return "", err
			}
			if err := s.call(ctx, step.method, path+"/labels/"+url.PathEscape(label), nil, nil); err != nil {
				return "", aMedias(fmt.Errorf("con la etiqueta «%s»: %w", oneLine(label, 80), err), done)
			}
			verb := "puesta"
			if step.method == http.MethodDelete {
				verb = "quitada"
			}
			done = append(done, verb+" «"+oneLine(label, 80)+"»")
		}
	}
	var out struct {
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return sinReleer(done, err)
	}
	t := newText(ctx, textInput{})
	if len(out.Labels) == 0 {
		t.line("%s", s.dice("Sin etiquetas."))
		return t.finish(), nil
	}
	names := make([]string, len(out.Labels))
	for i, l := range out.Labels {
		names[i] = t.inline(l.Name, 80)
	}
	t.open()
	t.line(s.dice("Etiquetas: %s"), strings.Join(names, ", "))
	t.close()
	return t.finish(), nil
}
