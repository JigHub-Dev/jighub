package accounts

// Propiedades propias de los proyectos de una organización (docs/diseno/propiedades-de-proyecto.md). Las definen los dueños;
// les da valor quien administra el proyecto y además es de la organización. Quien no es de la organización no las ve, ni en
// proyectos públicos: quien llama a las lecturas de aquí ya lo comprobó.
//
// El valor por omisión lo pone la base al nacer un proyecto. «Obligatoria» no deja dejarla vacía al editar; un proyecto puede
// no tenerla todavía (se creó antes, se traspasó o no hay valor por omisión) y la lista lo señala.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Topes.
const (
	MaxOrgProperties   = 20
	MaxPropertyOptions = 50
	MaxPropertyName    = 40
	MaxPropertyValue   = 100
)

// Clases de propiedad.
const (
	PropertyText = "text"
	PropertyList = "list"
)

// PropertyInput es lo que se define. Al editar, la clase no cambia.
type PropertyInput struct {
	Name     string
	Kind     string
	Options  []string // solo de PropertyList; las líneas vacías no cuentan
	Required bool     // no se puede dejar vacía al editar un proyecto
	Default  string   // con el que nacen los proyectos nuevos; "" es ninguno
}

var errNoProperty = notFound("Esa propiedad ya no existe. Vuelve a cargar la página.")

// ErrPropertyValuesPeople: quitar de la lista un valor que hay puesto borra ese valor de los proyectos sin vuelta.
var ErrPropertyValuesPeople = forbidden("Quitar un valor que hay puesto en proyectos no se deshace y lo hace una persona: pídeselo a quien responde por ti, o deja el valor en la lista.")

// ErrPropertyRequiredPeople: dejar de exigir una propiedad afloja lo que todo proyecto tiene que declarar.
var ErrPropertyRequiredPeople = forbidden("Dejar de exigir una propiedad, o borrar una obligatoria, lo hace una persona: pídeselo a quien responde por ti.")

// propertyText limpia un texto de una línea que se enseña a otros: sin controles ni marcas invisibles y con tope.
func propertyText(raw, what string, limit int) (string, error) {
	v := strings.TrimSpace(raw)
	switch {
	case v == "":
		return "", invalid("Falta %s.", what)
	case !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}):
		return "", invalid("En %s no valen saltos de línea, tabuladores ni caracteres invisibles.", what)
	case utf8.RuneCountInString(v) > limit:
		return "", invalid("Como mucho %d caracteres en %s.", limit, what)
	}
	return v, nil
}

func propertyName(raw string) (string, error) {
	name, err := propertyText(raw, "el nombre", MaxPropertyName)
	if err == nil && strings.Contains(name, ":") { // el filtro de la API es nombre:valor
		return "", invalid("El nombre no puede llevar dos puntos.")
	}
	return name, err
}

func propertyOptions(raw []string) ([]string, error) {
	out := []string{}
	for _, line := range raw {
		if strings.TrimSpace(line) == "" {
			continue
		}
		v, err := propertyText(line, "un valor de la lista", MaxPropertyValue)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, v) }) {
			return nil, invalid("«%s» está repetido en la lista.", v)
		}
		if len(out) == MaxPropertyOptions {
			return nil, invalid("Una lista admite como mucho %d valores.", MaxPropertyOptions)
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, invalid("Una propiedad de lista necesita al menos un valor, uno por línea.")
	}
	return out, nil
}

// propertyValue deja raw, que no está vacío, como se guarda en la propiedad def: en una lista, con la forma del valor de la
// definición.
func propertyValue(def store.OrgProperty, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if def.Kind != PropertyList {
		return propertyText(v, "«"+def.Name+"»", MaxPropertyValue)
	}
	i := slices.IndexFunc(def.Options, func(o string) bool { return strings.EqualFold(o, v) })
	if i < 0 {
		return "", atField(invalid("«%s» no está entre los valores de «%s»: %s.", v, def.Name, strings.Join(def.Options, ", ")),
			campoerr.Dato{Field: "values", Allowed: def.Options})
	}
	return def.Options[i], nil
}

// propertyDefault es el valor por omisión que se guarda; "" es ninguno.
func propertyDefault(def store.OrgProperty, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return propertyValue(def, raw)
}

// MissingProperties son los nombres de las obligatorias que un proyecto con esos valores no tiene, en el orden de defs.
func MissingProperties(defs []store.OrgProperty, have map[uuid.UUID]string) []string {
	var out []string
	for _, d := range defs {
		if d.Required && have[d.ID] == "" {
			out = append(out, d.Name)
		}
	}
	return out
}

// ProjectPropertyValues es lo que tienen puesto esos proyectos de org, por proyecto y propiedad. Quien llama ya decidió que
// quien mira es de la organización y que puede leer cada uno de los proyectos.
func ProjectPropertyValues(ctx context.Context, q store.Querier, org uuid.UUID, projects []uuid.UUID) (map[uuid.UUID]map[uuid.UUID]string, error) {
	out := map[uuid.UUID]map[uuid.UUID]string{}
	if len(projects) == 0 {
		return out, nil
	}
	rows, err := q.ListProjectPropertyValues(ctx, store.ListProjectPropertyValuesParams{OrgID: org, ProjectIds: projects})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if out[r.ProjectID] == nil {
			out[r.ProjectID] = map[uuid.UUID]string{}
		}
		out[r.ProjectID][r.PropertyID] = r.Value
	}
	return out, nil
}

// MatchProperties dice si los valores de un proyecto cumplen todos los filtros, sin distinguir mayúsculas. Un filtro "" pide
// que no tenga valor.
func MatchProperties(have, want map[uuid.UUID]string) bool {
	for id, v := range want {
		got, set := have[id]
		if set != (v != "") || !strings.EqualFold(got, v) {
			return false
		}
	}
	return true
}

// defineProperties corre fn si c es dueño de la organización (un token, con org.properties marcado), con la organización bloqueada: los topes y el
// borrado de valores no se cruzan con quien los está poniendo.
func (s *Service) defineProperties(ctx context.Context, c Caller, org store.Organization, fn func(ctx context.Context, q *store.Queries) error) error {
	res, act := authz.OrgRes(org.ID), authz.OrgSettings
	if c.Actor.Token != nil {
		act = authz.OrgProperties
	} else if !c.Actor.IsHuman() {
		return forbidden("No puedes definir propiedades.")
	}
	if err := s.must(ctx, c, act, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	can := s.allowed(c, act, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, org.ID); err != nil {
			return err
		}
		return fn(ctx, q)
	})
}

func propertyDetail(p store.OrgProperty) map[string]any {
	return map[string]any{"nombre": p.Name, "clase": p.Kind, "valores": p.Options, "obligatoria": p.Required, "por_omisión": p.DefaultValue}
}

var errPropertyTaken = conflict("Ya hay una propiedad con ese nombre.")

// CreateProperty define una propiedad nueva. Solo dueños.
func (s *Service) CreateProperty(ctx context.Context, c Caller, org store.Organization, in PropertyInput) (store.OrgProperty, error) {
	var out store.OrgProperty
	err := s.defineProperties(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		name, err := propertyName(in.Name)
		if err != nil {
			return err
		}
		options := []string{} // nil se guardaría como NULL
		switch in.Kind {
		case PropertyText:
		case PropertyList:
			if options, err = propertyOptions(in.Options); err != nil {
				return err
			}
		default:
			return invalid("La propiedad es de texto o de lista.")
		}
		def, err := propertyDefault(store.OrgProperty{Name: name, Kind: in.Kind, Options: options}, in.Default)
		if err != nil {
			return err
		}
		n, err := q.CountOrgProperties(ctx, org.ID)
		if err != nil {
			return err
		}
		if n >= MaxOrgProperties {
			return invalid("Una organización admite como mucho %d propiedades. Borra una para crear otra.", MaxOrgProperties)
		}
		if out, err = q.InsertOrgProperty(ctx, store.InsertOrgPropertyParams{OrgID: org.ID, Name: name, Kind: in.Kind, Options: options,
			Required: in.Required, DefaultValue: def}); err != nil {
			if isUnique(err) {
				return errPropertyTaken
			}
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgPropertyCreated, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: propertyDetail(out)}.By(c.Actor))
	})
	return out, err
}

// UpdateProperty cambia el nombre, los valores posibles de las de lista, si es obligatoria y el valor por omisión; in.Kind no
// cuenta. Un valor que se quita de la lista se borra de los proyectos que lo tenían; uno que solo cambia de mayúsculas se
// conserva. El valor por omisión nuevo vale para los proyectos que nazcan después: no toca los que ya hay.
func (s *Service) UpdateProperty(ctx context.Context, c Caller, org store.Organization, id uuid.UUID, in PropertyInput) error {
	return s.defineProperties(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		before, err := q.GetOrgProperty(ctx, store.GetOrgPropertyParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoProperty
		}
		if err != nil {
			return err
		}
		if before.Required && !in.Required && !c.Actor.IsHuman() {
			return ErrPropertyRequiredPeople
		}
		clean, err := propertyName(in.Name)
		if err != nil {
			return err
		}
		next := []string{}
		var removed int64
		var def string
		if before.Kind == PropertyList {
			if next, err = propertyOptions(in.Options); err != nil {
				return err
			}
			for _, old := range before.Options {
				i := slices.IndexFunc(next, func(o string) bool { return strings.EqualFold(o, old) })
				if i >= 0 && next[i] != old {
					if err := q.RenamePropertyValue(ctx, store.RenamePropertyValueParams{PropertyID: id, OldValue: old, NewValue: next[i]}); err != nil {
						return err
					}
				}
			}
			if removed, err = q.DeletePropertyValuesNotIn(ctx, store.DeletePropertyValuesNotInParams{PropertyID: id, Keep: next}); err != nil {
				return err
			}
			// La transacción se deshace entera: no se borró nada.
			if removed > 0 && !c.Actor.IsHuman() {
				return ErrPropertyValuesPeople
			}
		}
		if def, err = propertyDefault(store.OrgProperty{Name: clean, Kind: before.Kind, Options: next}, in.Default); err != nil {
			return err
		}
		after, err := q.UpdateOrgProperty(ctx, store.UpdateOrgPropertyParams{ID: id, OrgID: org.ID, Name: clean, Options: next,
			Required: in.Required, DefaultValue: def})
		if err != nil {
			if isUnique(err) {
				return errPropertyTaken
			}
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgPropertyChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"antes": propertyDetail(before), "después": propertyDetail(after), "valores_borrados": removed}}.By(c.Actor))
	})
}

// DeleteProperty borra la propiedad y sus valores en todos los proyectos.
func (s *Service) DeleteProperty(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	return s.defineProperties(ctx, c, org, func(ctx context.Context, q *store.Queries) error {
		before, err := q.GetOrgProperty(ctx, store.GetOrgPropertyParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoProperty
		}
		if err != nil {
			return err
		}
		if before.Required && !c.Actor.IsHuman() {
			return ErrPropertyRequiredPeople
		}
		// Lo que borra un agente queda en la papelera de la organización, con los valores de cada proyecto.
		if !c.Actor.IsHuman() {
			tx, open := db.TxFrom(ctx)
			if !open {
				return errors.New("propiedades: sin transacción para la papelera")
			}
			if err := papelera.Keep(ctx, tx, c.Actor, papelera.What{Kind: papelera.OrgProperty, ID: id, Org: org.ID}); err != nil {
				return err
			}
		}
		if _, err := q.DeleteOrgProperty(ctx, store.DeleteOrgPropertyParams{ID: id, OrgID: org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgPropertyDeleted, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: propertyDetail(before)}.By(c.Actor))
	})
}

// PropertyValues son valores por propiedad; "" quita el valor.
type PropertyValues = map[uuid.UUID]string

// SetProjectProperties pone los valores que se nombran; los demás quedan como están y "" quita el suyo, salvo en una
// obligatoria, que no admite quedar vacía. Pide project.settings y pertenecer a la organización. O entran todos o ninguno.
func (s *Service) SetProjectProperties(ctx context.Context, c Caller, p store.Project, values PropertyValues) error {
	return s.setProperties(ctx, c, p.OrgID, []store.Project{p}, values)
}

// setProperties pone values en todos los proyectos de org en una sola transacción.
func (s *Service) setProperties(ctx context.Context, c Caller, org uuid.UUID, projects []store.Project, values PropertyValues) error {
	// refused es el primero que quien actúa no puede cambiar; nil: puede con todos.
	refused := func(ctx context.Context, az *authz.Authorizer) *store.Project {
		role, err := az.OrgRole(ctx, c.Actor, org)
		for i, p := range projects {
			if err != nil || role == authz.RoleNone || !az.Can(ctx, c.Actor, authz.ProjectSettings, authz.ProjectRes(p)) {
				return &projects[i]
			}
		}
		return nil
	}
	may := func(ctx context.Context, az *authz.Authorizer) bool { return refused(ctx, az) == nil }
	deny := func(ctx context.Context) error {
		p := refused(ctx, s.az)
		if p == nil {
			p = &projects[0]
		}
		err := s.denied(ctx, c, &org, authz.ProjectSettings, "project", p.Slug)
		if len(projects) > 1 {
			return forbidden("No se cambió ningún proyecto: no puedes cambiar las propiedades de «" + p.Slug + "».")
		}
		return err
	}
	if !may(ctx, s.az) {
		return deny(ctx)
	}
	can := permit{actor: c.Actor.ID, may: may, deny: deny}
	return s.locked(ctx, org, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, org); err != nil { // contra un cambio de las definiciones
			return err
		}
		defs, err := q.ListOrgProperties(ctx, org)
		if err != nil {
			return err
		}
		byID := map[uuid.UUID]store.OrgProperty{}
		for _, d := range defs {
			byID[d.ID] = d
		}
		for _, p := range projects {
			if err := applyProperties(ctx, q, c, p, byID, values); err != nil {
				return err
			}
		}
		return nil
	})
}

// applyProperties cambia los valores de un proyecto y lo anota en la auditoría.
func applyProperties(ctx context.Context, q *store.Queries, c Caller, p store.Project, byID map[uuid.UUID]store.OrgProperty, values PropertyValues) error {
	all, err := ProjectPropertyValues(ctx, q, p.OrgID, []uuid.UUID{p.ID})
	if err != nil {
		return err
	}
	current := all[p.ID]
	changes := map[string]any{}
	for id, raw := range values {
		def, found := byID[id]
		if !found {
			return errNoProperty
		}
		v := strings.TrimSpace(raw)
		switch {
		case v != "":
			if v, err = propertyValue(def, v); err != nil {
				return err
			}
		case def.Required:
			return invalid("«%s» es obligatoria: no se puede dejar vacía.", def.Name)
		}
		old := current[id]
		if v == old {
			continue
		}
		if v == "" {
			if _, err := q.DeleteProjectPropertyValue(ctx, store.DeleteProjectPropertyValueParams{ProjectID: p.ID, PropertyID: id}); err != nil {
				return err
			}
		} else {
			n, err := q.SetProjectPropertyValue(ctx, store.SetProjectPropertyValueParams{ProjectID: p.ID, PropertyID: id, Value: v})
			if err != nil {
				return err
			}
			if n == 0 { // el proyecto ya no es de la organización
				return errNoProperty
			}
		}
		changes[def.Name] = map[string]any{"antes": old, "después": v}
	}
	if len(changes) == 0 {
		return nil
	}
	return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectPropertiesChanged, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
		Detail: map[string]any{"propiedades": changes}}.By(c.Actor))
}
