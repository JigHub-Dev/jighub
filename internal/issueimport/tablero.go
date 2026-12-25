package issueimport

// Lo que cada issue abierto tiene en GitHub Projects: el campo «Status» decide su columna del tablero, «Due date» o «Target
// date» su fecha límite y «Estimate» su estimación; los demás campos de lista e iteración («Priority», «Size», «Sprint»…)
// quedan escritos al pie de la descripción. Solo se lee por GraphQL, con token y con el permiso read:project; sin él la
// importación sigue y la columna sale de las etiquetas.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	seguimiento "jighub/internal/issues"
)

// boardPages acota las páginas de issues abiertos que se preguntan.
const boardPages = 50

// boarder lo cumple el origen que sabe qué dice su tablero de cada issue abierto (por su número allí).
type boarder interface {
	boardColumns(ctx context.Context) (map[int]boardItem, error)
}

// boardCut es «el tablero se leyó solo en parte»: read son los issues abiertos que se llegaron a mirar.
type boardCut struct {
	read int
	err  error // nil: pasaban de boardPages
}

func (e *boardCut) Error() string { return "GitHub Projects se leyó solo en parte" }
func (e *boardCut) Unwrap() error { return e.err }

type boardItem struct {
	Column, Due string
	Estimate    *int32
	Fields      string // «`Priority: P1`, `Size: M`»
}

// maxBoardFields son los campos propios que se anotan de un issue.
const maxBoardFields = 10

const boardQuery = `query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){
issues(first:100,after:$after,states:OPEN){pageInfo{hasNextPage endCursor}
nodes{number projectItems(first:5){nodes{fieldValueByName(name:"Status"){... on ProjectV2ItemFieldSingleSelectValue{name}}
due:fieldValueByName(name:"Due date"){... on ProjectV2ItemFieldDateValue{date}}
target:fieldValueByName(name:"Target date"){... on ProjectV2ItemFieldDateValue{date}}
estimate:fieldValueByName(name:"Estimate"){... on ProjectV2ItemFieldNumberValue{number}}
fieldValues(first:20){nodes{... on ProjectV2ItemFieldSingleSelectValue{name field{... on ProjectV2FieldCommon{name}}}
... on ProjectV2ItemFieldIterationValue{title field{... on ProjectV2FieldCommon{name}}}}}}}}}}}`

func (g *GitHub) boardColumns(ctx context.Context) (map[int]boardItem, error) {
	if !g.Authenticated() {
		return nil, nil
	}
	out := map[int]boardItem{}
	vars := map[string]any{"owner": g.repo.Owner, "name": g.repo.Name, "after": nil}
	read := 0
	for range boardPages {
		var data struct {
			Repository struct {
				Issues struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						Number       int `json:"number"`
						ProjectItems struct {
							Nodes []struct {
								Status *struct {
									Name string `json:"name"`
								} `json:"fieldValueByName"`
								Due, Target *struct {
									Date string `json:"date"`
								}
								Estimate *struct {
									Number float64 `json:"number"`
								}
								FieldValues struct {
									Nodes []struct {
										Name, Title string
										Field       struct{ Name string }
									}
								}
							} `json:"nodes"`
						} `json:"projectItems"`
					} `json:"nodes"`
				} `json:"issues"`
			} `json:"repository"`
		}
		if err := g.GraphQL(ctx, boardQuery, vars, &data); err != nil {
			if read > 0 {
				err = &boardCut{read, err}
			}
			return out, err
		}
		issues := data.Repository.Issues
		read += len(issues.Nodes)
		for _, n := range issues.Nodes {
			var got boardItem
			var fields []string
			for _, item := range n.ProjectItems.Nodes {
				// Con el issue en varios proyectos gana lo más avanzado; de fecha y estimación, la primera que haya.
				if item.Status != nil {
					if c := statusColumn(item.Status.Name); c == "review" || c != "" && got.Column == "" {
						got.Column = c
					}
				}
				for _, d := range []*struct {
					Date string `json:"date"`
				}{item.Due, item.Target} {
					if d != nil && got.Due == "" {
						got.Due = d.Date
					}
				}
				if e := item.Estimate; e != nil && got.Estimate == nil && e.Number >= 0 && e.Number <= seguimiento.MaxEstimate && e.Number == math.Trunc(e.Number) {
					points := int32(e.Number)
					got.Estimate = &points
				}
				for _, v := range item.FieldValues.Nodes {
					value := v.Name
					if value == "" {
						value = v.Title
					}
					if value == "" || v.Field.Name == "" || strings.EqualFold(v.Field.Name, "Status") || len(fields) >= maxBoardFields {
						continue
					}
					if f := codeSpan(Clip(cleanLine(v.Field.Name+": "+value), 80)); !slices.Contains(fields, f) {
						fields = append(fields, f)
					}
				}
			}
			got.Fields = strings.Join(fields, ", ")
			if got != (boardItem{}) {
				out[n.Number] = got
			}
		}
		if !issues.PageInfo.HasNextPage || issues.PageInfo.EndCursor == "" {
			return out, nil
		}
		vars["after"] = issues.PageInfo.EndCursor
	}
	return out, &boardCut{read: read}
}

// statusColumn traduce el nombre de un estado («In Progress», «In review») a una columna; vacío es «por hacer».
func statusColumn(name string) string {
	return labelColumns[strings.ToLower(strings.TrimSpace(name))]
}

// readBoard pregunta el tablero antes de empezar. Que falle no detiene nada.
func (x *run) readBoard(ctx context.Context, prov Provider) {
	src, ok := prov.(boarder)
	if !ok {
		return
	}
	columns, err := src.boardColumns(ctx)
	x.columns = columns
	var cut *boardCut
	switch {
	case err == nil || ctx.Err() != nil:
	case errors.As(err, &cut):
		x.omit(fmt.Sprintf("GitHub Projects se leyó solo en parte (%d issues abiertos): los demás entran con la columna de sus etiquetas, sin fecha límite, estimación ni campos del tablero.", cut.read))
	case errors.Is(err, ErrDenied):
		x.omit("GitHub Projects no se leyó (el token necesita read:project): la columna sale de las etiquetas, sin fecha límite, estimación ni campos del tablero.")
	case !errors.Is(err, ErrNotFound): // sin GraphQL no hay tablero que leer
		x.omit("GitHub Projects no se pudo leer: la columna sale de las etiquetas, sin fecha límite, estimación ni campos del tablero.")
	}
}
