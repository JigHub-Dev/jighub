package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Herramientas de dependencias (docs/diseno/DEPENDENCIAS.md), sobre las rutas …/dependencies de la API.

// maxSBOM es el documento más grande que se devuelve como texto; uno mayor se baja por la API.
const maxSBOM = 200_000

type depsInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	List    bool   `json:"list,omitempty" jsonschema:"true: la lista de paquetes en vez de los avisos"`
	Q       string `json:"q,omitempty" jsonschema:"con list: parte del nombre del paquete"`
	State   string `json:"state,omitempty" jsonschema:"avisos: open (por defecto), dismissed, resolved o all"`
	SBOM    string `json:"sbom,omitempty" jsonschema:"spdx o cyclonedx: devuelve el SBOM en vez de lo demás"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"para seguir donde quedó la respuesta anterior"`
	textInput
}

type depStatus struct {
	Computed bool   `json:"computed"`
	Tx       uint64 `json:"tx"`
	Files    []struct {
		Path  string `json:"path"`
		Error string `json:"error"`
	} `json:"files"`
	Database map[string]time.Time `json:"database"`
	Missing  []string             `json:"missing"`
	Omitted  int                  `json:"omitted_alerts"`
}

type depPackage struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	File      string `json:"file"`
	Direct    *bool  `json:"direct"`
	Dev       *bool  `json:"dev"`
}

type depAlert struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Ecosystem string   `json:"ecosystem"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	VulnID    string   `json:"vuln_id"`
	Aliases   []string `json:"aliases"`
	Summary   string   `json:"summary"`
	Severity  string   `json:"severity"`
	FixedIn   string   `json:"fixed_in"`
	UpgradeTo string   `json:"upgrade_to"`
	ClosesAll bool     `json:"upgrade_closes_all"`
	SinceTx   uint64   `json:"since_tx"`
	Files     []string `json:"files"`
	Via       []string `json:"via"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
	} `json:"dismissed"`
}

var depSeverityNames = map[string]string{"critical": "crítica", "high": "alta", "medium": "media", "low": "baja"}

// depTags dice solo lo que el formato aclara.
func depTags(direct, dev *bool) string {
	var tags []string
	if direct != nil {
		if *direct {
			tags = append(tags, "directa")
		} else {
			tags = append(tags, "indirecta")
		}
	}
	if dev != nil && *dev {
		tags = append(tags, "desarrollo")
	}
	if len(tags) == 0 {
		return ""
	}
	return " (" + strings.Join(tags, ", ") + ")"
}

func (s *session) dependencies(ctx context.Context, in depsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/dependencies"
	t := newText(ctx, in.textInput)
	q := url.Values{"limit": {"30"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.SBOM != "" {
		var doc json.RawMessage
		if err := s.get(ctx, base+"/sbom?format="+url.QueryEscape(in.SBOM), &doc); err != nil {
			return "", err
		}
		if len(doc) > maxSBOM {
			return "", errors.New("el SBOM ocupa " + strconv.Itoa(len(doc)) + " bytes: bájalo de " + base + "/sbom?format=" + url.QueryEscape(in.SBOM) + " con tu token")
		}
		t.open() // los nombres de los paquetes los escribió quien entró el archivo de bloqueo
		t.code(string(doc), maxSBOM)
		t.close()
		return t.finish(), nil
	}

	var st depStatus
	if err := s.get(ctx, base+"/status", &st); err != nil {
		return "", err
	}
	if !st.Computed && len(st.Files) == 0 {
		t.line("%s: las dependencias todavía no se calcularon. Vuelve en unos minutos.", in.Project)
		return t.finish(), nil
	}
	t.line("%s: calculado en @%d, %d archivos de bloqueo.", in.Project, st.Tx, len(st.Files))
	switch {
	case len(st.Database) == 0:
		t.line("No hay base de fallos: que no salgan avisos no dice nada.")
	case len(st.Missing) > 0:
		t.line("Sin base de fallos para %s: esos paquetes no se revisan.", t.inline(strings.Join(st.Missing, ", "), 200))
	}

	if in.List {
		if in.Q != "" {
			q.Set("q", in.Q)
		}
		var ps page[depPackage]
		if err := s.get(ctx, base+"?"+q.Encode(), &ps); err != nil {
			return "", err
		}
		t.open()
		for _, f := range st.Files {
			if f.Error != "" {
				t.line("No se leyó %s: %s", t.path(f.Path), t.inline(f.Error, 200))
			}
		}
		for _, p := range ps.Data {
			t.line("- %s %s %s%s · %s", t.inline(p.Ecosystem, 40), t.inline(p.Name, 300), t.inline(p.Version, 128), depTags(p.Direct, p.Dev), t.path(p.File))
		}
		t.close()
		if len(ps.Data) == 0 {
			t.line("Ningún paquete.")
		}
		depMore(t, ps.Next)
		return t.finish(), nil
	}

	if in.State != "" {
		q.Set("state", in.State)
	}
	if st.Omitted > 0 {
		t.line("Se guardan los avisos más graves hasta el tope; %d fallos menos graves quedan fuera.", st.Omitted)
	}
	var as page[depAlert]
	if err := s.get(ctx, base+"/alerts?"+q.Encode(), &as); err != nil {
		t.line("Avisos: %s", err)
		return t.finish(), nil
	}
	if len(as.Data) == 0 {
		t.line("Ningún aviso.")
		return t.finish(), nil
	}
	t.open()
	for _, a := range as.Data {
		severity := depSeverityNames[a.Severity]
		if severity == "" {
			severity = "sin clasificar"
		}
		fix := "sin arreglo publicado"
		if a.FixedIn != "" {
			to := a.FixedIn
			if a.UpgradeTo != "" {
				to = a.UpgradeTo
			}
			fix = "subir a " + t.inline(to, 128)
			if a.State == "open" && !a.ClosesAll {
				fix += " (no cierra todos: queda un fallo del paquete sin arreglo publicado)"
			}
		}
		ids := t.inline(a.VulnID, 80)
		if len(a.Aliases) > 0 {
			ids += " (" + t.inline(strings.Join(a.Aliases, ", "), 160) + ")"
		}
		t.line("- [%s] %s %s %s: %s · %s · desde @%d · aviso %s (%s)", severity, t.inline(a.Ecosystem, 40), t.inline(a.Name, 300),
			t.inline(a.Version, 128), fix, ids, a.SinceTx, t.inline(a.ID, 40), t.inline(a.State, 20))
		if a.Summary != "" {
			t.line("  %s", t.inline(a.Summary, 300))
		}
		var files []string
		for _, f := range a.Files {
			files = append(files, t.path(f))
		}
		if len(files) > 0 {
			t.line("  en %s", clip(strings.Join(files, ", "), 600))
		}
		if len(a.Via) > 1 {
			t.line("  llega por %s", t.inline(strings.Join(a.Via, " → "), 600))
		}
		if d := a.Dismissed; d != nil {
			t.line("  descartado por %s: %s", orDash(t.inline(d.By, 80)), t.inline(d.Reason, 500))
		}
	}
	t.close()
	depMore(t, as.Next)
	return t.finish(), nil
}

func depMore(t *text, cursor string) {
	if cursor != "" {
		t.line("(hay más: repite con cursor=%s)", cursor)
	}
}

type depTriageInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Alert   string `json:"alert" jsonschema:"id del aviso, tal como sale en dependencies"`
	Action  string `json:"action" jsonschema:"dismiss (descartar) o reopen (reabrir)"`
	Reason  string `json:"reason,omitempty" jsonschema:"con dismiss: por qué no hay que arreglarlo, hasta 500 caracteres"`
}

func (s *session) triageDependencyAlert(ctx context.Context, in depTriageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.Alert)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return "", errors.New("«alert» es el id que sale en dependencies")
	}
	path := base + "/dependencies/alerts/" + url.PathEscape(id)
	switch in.Action {
	case "dismiss":
		if strings.TrimSpace(in.Reason) == "" {
			return "", errors.New("descartar pide «reason»")
		}
		if err := s.post(ctx, path+"/dismiss", map[string]string{"reason": in.Reason}, nil); err != nil {
			return "", err
		}
		return "Aviso descartado. Queda con tu motivo y en la auditoría.", nil
	case "reopen":
		if err := s.post(ctx, path+"/reopen", nil, nil); err != nil {
			return "", err
		}
		return "Aviso reabierto.", nil
	}
	return "", errors.New("«action» es dismiss o reopen")
}
