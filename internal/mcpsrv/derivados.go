package mcpsrv

// Derivar un proyecto y traer lo nuevo del original desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/firmado"
)

type deriveInput struct {
	Project string `json:"project" jsonschema:"el original, org/proyecto"`
	To      string `json:"to" jsonschema:"dónde queda la copia, organización/nombre"`
	Title   string `json:"title,omitempty" jsonschema:"nombre visible"`
	Change  uint64 `json:"change,omitempty" jsonschema:"el @N en que se corta; sin él, la punta"`
	NoNotes bool   `json:"no_notes,omitempty" jsonschema:"true: sin las notas de los cambios"`
	idemInput
}

type upstreamInput struct {
	Project   string `json:"project" jsonschema:"el derivado, org/proyecto"`
	Until     uint64 `json:"until,omitempty" jsonschema:"hasta qué @N del original; sin él, su punta"`
	Propose   bool   `json:"propose,omitempty" jsonschema:"true: al revés, qué saldría hoy si propusieras al original desde este derivado (el source de propose_change); pide project.propose"`
	restInput        // corte.go
}

type pullUpstreamInput struct {
	Project string `json:"project" jsonschema:"el derivado, org/proyecto"`
	From    uint64 `json:"from" jsonschema:"el from que dio upstream_changes"`
	To      uint64 `json:"to" jsonschema:"el to que dio upstream_changes"`
	// AllowSecrets confirma el aviso de claves.
	AllowSecrets []string `json:"allow_secrets,omitempty" jsonschema:"rutas que confirmas traer pese al aviso de claves (422 possible_secret)"`
}

func registerForks(srv *mcp.Server, s *session) {
	registerForkList(srv, s) // derivados_lista.go
	addCreate(srv, "derive_project", "Derivar un proyecto", "Copia un proyecto con su historia en otro privado para proponer de vuelta. Úsala solo si te lo pidieron. Pide project.create.", s.deriveProject)
	add(srv, "upstream_changes", "Lo nuevo del original", "Lo que entraría en un derivado al traer lo nuevo de su original: cambios, archivos y choques; con propose, el rango que saldría al proponer desde él. No cambia nada. Pide project.land en el derivado.", true, s.upstreamChanges)
	add(srv, "pull_upstream", "Traer lo nuevo del original", "Entra en el derivado lo nuevo del original como un solo cambio, con el from y el to de upstream_changes. Pide project.land.", false, s.pullUpstream)
}

func (s *session) deriveProject(ctx context.Context, in deriveInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	org, slug, found := strings.Cut(strings.Trim(strings.TrimSpace(in.To), "/"), "/")
	if !found || org == "" || slug == "" {
		return "", errors.New("«to» es organización/nombre, por ejemplo acme/tienda")
	}
	var p struct {
		Org  string `json:"org"`
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}
	if err := s.post(ctx, base+"/forks", map[string]any{"org": org, "slug": slug, "name": in.Title, "tx": in.Change, "no_notes": in.NoNotes}, &p); err != nil {
		return "", err
	}
	fork := p.Org + "/" + p.Slug
	return "Derivado creado: " + fork + " (privado): " + p.URL + "\n" +
		"Cambia la copia con write_files (project=" + fork + "). Cuando el cambio esté en ella, proponlo con propose_change project=" + strings.TrimSpace(in.Project) +
		" y source={project: " + fork + "}; como la copia es privada, pide además confirm_private si tu persona acepta que se vean esos cambios. " +
		"Para ponerla al día: upstream_changes.", nil
}

type upstreamSheet struct {
	Origin         string `json:"origin"`
	From           uint64 `json:"from"`
	To             uint64 `json:"to"`
	Tip            uint64 `json:"tip"`
	Resolve        string `json:"resolve"`
	Waiting        string `json:"waiting"`
	ReviewRequired bool   `json:"review_required"`
	Changes        []struct {
		Tx     uint64 `json:"tx"`
		Agent  string `json:"agent"`
		Motive string `json:"motive"`
		firmado.Otros
	} `json:"changes"`
	Omitted int `json:"omitted"`
	Files   []struct {
		Path string `json:"path"`
		Op   string `json:"op"`
	} `json:"files"`
	Clashes  []string `json:"clashes"`
	Excluded []string `json:"excluded"`
}

func (s *session) upstreamChanges(ctx context.Context, in upstreamInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Propose {
		return s.proposalSources(ctx, strings.Trim(strings.TrimSpace(in.Project), "/"))
	}
	path := base + "/upstream"
	if in.Until > 0 {
		path += "?until=" + strconv.FormatUint(in.Until, 10)
	}
	var v upstreamSheet
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	// Motivos y rutas los escribieron otros: van entre las marcas de texto ajeno.
	t := newText(ctx, textInput{})
	if v.Tip <= v.From {
		t.line("No hay nada que traer de %s: estás al día hasta @%d.", t.inline(v.Origin, 200), v.From)
		return t.finish(), nil
	}
	t.line("El original %s va %d cambio(s) por delante de tu derivado.", t.inline(v.Origin, 200), v.Tip-v.From)
	if v.Waiting != "" {
		t.line("Lo último que se trajo espera aprobación: hasta que se decida no se trae más.")
		return t.finish(), nil
	}
	t.line("De @%d a @%d: %d archivos.", v.From, v.To, len(v.Files))
	t.open()
	for _, c := range v.Changes {
		t.line("  @%d %s: %s", c.Tx, t.inline(c.Junto(c.Agent), 160), t.inline(c.Motive, 200))
	}
	for i, f := range v.Files {
		if i == 200 {
			t.line("  … y %d archivos más", len(v.Files)-i)
			break
		}
		t.line("  %s %s", f.Op, t.inline(f.Path, 300))
	}
	for _, p := range v.Clashes {
		t.line("  choca: %s", t.inline(p, 300))
	}
	for _, p := range v.Excluded {
		t.line("  no entra por aquí: %s", t.inline(p, 300))
	}
	t.close()
	switch {
	case v.ReviewRequired:
		t.line("El proyecto exige revisión: no se puede traer así.")
	case len(v.Clashes) > 0:
		t.line("Hay choques y no entra nada. %s", v.Resolve)
		t.line("Sin jig: para cada archivo que choca, lee tu versión y la del original (read_file con ref=%d en el original), deja en tu copia la del original con write_files (delete si allí no existe), repite upstream_changes y pull_upstream y vuelve a aplicar lo tuyo.", v.To)
	case len(v.Files) == 0 && len(v.Excluded) > 0:
		t.line("En este tramo solo cambia jig.toml, que por aquí no entra: no se puede traer así.")
	case len(v.Files) == 0:
		t.line("Tu derivado ya tiene ese contenido. Para dejarlo al día: pull_upstream con from=%d y to=%d.", v.From, v.To)
	default:
		t.line("Para entrarlo: pull_upstream con from=%d y to=%d.", v.From, v.To)
	}
	return t.finish(), nil
}

func (s *session) pullUpstream(ctx context.Context, in pullUpstreamInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v struct {
		Tx       uint64   `json:"tx"`
		Approval string   `json:"approval"`
		Nothing  bool     `json:"nothing"`
		Excluded []string `json:"excluded"`
	}
	body := map[string]any{"from": in.From, "to": in.To}
	if len(in.AllowSecrets) > 0 {
		body["allow_secrets"] = in.AllowSecrets
	}
	if err := s.post(ctx, base+"/upstream", body, &v); err != nil {
		return "", revealHint(err)
	}
	left := ""
	if len(v.Excluded) > 0 {
		left = " Se quedaron fuera: " + strings.Join(v.Excluded, ", ") + "."
	}
	switch {
	case v.Nothing:
		return s.dice("El derivado ya tenía ese contenido.") + left, nil
	case v.Approval != "":
		return s.dice("Toca una zona protegida: espera aprobación (") + v.Approval + s.dice(") y todavía no entró.") + left, nil
	}
	return s.dice("Lo nuevo del original entró como @") + strconv.FormatUint(v.Tx, 10) + s.dice(" en ") + in.Project + "." + left, nil
}

// proposalSources es GET /api/v1/proposal-sources para un derivado: a qué original propondría, desde qué tronco y qué rango.
func (s *session) proposalSources(ctx context.Context, derived string) (string, error) {
	var v struct {
		Sources []struct {
			Destination    string `json:"destination"`
			Trunk          string `json:"trunk"`
			From           uint64 `json:"from"`
			To             uint64 `json:"to"`
			ConfirmPrivate bool   `json:"confirm_private"`
		} `json:"sources"`
	}
	if err := s.get(ctx, "/api/v1/proposal-sources?source="+url.QueryEscape(derived), &v); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(v.Sources) == 0 {
		t.line("Desde ese derivado no hay ahora nada que puedas proponer.")
		return t.finish(), nil
	}
	for _, x := range v.Sources {
		trunk := x.Trunk
		if trunk == "" {
			trunk = "principal"
		}
		t.line("A %s: de @%d a @%d del tronco %s del derivado. Con propose_change, source.project es el derivado.", t.inline(x.Destination, 200), x.From, x.To, t.inline(trunk, 100))
		if x.ConfirmPrivate {
			t.line("El derivado no es público y quien lea la propuesta verá esos cambios: exige source.confirm_private.")
		}
	}
	return t.finish(), nil
}
