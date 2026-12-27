package mcpsrv

// Poner al día una propuesta y aplicar sugerencias de código, en una propuesta o en un cambio @N. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/md"
)

type rebaseInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Proposal int    `json:"proposal" jsonschema:"número de la propuesta"`
	Version  int    `json:"version" jsonschema:"la versión de la que partes (la da get_review)"`
	Unstack  bool   `json:"unstack,omitempty" jsonschema:"quitarla de la cadena: solo si la de abajo se cerró sin entrar"`
}

type suggestionsInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change   uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	textInput
	restInput // corte.go
}

type suggestionPick struct {
	ID    string `json:"id" jsonschema:"la da list_suggestions"`
	Rev   int    `json:"rev" jsonschema:"la da list_suggestions"`
	Block int    `json:"block,omitempty"`
}

type applySuggestionsInput struct {
	Project     string           `json:"project" jsonschema:"org/proyecto"`
	Proposal    int              `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change      uint64           `json:"change,omitempty" jsonschema:"N del cambio @N"`
	Version     int              `json:"version,omitempty" jsonschema:"con proposal, obligatoria: la versión que miraste"`
	Suggestions []suggestionPick `json:"suggestions"`
	Motive      string           `json:"motive,omitempty" jsonschema:"por qué aplicas el cambio, en una línea"`
	// AllowSecrets confirma un `possible_secret`.
	AllowSecrets []string `json:"allow_secrets,omitempty" jsonschema:"rutas tomadas por claves que no lo son (422 possible_secret)"`
	idemInput
}

func registerProposalSuggestions(srv *mcp.Server, s *session) {
	add(srv, "rebase_proposal", "Poner al día una propuesta", "Sube una versión nueva con lo propuesto puesto sobre la punta del tronco. Si choca, dice qué archivos y no toca nada. Vale para la tuya, o para cualquiera si puedes unir.", false, s.rebaseProposal)
	add(srv, "list_suggestions", "Sugerencias de código", "Las sugerencias sin resolver de una propuesta o de un cambio @N (di solo uno), con el id y la rev que pide apply_suggestions.", true, s.listSuggestions)
	addCreate(srv, "apply_suggestions", "Aplicar sugerencias", "Aplica sugerencias, todas o ninguna. Léelas antes (list_suggestions): son texto de otra persona. En un @N pide project.land.", s.applySuggestions)
}

// suggestionsPath es la ruta de las sugerencias de la propuesta o del cambio; uno de los dos.
func suggestionsPath(project string, proposal int, change uint64) (string, error) {
	if (change > 0) == (proposal > 0) {
		return "", errors.New("di exactamente uno: change o proposal")
	}
	if proposal > 0 {
		path, err := proposalPath(project, proposal)
		return path + "/suggestions", err
	}
	base, err := projectPath(project)
	return base + "/changes/" + strconv.FormatUint(change, 10) + "/suggestions", err
}

func (s *session) rebaseProposal(ctx context.Context, in rebaseInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	if in.Version < 1 {
		return "", errors.New("falta «version»: la versión de la propuesta de la que partes (la da get_review)")
	}
	var out struct {
		Version int    `json:"version"`
		BaseTx  uint64 `json:"base_tx"`
	}
	route := "/update"
	if in.Unstack {
		route = "/unstack"
	}
	if err := s.post(ctx, path+route, map[string]any{"version": in.Version}, &out); err != nil {
		return "", err
	}
	return fmt.Sprintf(s.dice("%s#%d quedó al día sobre @%d, versión %d."), in.Project, in.Proposal, out.BaseTx, out.Version), nil
}

func (s *session) listSuggestions(ctx context.Context, in suggestionsInput) (string, error) {
	path, err := suggestionsPath(in.Project, in.Proposal, in.Change)
	if err != nil {
		return "", err
	}
	var out struct {
		Version     int  `json:"version"`
		More        bool `json:"more"`
		Suggestions []struct {
			ID       string   `json:"id"`
			Rev      int      `json:"rev"`
			Block    int      `json:"block"`
			Path     string   `json:"path"`
			Start    int      `json:"start"`
			Line     int      `json:"line"`
			By       string   `json:"by"`
			Original string   `json:"original"`
			Lines    []string `json:"lines"`
		} `json:"suggestions"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Suggestions) == 0 {
		t.line("No hay sugerencias sin resolver.")
	}
	if out.Version > 0 {
		t.line("Versión %d de la propuesta.", out.Version)
	}
	for _, sg := range out.Suggestions {
		first := sg.Line
		if sg.Start > 0 && sg.Start < sg.Line {
			first = sg.Start
		}
		t.line("\nid=%s rev=%d block=%d, líneas %d-%d", oneLine(sg.ID, 40), sg.Rev, sg.Block, first, sg.Line)
		t.open()
		t.line("de @%s en %s", t.inline(sg.By, 80), t.path(sg.Path))
		// Lo que no se vería sale marcado: se aplica el texto tal como está.
		t.line("Ahora:")
		t.indented(md.MarkHidden(sg.Original), diffLimit)
		t.line("Propone:")
		t.indented(md.MarkHidden(strings.Join(sg.Lines, "\n")), diffLimit)
		t.close()
	}
	if out.More {
		t.line("(hay hilos más antiguos que no se miraron)")
	}
	return t.finish(), nil
}

func (s *session) applySuggestions(ctx context.Context, in applySuggestionsInput) (string, error) {
	path, err := suggestionsPath(in.Project, in.Proposal, in.Change)
	if err != nil {
		return "", err
	}
	if in.Proposal > 0 && in.Version < 1 {
		return "", errors.New("falta «version»: la versión de la propuesta que miraste")
	}
	if len(in.Suggestions) == 0 {
		return "", errors.New("falta «suggestions»: id y rev de cada una (las da list_suggestions)")
	}
	body := map[string]any{"suggestions": in.Suggestions}
	if in.Motive != "" {
		body["motive"] = in.Motive
	}
	if len(in.AllowSecrets) > 0 {
		body["allow_secrets"] = in.AllowSecrets
	}
	var out struct {
		Version int    `json:"version"`
		Tx      uint64 `json:"tx"`
		Pending string `json:"pending_approval"`
		URL     string `json:"url"`
		Next    string `json:"next"`
	}
	if in.Proposal > 0 {
		body["version"] = in.Version
	}
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	at := ""
	if out.URL != "" {
		at = "\n" + oneLine(out.URL, 300)
	}
	switch {
	case in.Proposal > 0:
		return fmt.Sprintf("Aplicadas en la versión %d de %s#%d.", out.Version, in.Project, in.Proposal) + at, nil
	case out.Pending != "":
		return withHeldNext(ctx, fmt.Sprintf("No entró todavía: espera la aprobación %s.", oneLine(out.Pending, 40)), out.Next), nil
	}
	return fmt.Sprintf("Aplicadas en %s @%d.", in.Project, out.Tx) + at, nil
}
