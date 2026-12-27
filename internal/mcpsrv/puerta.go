package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Si ahora se puede entrar cambios, y por qué no (horario del agente y los demás frenos). Todo lo decide /api/v1.

type canLandInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Paths   []string `json:"paths,omitempty" jsonschema:"rutas que vas a cambiar (hasta 50): dice qué zonas protegidas y qué responsables las cubren"`
	Trunk   string   `json:"trunk,omitempty" jsonschema:"tronco de destino; vacío es principal"`
	Since   uint64   `json:"since,omitempty" jsonschema:"tu base @N: dice qué entró desde entonces en paths (admiten a.go:10-40) y si choca"`
	Agent   string   `json:"except_agent,omitempty" jsonschema:"tu agente de jig: lo tuyo no cuenta como de otros"`
}

// landAnswer es lo que GET …/land-status dice además de si se puede: ventanas y, por ruta, zonas y responsables.
type landAnswer struct {
	Freezes []struct {
		Trunk    string    `json:"trunk"`
		StartsAt time.Time `json:"starts_at"`
		EndsAt   time.Time `json:"ends_at"`
		Reason   string    `json:"reason"`
		Active   bool      `json:"active"`
	} `json:"freezes"`
	Paths []struct {
		Path   string   `json:"path"`
		Zones  []string `json:"zones"`
		Owners []struct {
			User string `json:"user"`
		} `json:"owners"`
	} `json:"paths"`
	ZonesUnknown bool   `json:"zones_unknown"`
	OwnersUnread string `json:"owners_unread_reason"`
}

func (l landAnswer) text() string {
	var b strings.Builder
	for _, f := range l.Freezes {
		what := "todo el proyecto"
		if f.Trunk != "" {
			what = "el tronco " + f.Trunk
		}
		when := "desde el " + f.StartsAt.Format(time.RFC3339)
		if f.Active {
			when = "rige ahora"
		}
		b.WriteString("\nCongelación de " + what + ": " + when + ", hasta el " + f.EndsAt.Format(time.RFC3339) + ". Motivo: " + f.Reason)
	}
	for _, p := range l.Paths {
		b.WriteString("\n" + p.Path + ": ")
		switch {
		case len(p.Zones) > 0:
			b.WriteString("zona protegida " + strings.Join(p.Zones, ", ") + " (lo que la toque espera a que lo apruebe una persona)")
		case l.ZonesUnknown:
			b.WriteString("no se sabe si cae en una zona protegida")
		default:
			b.WriteString("sin zona protegida")
		}
		var who []string
		for _, o := range p.Owners {
			who = append(who, "@"+o.User)
		}
		if len(who) > 0 {
			b.WriteString("; responsables " + strings.Join(who, ", "))
		}
	}
	if l.OwnersUnread != "" {
		b.WriteString("\nResponsables sin mirar: " + l.OwnersUnread + ".")
	}
	return b.String()
}

func (s *session) canLand(ctx context.Context, in canLandInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for _, x := range in.Paths {
		q.Add("path", x)
	}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if in.Since > 0 {
		q.Set("since", strconv.FormatUint(in.Since, 10))
	}
	if in.Agent != "" {
		q.Set("except_agent", in.Agent)
	}
	route := base + "/land-status"
	if len(q) > 0 {
		route += "?" + q.Encode()
	}
	var got struct {
		landAnswer
		CanLand bool `json:"can_land"`
		Reasons []struct {
			Reason string `json:"reason"`
		} `json:"reasons"`
		Until      *time.Time `json:"until"`
		TrunkRules []struct {
			Reason string `json:"reason"`
		} `json:"trunk_rules"`
		Underneath      *underAnswer `json:"underneath"`
		TrunkRed        *trunkRed    `json:"trunk_red"`
		TrunkRedUnknown bool         `json:"trunk_red_unknown"`
		Others          []struct {
			Kind   string   `json:"kind"`
			Agent  string   `json:"agent"`
			Note   string   `json:"note"`
			Number int      `json:"number"`
			Paths  []string `json:"paths"`
		} `json:"others"`
		OthersUnread []string `json:"others_unread"`
	}
	if err := s.get(ctx, route, &got); err != nil {
		return "", err
	}
	under := ""
	if got.Underneath != nil {
		t := newText(ctx, textInput{})
		underText(t, *got.Underneath)
		under = "\n\n" + t.finish()
	}
	if len(got.Others) > 0 || len(got.OthersUnread) > 0 {
		t := newText(ctx, textInput{})
		t.line("Quién más está ahora en esas rutas:")
		if len(got.Others) > 0 {
			t.open()
			for _, o := range got.Others {
				what := map[string]string{"draft": "cambiando sin entrar", "intent": "avisó que va a tocarla", "proposal": "propuesta abierta"}[o.Kind]
				if o.Number > 0 {
					what += " #" + strconv.Itoa(o.Number)
				}
				t.line("%s · %s · %s · %s", t.path(o.Agent), what, t.path(strings.Join(o.Paths, ", ")), t.inline(o.Note, 120))
			}
			t.close()
		}
		if len(got.OthersUnread) > 0 {
			t.line("No se pudo leer todo: puede haber alguien más.")
		}
		under += "\n\n" + t.finish()
	}
	if got.TrunkRed != nil || got.TrunkRedUnknown {
		t := newText(ctx, textInput{})
		got.TrunkRed.lines(t)
		if got.TrunkRedUnknown {
			t.line("No se pudo saber si el tronco está en rojo.")
		}
		under += "\n\n" + t.finish()
	}
	if got.CanLand {
		yes := "Sí: ahora puedes entrar cambios en " + in.Project + "."
		for _, r := range got.TrunkRules {
			yes += "\n- No en cualquier tronco: " + r.Reason
		}
		return yes + got.text() + under, nil
	}
	var why []string
	for _, r := range got.Reasons {
		why = append(why, "- "+r.Reason)
	}
	out := "No: ahora no puedes entrar cambios en " + in.Project + ". Leer sí.\n" + strings.Join(why, "\n")
	if got.Until != nil {
		out += "\nComo pronto, a partir del " + got.Until.Format(time.RFC3339) + "."
	}
	out += "\nSi es por permisos, tu cambio va como propuesta: write_files o propose_change (contributing dice si puedes). Si es pasajero (parada, presupuesto, horario, congelación), guarda o suelta lo tomado y aguarda con wait_for for=turn."
	return out + got.text() + under, nil
}
