package mcpsrv

// Copiar los ajustes de un proyecto a otros: lo que dice la API (/api/v1/orgs/{org}/settings-copy), que es quien valida y da
// permiso. Sin confirm es un ensayo; las reglas no se copian por aquí.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerSettingsCopy(srv *mcp.Server, s *session) {
	add(srv, "copy_settings", "Copiar ajustes entre proyectos", "Copia ajustes (ver sections; participation solo personas) a otros proyectos de la organización. Sin confirm solo dice qué cambiaría; aplica con confirm solo si te lo pidieron y tras enseñar el ensayo. Un agente necesita permiso de ajustes en el origen y en todos los destinos; sections pide además project.sections, y encender una con contenido guardado lo hace una persona. reviews solo endurece. Las reglas no se copian.", false, s.copySettings)
}

type copySettingsIn struct {
	Org      string   `json:"org"`
	Source   string   `json:"source" jsonschema:"proyecto de origen, nombre corto"`
	Projects []string `json:"projects" jsonschema:"proyectos de destino, nombre corto"`
	Settings []string `json:"settings" jsonschema:"labels, sections, autolinks, properties, participation, categories, milestones, reviews, automations"`
	Confirm  bool     `json:"confirm,omitempty" jsonschema:"true aplica; sin él es un ensayo"`
	// SectionsToTurnOn son las que dijo el ensayo.
	SectionsToTurnOn map[string][]string `json:"sections_to_turn_on,omitempty" jsonschema:"por proyecto, las secciones apagadas que se pueden encender: las que dijo el ensayo"`
}

func (s *session) copySettings(ctx context.Context, in copySettingsIn) (string, error) {
	org := strings.TrimSpace(in.Org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre de la organización")
	}
	body := map[string]any{"source": in.Source, "projects": in.Projects, "settings": in.Settings, "dry_run": !in.Confirm}
	if len(in.SectionsToTurnOn) > 0 {
		body["sections_to_turn_on"] = in.SectionsToTurnOn
	}
	var out struct {
		Applied bool     `json:"applied"`
		Notes   []string `json:"notes"`
		Results []struct {
			Project  string   `json:"project"`
			Changes  []string `json:"changes"`
			Skipped  []string `json:"skipped"`
			Failed   []string `json:"failed"`
			Warning  string   `json:"warning"`
			TurnedOn []string `json:"sections_turned_on"`
			Error    string   `json:"error"`
			Parts    []struct {
				Setting string `json:"setting"`
				Copied  int    `json:"copied"`
				Skipped int    `json:"skipped"`
				Failed  int    `json:"failed"`
			} `json:"parts"`
		} `json:"results"`
	}
	if err := s.post(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/settings-copy", body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	changed, bad := 0, 0
	for _, r := range out.Results {
		changed += len(r.Changes) + len(r.TurnedOn)
		bad += len(r.Failed)
		if r.Error != "" {
			bad++
		}
	}
	none := out.Applied && bad > 0 && changed == 0
	switch {
	case !out.Applied:
		t.line("Ensayo: no se ha cambiado nada. Para aplicarlo, repite con confirm=true.")
	case none:
		t.line("No se aplicó nada: %d fallos o proyectos sin tocar (abajo).", bad)
	case bad > 0:
		t.line("Aplicado a medias: %d fallos o proyectos sin tocar (abajo). Lo demás ya quedó.", bad)
	default:
		t.line("Aplicado.")
	}
	for _, n := range out.Notes {
		t.line("%s", n)
	}
	for _, r := range out.Results {
		t.line("%s", r.Project)
		if r.Error != "" {
			t.line("  no se toca: %s", r.Error)
			continue
		}
		if r.Warning != "" {
			t.line("  aviso: %s", r.Warning)
		}
		for _, c := range r.Changes {
			t.line("  cambia: %s", c)
		}
		for _, c := range r.Skipped {
			t.line("  se deja: %s", c)
		}
		for _, c := range r.Failed {
			t.line("  falló: %s", c)
		}
		if len(r.TurnedOn) > 0 {
			t.line("  sections_turned_on: %s", strings.Join(r.TurnedOn, ", "))
		}
		for _, p := range r.Parts {
			t.line("  %s: copied %d, skipped %d, failed %d", p.Setting, p.Copied, p.Skipped, p.Failed)
		}
	}
	t.line("Las reglas de proyecto y de organización no se copian por aquí: solo en la web, por una persona.")
	if none {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}
