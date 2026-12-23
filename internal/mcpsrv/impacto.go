package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// change_impact: quién usa fuera lo que un @N o una propuesta quita, mueve o cambia. Es GET /api/v1/search/impact: qué
// proyectos se miran lo decide ella con el alcance del token. Aquí solo se pasa a texto.

type changeImpactInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto del cambio"`
	Change   uint64 `json:"change,omitempty" jsonschema:"el @N que miras (o proposal, uno de los dos)"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"el número de la propuesta que miras"`
	Org      string `json:"org,omitempty" jsonschema:"mirar solo los proyectos de esta organización"`
	In       string `json:"in,omitempty" jsonschema:"mirar solo este otro proyecto (org/proyecto)"`
	After    string `json:"after,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
	restInput // corte.go
}

var impactWords = map[string]string{"removed": "quitada", "moved": "movida", "signature": "cambia de firma", "changed": "cambiada por dentro"}

func (s *session) changeImpact(ctx context.Context, in changeImpactInput) (string, error) {
	if _, err := projectPath(in.Project); err != nil {
		return "", err
	}
	if (in.Change == 0) == (in.Proposal == 0) {
		return "", errors.New("di «change» (un @N) o «proposal», uno solo")
	}
	q := url.Values{"project": {strings.TrimSpace(in.Project)}}
	if in.Change > 0 {
		q.Set("change", strconv.FormatUint(in.Change, 10))
	} else {
		q.Set("proposal", strconv.Itoa(in.Proposal))
	}
	if in.Org != "" {
		q.Set("org", strings.TrimSpace(in.Org))
	}
	if in.In != "" {
		q.Set("in", strings.TrimSpace(in.In))
	}
	if in.After != "" {
		q.Set("after", in.After)
	}
	t := newText(ctx, in.textInput)
	if err := s.writeImpact(ctx, t, q); err != nil {
		return "", err
	}
	return t.finish(), nil
}

// writeImpact escribe en t lo que contesta la API a q. Lo usan change_impact y get_review con impact.
func (s *session) writeImpact(ctx context.Context, t *text, q url.Values) error {
	var d struct {
		Note    string `json:"note"`
		Symbols []struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			Scope    string `json:"scope"`
			Path     string `json:"path"`
			Line     int    `json:"line"`
			What     string `json:"what"`
			Sig      string `json:"sig"`
			NewSig   string `json:"new_sig"`
			MovedTo  string `json:"moved_to"`
			Projects []struct {
				Org     string `json:"org"`
				Project string `json:"project"`
				Tx      uint64 `json:"tx"`
				Files   []struct {
					Path      string    `json:"path"`
					Certainty string    `json:"certainty"`
					Why       []string  `json:"why"`
					Lines     []useLine `json:"lines"`
					Count     int       `json:"count"`
				} `json:"files"`
				MoreFiles int `json:"more_files"`
			} `json:"projects"`
		} `json:"symbols"`
		Over       int `json:"over"`
		Omitted    int `json:"omitted"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Stopped  string `json:"stopped"`
		Next     string `json:"next"`
	}
	if err := s.get(ctx, "/api/v1/search/impact?"+q.Encode(), &d); err != nil {
		return err
	}
	if d.Note != "" {
		t.line("No se buscó. %s", d.Note)
		return nil
	}
	used := 0
	for _, x := range d.Symbols {
		if len(x.Projects) > 0 {
			used++
		}
	}
	complete := d.Next == "" && d.Stopped == "" && len(d.Unsearched) == 0 && d.Over == 0 && d.Omitted == 0
	switch {
	case used > 0:
		t.line("%d de las %d definiciones tocadas se usan fuera (%d proyectos mirados).", used, len(d.Symbols), d.Searched)
	case complete:
		t.line("Ningún otro proyecto a tu alcance importa las %d definiciones que toca. Se miraron %d.", len(d.Symbols), d.Searched)
	default:
		t.line("Sin usos fuera en lo que se miró (%d proyectos); no se miró todo.", d.Searched)
	}
	next, start := d.Next, t.b.Len()
	for _, x := range d.Symbols {
		if t.b.Len()-start >= searchOutput {
			t.line("\nPor el tamaño de la respuesta faltan definiciones: acota con «in».")
			break
		}
		name := x.Name
		if x.Scope != "" {
			name = x.Scope + "." + name
		}
		t.line("")
		t.open()
		t.line("%s (%s, %s) en %s:%d: %s", t.inline(name, 120), t.inline(x.Kind, 20), impactWords[x.What], t.path(x.Path), x.Line, clip(t.path(x.Sig), searchLine))
		if x.NewSig != "" {
			t.line("  ahora: %s", clip(t.path(x.NewSig), searchLine))
		}
		if x.MovedTo != "" {
			t.line("  ahora en %s", t.path(x.MovedTo))
		}
		if len(x.Projects) == 0 {
			t.line("  sin usos fuera")
		}
		for _, p := range x.Projects {
			t.line("  %s/%s @%d", p.Org, p.Project, p.Tx)
			for _, f := range p.Files {
				head := t.path(f.Path) + ": " + strconv.Itoa(f.Count) + " uso(s), "
				if f.Certainty == "sure" {
					head += "SEGURO"
				} else {
					head += "posible (" + t.inline(strings.Join(f.Why, "; "), 300) + ")"
				}
				t.line("    %s", head)
				for _, l := range f.Lines {
					t.line("      %d: %s", l.Line, clip(t.path(l.Text), searchLine))
				}
			}
			if p.MoreFiles > 0 {
				t.line("    (%d archivos más con usos)", p.MoreFiles)
			}
		}
		t.close()
	}
	if d.Over > 0 {
		t.line("\nToca %d definiciones más que no se buscaron.", d.Over)
	}
	if d.Omitted > 0 {
		t.line("\n%d archivos del cambio no se compararon (demasiados, grandes o borrados).", d.Omitted)
	}
	if len(d.Unsearched) > 0 {
		t.line("\nSin mirar:")
		for _, x := range d.Unsearched {
			t.line("- %s/%s: %s", x.Org, x.Project, x.Reason)
		}
	}
	if d.Stopped != "" {
		t.line("\nNo se llegó a todos los proyectos (%s).", d.Stopped)
	}
	if next != "" {
		t.line("\nQuedan proyectos: repite con change_impact y after=%q.", next)
	}
	return nil
}
