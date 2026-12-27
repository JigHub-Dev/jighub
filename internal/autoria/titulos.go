package autoria

// El título de la propuesta al lado del motivo de su unión, para todo lo que enseña un cambio: web, API, MCP y `jh`.
//
// jighub no copia en jig texto que una persona pueda borrar, porque allí no se puede reescribir: el motivo de una unión solo
// dice «(propuesta #n …)», y así lo repite jig al revertirla o repararla; el propósito del tronco de una propuesta es
// «Propuesta #n». Al enseñarlo se le pone al lado el título que la propuesta tiene ahora, leído de su sitio. Lo ve quien lee
// el proyecto, igual que la propuesta: solo se pasan aquí motivos de proyectos que ya se comprobó que quien mira puede leer.
//
// El «#n» de un motivo no basta para saber de qué propuesta habla: un derivado trae los motivos de su original y cualquiera
// puede escribirlos a mano, así que solo hay título si la marca del motivo es, en ese proyecto, la de esa propuesta
// (change_marks). Lo que un derivado copió de su original lleva la marca de allí (origen.go).

import (
	"context"
	"regexp"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// proposalMotiveRE casa con los motivos sin título que escribe jighub (proposals), solos o dentro de lo que jig escribe sobre
// ellos. Los anteriores ya llevan el título escrito y se quedan como están.
var proposalMotiveRE = regexp.MustCompile(`(?:Unir|Copia de prueba) \[jh-([0-9a-f]{12})\] \(propuesta #([0-9]{1,9})(?: de (?:@|[a-z]+:)|, versión )`)

// proposalPurposeRE casa con el propósito del tronco corto de una propuesta, que además es el motivo de su primer cambio.
var proposalPurposeRE = regexp.MustCompile(`^Propuesta #([0-9]{1,9})$`)

// Motivo es un motivo (o propósito) por enseñar y el proyecto de su cambio. Texto apunta siempre a una copia para pintar,
// nunca a algo guardado en la caché de lo leído de jig.
type Motivo struct {
	ProjectV uuid.UUID `json:"-"`
	Texto    *string
	// De, si no es nil, recibe de qué propuesta es el título que se puso; se queda como está si no se puso.
	De *Procedencia `json:"-"`
}

// Procedencia es la propuesta de la que salió un cambio.
type Procedencia struct {
	Numero int
	Origen uuid.UUID // el original en el que está la propuesta; uuid.Nil si es del proyecto del cambio
}

// tituloDe es de qué propuesta habla un motivo.
type tituloDe struct {
	project uuid.UUID
	number  int32
	token   string // "" en un propósito, que no lleva marca
}

// Titular pone los títulos con una sola consulta para todos; si falla, los motivos se quedan como estaban. Una vez por texto:
// la segunda lo pondría otra vez.
func Titular(ctx context.Context, q store.Querier, motives []Motivo) error {
	wanted := map[tituloDe][]Motivo{}
	var projects []uuid.UUID
	var numbers []int32
	var tokens []string
	for _, m := range motives {
		var token, number string
		if all := proposalMotiveRE.FindAllStringSubmatch(*m.Texto, -1); all != nil {
			last := all[len(all)-1] // lo de jighub va al final
			token, number = last[1], last[2]
		} else if purpose := proposalPurposeRE.FindStringSubmatch(*m.Texto); purpose != nil {
			number = purpose[1]
		} else {
			continue
		}
		n, err := strconv.ParseInt(number, 10, 32)
		if err != nil {
			continue
		}
		k := tituloDe{m.ProjectV, int32(n), token}
		if wanted[k] == nil {
			projects = append(projects, k.project)
			numbers = append(numbers, k.number)
			if token != "" {
				tokens = append(tokens, token)
			}
		}
		wanted[k] = append(wanted[k], m)
	}
	if len(wanted) == 0 {
		return nil
	}
	rows, err := q.ListProposalTitles(ctx, store.ListProposalTitlesParams{ProjectIds: projects, Numbers: numbers, Tokens: tokens})
	if err != nil {
		return err
	}
	titles := map[tituloDe]string{}
	for _, r := range rows {
		titles[tituloDe{r.ProjectID, r.Number, ""}] = r.Title
		if r.Token != "" {
			titles[tituloDe{r.ProjectID, r.Number, r.Token}] = r.Title
		}
	}
	origen := titularDeOrigenes(ctx, q, wanted, titles)
	for k, ms := range wanted {
		title, ok := titles[k]
		if !ok {
			continue
		}
		for _, m := range ms {
			if k.token == "" {
				*m.Texto += ": " + title
				continue
			}
			*m.Texto = title + " · " + *m.Texto
			if m.De != nil {
				*m.De = Procedencia{Numero: int(k.number), Origen: origen[k]}
			}
		}
	}
	return nil
}

// titularDeOrigenes añade a titles los de las marcas que no son de su proyecto y sí de un original público suyo, y dice de cuál
// es cada uno. Si falla, esos motivos se quedan sin título.
func titularDeOrigenes(ctx context.Context, q store.Querier, wanted map[tituloDe][]Motivo, titles map[tituloDe]string) map[tituloDe]uuid.UUID {
	de := map[tituloDe]uuid.UUID{}
	missing := map[uuid.UUID][]tituloDe{}
	for k := range wanted {
		if _, ok := titles[k]; !ok && k.token != "" {
			missing[k.project] = append(missing[k.project], k)
		}
	}
	for project, keys := range missing {
		for _, o := range origenesPublicos(ctx, q, project) {
			p := store.ListProposalTitlesParams{}
			for _, k := range keys {
				p.ProjectIds, p.Numbers, p.Tokens = append(p.ProjectIds, o.id), append(p.Numbers, k.number), append(p.Tokens, k.token)
			}
			all := rls.Maintenance(ctx, "autoría: el título en un original público de lo que un derivado copió de él") // idioma: no (solo va al registro)
			rows, err := q.ListProposalTitles(all, p)
			if err != nil {
				return de
			}
			for _, r := range rows {
				k := tituloDe{project, r.Number, r.Token}
				if r.Token != "" && slices.Contains(keys, k) {
					titles[k], de[k] = r.Title, o.id
				}
			}
		}
	}
	return de
}
