package boards

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Vistas por persona (docs/diseno/VISTAS-DE-TABLERO-POR-PERSONA.md). No cambian el tablero, así que no piden poder editarlo
// ni que esté abierto. Quien llame comprueba antes Access.CanKeepViews: aquí solo se garantiza que cada consulta es de su
// dueña.

const (
	// MaxMyViews son las vistas propias que una persona guarda en un tablero.
	MaxMyViews = 20
	// MaxMyViewsOrg son las que guarda entre todos los tableros de una organización.
	MaxMyViewsOrg = 200
	// maxMyViewConfig son los bytes de la configuración de una vista propia: la guarda cualquiera que lea el tablero.
	maxMyViewConfig = 4 << 10
)

func myViewOf(r store.BoardUserView) View {
	v := viewOf(store.BoardView{ID: r.ID, BoardID: r.BoardID, Name: r.Name, Layout: r.Layout, Config: r.Config})
	v.Personal = true
	return v
}

func validMyView(layout string, cfg ViewConfig) error {
	if !validLayout(layout) {
		return ErrLayout
	}
	if !ValidScale(cfg.Scale) {
		return ErrScale
	}
	if len(cfg.JSON()) > maxMyViewConfig {
		return ErrViewTooBig
	}
	return nil
}

// MyViews son las vistas propias de la persona en el tablero.
func (s *Service) MyViews(ctx context.Context, b Board, user uuid.UUID) ([]View, error) {
	rows, err := s.q.ListMyBoardViews(ctx, store.ListMyBoardViewsParams{BoardID: b.ID, UserID: user})
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for _, r := range rows {
		out = append(out, myViewOf(r))
	}
	return out, nil
}

// WithMine añade a d las vistas propias de quien mira, después de las del tablero, y anota la que eligió por omisión si
// todavía existe.
func (s *Service) WithMine(ctx context.Context, d *Data, user uuid.UUID) error {
	mine, err := s.MyViews(ctx, d.Board, user)
	if err != nil {
		return err
	}
	d.Views = append(d.Views, mine...)
	id, err := s.q.GetMyBoardDefault(ctx, store.GetMyBoardDefaultParams{BoardID: d.Board.ID, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, ok := d.View(id); ok {
		d.Default = id
	}
	return nil
}

// AddMyView guarda una vista propia.
func (s *Service) AddMyView(ctx context.Context, b Board, user uuid.UUID, name, layout string, cfg ViewConfig) (View, error) {
	name, err := cleanViewName(name)
	if err != nil {
		return View{}, err
	}
	if err := validMyView(layout, cfg); err != nil {
		return View{}, err
	}
	r, err := s.q.InsertMyBoardView(ctx, store.InsertMyBoardViewParams{BoardID: b.ID, UserID: user, Name: name, Layout: layout,
		Config: cfg.JSON(), MaxBoard: MaxMyViews, MaxOrg: MaxMyViewsOrg})
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrMyViewLimit
	}
	if err != nil {
		return View{}, err
	}
	return myViewOf(r), nil
}

func (s *Service) myView(ctx context.Context, b Board, user, id uuid.UUID) (View, error) {
	mine, err := s.MyViews(ctx, b, user)
	if err != nil {
		return View{}, err
	}
	for _, v := range mine {
		if v.ID == id {
			return v, nil
		}
	}
	return View{}, ErrView
}

func (s *Service) updateMyView(ctx context.Context, b Board, user uuid.UUID, v View) error {
	_, err := s.q.UpdateMyBoardView(ctx, store.UpdateMyBoardViewParams{BoardID: b.ID, UserID: user, ID: v.ID, Name: v.Name,
		Layout: v.Layout, Config: v.Config.JSON()})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrView
	}
	return err
}

// SaveMyView cambia lo que muestra una vista propia.
func (s *Service) SaveMyView(ctx context.Context, b Board, user, id uuid.UUID, cfg ViewConfig) error {
	v, err := s.myView(ctx, b, user, id)
	if err != nil {
		return err
	}
	if err := validMyView(v.Layout, cfg); err != nil {
		return err
	}
	v.Config = cfg
	return s.updateMyView(ctx, b, user, v)
}

// RenameMyView cambia el nombre de una vista propia.
func (s *Service) RenameMyView(ctx context.Context, b Board, user, id uuid.UUID, name string) error {
	name, err := cleanViewName(name)
	if err != nil {
		return err
	}
	v, err := s.myView(ctx, b, user, id)
	if err != nil {
		return err
	}
	v.Name = name
	return s.updateMyView(ctx, b, user, v)
}

// MyViewChange es lo que se cambia de una vez en una vista propia: lo que va en nil no se toca.
type MyViewChange struct {
	Name, Filter, Sort, Group, Field, Dates, Start, Scale *string
	Desc                                                  *bool
	Columns                                               *[]string
}

// Apply pone en cfg lo que el cambio trae (el nombre va aparte).
func (c MyViewChange) Apply(cfg ViewConfig) ViewConfig {
	for _, x := range []struct {
		from *string
		to   *string
	}{{c.Filter, &cfg.Filter}, {c.Sort, &cfg.Sort}, {c.Group, &cfg.Group}, {c.Field, &cfg.Field}, {c.Dates, &cfg.Dates}, {c.Start, &cfg.Start}, {c.Scale, &cfg.Scale}} {
		if x.from != nil {
			*x.to = *x.from
		}
	}
	cfg.Filter = strings.TrimSpace(cfg.Filter)
	if c.Desc != nil {
		cfg.Desc = *c.Desc
	}
	if c.Columns != nil {
		cfg.Columns = *c.Columns
	}
	return cfg
}

// ChangeMyView cambia nombre y contenido de una vista propia, validando todo antes de escribir nada.
func (s *Service) ChangeMyView(ctx context.Context, b Board, user, id uuid.UUID, ch MyViewChange) (View, error) {
	v, err := s.myView(ctx, b, user, id)
	if err != nil {
		return View{}, err
	}
	if ch.Name != nil {
		if v.Name, err = cleanViewName(*ch.Name); err != nil {
			return View{}, err
		}
	}
	v.Config = ch.Apply(v.Config)
	if err := validMyView(v.Layout, v.Config); err != nil {
		return View{}, err
	}
	return v, s.updateMyView(ctx, b, user, v)
}

// DeleteMyView borra una vista propia; si era la elegida por omisión, deja de haber elegida.
func (s *Service) DeleteMyView(ctx context.Context, b Board, user, id uuid.UUID) error {
	n, err := s.q.DeleteMyBoardView(ctx, store.DeleteMyBoardViewParams{BoardID: b.ID, UserID: user, ID: id})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrView
	}
	def, err := s.q.GetMyBoardDefault(ctx, store.GetMyBoardDefaultParams{BoardID: b.ID, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && def != id {
		return nil
	}
	if err != nil {
		return err
	}
	return s.q.ClearMyBoardDefault(ctx, store.ClearMyBoardDefaultParams{BoardID: b.ID, UserID: user})
}

// SetDefaultView fija la vista en la que se le abre el tablero a la persona: una del tablero o una suya. uuid.Nil la quita.
func (s *Service) SetDefaultView(ctx context.Context, b Board, user, id uuid.UUID) error {
	if id == uuid.Nil {
		return s.q.ClearMyBoardDefault(ctx, store.ClearMyBoardDefaultParams{BoardID: b.ID, UserID: user})
	}
	shared, err := s.Views(ctx, b)
	if err != nil {
		return err
	}
	found := false
	for _, v := range shared {
		found = found || v.ID == id
	}
	if !found {
		if _, err := s.myView(ctx, b, user, id); err != nil {
			return err
		}
	}
	return s.q.SetMyBoardDefault(ctx, store.SetMyBoardDefaultParams{BoardID: b.ID, UserID: user, ViewID: id})
}
