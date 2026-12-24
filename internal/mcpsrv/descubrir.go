package mcpsrv

// Descubrir trabajo fuera de los proyectos propios: proyectos públicos e issues para empezar.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type starterInput struct {
	ForPeople bool   `json:"for_people,omitempty" jsonschema:"true: las marcadas para personas (buen primer cambio) en vez de las aptas para agentes"`
	Language  string `json:"language,omitempty" jsonschema:"lenguaje, por ejemplo Go"`
	Project   string `json:"project,omitempty" jsonschema:"org/proyecto: solo las de ese proyecto, también si es privado y puedes leerlo"`
	Org       string `json:"org,omitempty" jsonschema:"organización (nombre corto): solo las de sus proyectos públicos"`
	All       bool   `json:"all,omitempty" jsonschema:"true: además de lo público, las de los proyectos internos y privados que puedes leer"`
	cursorInput
	textInput
}

type exploreInput struct {
	Query      string `json:"query,omitempty" jsonschema:"texto en el nombre, la descripción, los temas o la organización; admite tema:, lenguaje:, licencia:, is:verde, is:busca-ayuda, is:con-agentes, actividad:<días>, actualizado: y orden:"`
	License    string `json:"license,omitempty" jsonschema:"SPDX (MIT), otra o ninguna"`
	Green      bool   `json:"green,omitempty" jsonschema:"solo con la última verificación en verde"`
	HelpWanted bool   `json:"help_wanted,omitempty" jsonschema:"solo los que buscan ayuda"`
	ActiveDays int    `json:"active_days,omitempty" jsonschema:"solo los que movieron su tronco en los últimos N días"`
	Sort       string `json:"sort,omitempty" jsonschema:"movimiento (por defecto), semana (lo verificado en 7 días, por gente distinta), nuevos o estrellas"`
	Topic      string `json:"topic,omitempty"`
	Language   string `json:"language,omitempty"`
	LikeOf     string `json:"similar_to,omitempty" jsonschema:"org/proyecto: los parecidos a ese (ignora los otros filtros)"`
	Collection string `json:"collection,omitempty" jsonschema:"dirección de una colección (ver list_collections): sus proyectos (ignora los otros filtros)"`
	ForYou     bool   `json:"for_you,omitempty" jsonschema:"sugeridos por lo que sigues y destacas, con la razón de cada uno (ignora los otros filtros; pide user.community)"`
	cursorInput
	textInput
}

func registerDiscovery(srv *mcp.Server, s *session) {
	add(srv, "find_starter_issues", "Issues para empezar", "Issues abiertas y sin asignar marcadas para quien llega, de proyectos públicos (con all, también los internos que lees) o, con project, de uno. Antes de tomar una, lee contributing de su proyecto.", true, s.starterIssues)
	add(srv, "list_collections", "Colecciones", "Listas de proyectos públicos elegidas a mano. Sus proyectos, con explore_projects y collection.", true, s.listCollections)
	registerAgentDirectory(srv, s)   // agentes_publicos.go
	registerPulse(srv, s)            // pulso.go
	registerRecognizedHelp(srv, s)   // reconocidas.go
	registerCreditsFile(srv, s)      // creditos.go
	registerDuplicates(srv, s)       // duplicados.go
	registerOutreach(srv, s)         // difusion.go
	registerTopics(srv, s)           // temas.go
	registerFollowing(srv, s)        // seguir.go
	registerCitationTool(srv, s)     // cita.go
	registerAuthorRelations(srv, s)  // relacion_autor.go
	registerPresentationTool(srv, s) // presentacion.go
	registerClaimTools(srv, s)       // apartar.go
	registerSentTools(srv, s)        // enviado.go
	registerAskingTools(srv, s)      // pide_ayuda.go
	add(srv, "explore_projects", "Explorar proyectos", "Proyectos públicos de este jighub, los de tronco más sano primero. Con sort=semana, lo que se mueve esta semana: cambios en verde, por cuántas personas distintas hay detrás.", true, s.exploreProjects)
}

func (s *session) starterIssues(ctx context.Context, in starterInput) (string, error) {
	q := url.Values{"limit": {"20"}, "para": {"agentes"}}
	if in.ForPeople {
		q.Set("para", "personas")
	}
	if in.Language != "" {
		q.Set("lenguaje", in.Language)
	}
	if in.All {
		q.Set("donde", "todo")
	}
	if in.Project != "" {
		if _, err := projectPath(in.Project); err != nil {
			return "", err
		}
		q.Set("proyecto", in.Project)
	}
	if in.Org != "" {
		q.Set("organizacion", in.Org)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Org       string   `json:"org"`
		Project   string   `json:"project"`
		Number    int      `json:"number"`
		Title     string   `json:"title"`
		Languages []string `json:"languages"`
		Comments  int      `json:"comments"`
	}]
	if err := s.get(ctx, "/api/v1/starters?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay issues para empezar con ese filtro.")
		return t.finish(), nil
	}
	t.open()
	for _, i := range list.Data {
		t.line("- %s/%s#%d %s (%s, %d comentarios)", i.Org, i.Project, i.Number, t.inline(i.Title, 120), t.inline(orNone(i.Languages), 80), i.Comments)
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) exploreProjects(ctx context.Context, in exploreInput) (string, error) {
	q := url.Values{"limit": {"20"}}
	for k, v := range map[string]string{"q": in.Query, "tema": in.Topic, "lenguaje": in.Language, "orden": in.Sort, "cursor": in.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var list page[struct {
		Org         string   `json:"org"`
		Project     string   `json:"project"`
		Description string   `json:"description"`
		Topics      []string `json:"topics"`
		Stars       int      `json:"stars"`
		Week        *struct {
			People   int  `json:"people"`
			Reviewed bool `json:"reviewed"`
		} `json:"week"`
		HelpWanted int      `json:"help_wanted"`
		Reasons    []string `json:"reasons"`
	}]
	if in.License != "" {
		q.Set("licencia", in.License)
	}
	if in.Green {
		q.Set("verde", "1")
	}
	if in.HelpWanted {
		q.Set("ayuda", "1")
	}
	if in.ActiveDays > 0 {
		q.Set("actividad", strconv.Itoa(in.ActiveDays))
	}
	from := "/api/v1/explore?" + q.Encode()
	if in.LikeOf != "" {
		base, err := projectPath(in.LikeOf)
		if err != nil {
			return "", err
		}
		from = withCursor(base+"/similar", in.Cursor)
	}
	if in.ForYou {
		from, in.Collection = withCursor("/api/v1/explore/for-you?limit=20", in.Cursor), ""
	}
	if in.Collection != "" {
		var col struct {
			Items json.RawMessage `json:"items"`
		}
		if err := s.get(ctx, "/api/v1/collections/"+url.PathEscape(in.Collection), &col); err != nil {
			return "", err
		}
		if len(col.Items) > 0 {
			if err := json.Unmarshal(col.Items, &list.Data); err != nil {
				return "", err
			}
		}
	} else if err := s.get(ctx, from, &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		why := "No hay proyectos con ese filtro."
		if !in.ForYou && in.Collection == "" && in.LikeOf == "" && unfiltered(q) {
			why = "Ningún proyecto público pidió salir en Explorar (lo marca quien lo lleva, en Ajustes, Presentación). Los que ves tú: my_work."
		}
		t.line("%s", why)
		return t.finish(), nil
	}
	t.open()
	for _, p := range list.Data {
		why := ""
		if p.Week != nil {
			why = fmt.Sprintf(" Esta semana: %d personas detrás", p.Week.People)
			if p.Week.Reviewed {
				why += ", revisado por alguien más"
			}
			why += "."
		}
		if p.HelpWanted > 0 {
			why += fmt.Sprintf(" Busca ayuda (tareas libres: %d).", p.HelpWanted)
		}
		for _, reason := range p.Reasons {
			why += " " + t.inline(reason, 200) + "."
		}
		t.line("- %s/%s (%d estrellas)%s %s [%s]", p.Org, p.Project, p.Stars, why, t.inline(p.Description, 100), t.inline(strings.Join(p.Topics, ", "), 120))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) listCollections(ctx context.Context, in listInput) (string, error) {
	var list page[struct {
		Slug        string `json:"slug"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Projects    int    `json:"projects"`
	}]
	if err := s.get(ctx, withCursor("/api/v1/collections?limit=30", in.Cursor), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("Todavía no hay colecciones.")
		return t.finish(), nil
	}
	t.open()
	for _, c := range list.Data {
		t.line("- %s (%d proyectos) %s: %s", t.inline(c.Slug, 80), c.Projects, t.inline(c.Title, 80), t.inline(c.Description, 160))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

// unfiltered dice si la búsqueda de Explorar no pedía nada más que la lista: entonces vacío es que ninguno pidió salir.
func unfiltered(q url.Values) bool {
	for k := range q {
		if k != "limit" && k != "cursor" && (k != "orden" || q.Get(k) == "semana") {
			return false
		}
	}
	return true
}
