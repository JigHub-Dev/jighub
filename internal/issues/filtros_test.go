package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestFiltrosGuardadosPermisosYTopes(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := issues.FilterUser{ID: e.ana.ID, Name: "ana", Triage: true}
	bot := issues.FilterUser{ID: e.bot.ID, Name: "robot"} // sin triaje
	anon := issues.FilterUser{}

	mio, err := e.svc.CreateFilter(ctx, e.cp, ana, issues.NewFilter{Name: "  Míos  ", Search: "is:open asignado:yo"})
	if err != nil || mio.Name != "Míos" || mio.Shared {
		t.Fatalf("propio: %+v %v", mio, err)
	}
	comun, err := e.svc.CreateFilter(ctx, e.cp, ana, issues.NewFilter{Name: "Abiertos", Search: "is:open", Shared: true, Pinned: true})
	if err != nil || !comun.Shared || !comun.Pinned {
		t.Fatalf("compartido: %+v %v", comun, err)
	}

	if _, err := e.svc.CreateFilter(ctx, e.cp, bot, issues.NewFilter{Name: "x", Search: "is:open", Shared: true}); !errors.Is(err, issues.ErrFilterTriage) {
		t.Errorf("sin triaje crea uno compartido: %v", err)
	}
	if _, err := e.svc.CreateFilter(ctx, e.cp, anon, issues.NewFilter{Name: "x", Search: "is:open"}); err == nil {
		t.Error("sin cuenta se guarda un filtro")
	}

	// El de otra persona no existe: ni se ve, ni se cambia, ni se borra, ni se le enciende el aviso.
	list, err := e.svc.Filters(ctx, e.cp, bot)
	if err != nil || len(list) != 1 || list[0].ID != comun.ID {
		t.Fatalf("lo que ve otra persona: %+v %v", list, err)
	}
	if list, _ := e.svc.Filters(ctx, e.cp, anon); len(list) != 1 || list[0].ID != comun.ID {
		t.Errorf("lo que ve alguien sin cuenta: %+v", list)
	}
	nuevo := "otro nombre"
	if _, err := e.svc.UpdateFilter(ctx, e.cp, bot, mio.ID, issues.FilterChange{Name: &nuevo}); !errors.Is(err, issues.ErrFilter) {
		t.Errorf("cambia el de otra persona: %v", err)
	}
	if err := e.svc.DeleteFilter(ctx, e.cp, bot, authz.Actor{ID: bot.ID, Kind: "agent", Handle: bot.Name}, mio.ID); !errors.Is(err, issues.ErrFilter) {
		t.Errorf("borra el de otra persona: %v", err)
	}
	if err := e.svc.SetFilterAlert(ctx, e.cp, bot, mio.ID, true); !errors.Is(err, issues.ErrFilter) {
		t.Errorf("avisos del filtro de otra persona: %v", err)
	}
	// El compartido lo usa, pero no lo cambia sin triaje.
	if _, err := e.svc.UpdateFilter(ctx, e.cp, bot, comun.ID, issues.FilterChange{Name: &nuevo}); !errors.Is(err, issues.ErrFilterTriage) {
		t.Errorf("cambia el compartido sin triaje: %v", err)
	}
	if err := e.svc.DeleteFilter(ctx, e.cp, bot, authz.Actor{ID: bot.ID, Kind: "agent", Handle: bot.Name}, comun.ID); !errors.Is(err, issues.ErrFilterTriage) {
		t.Errorf("borra el compartido sin triaje: %v", err)
	}
	if err := e.svc.SetFilterAlert(ctx, e.cp, bot, comun.ID, true); err != nil {
		t.Fatalf("aviso de un compartido: %v", err)
	}
	if f, _ := e.svc.Filter(ctx, e.cp, bot, comun.ID); !f.Alert {
		t.Error("el aviso no quedó encendido")
	}
	if f, _ := e.svc.Filter(ctx, e.cp, ana, comun.ID); f.Alert {
		t.Error("el aviso de una persona aparece en otra")
	}

	// Nombres repetidos (sin mirar mayúsculas), vacíos y largos; búsqueda vacía.
	for name, in := range map[string]issues.NewFilter{
		"repetido":       {Name: "míos", Search: "is:open"},
		"sin nombre":     {Name: "  ", Search: "is:open"},
		"nombre largo":   {Name: strings.Repeat("a", issues.MaxFilterName+1), Search: "is:open"},
		"sin búsqueda":   {Name: "vacío", Search: "  "},
		"búsqueda larga": {Name: "larga", Search: strings.Repeat("a", issues.MaxFilterSearch+1)},
	} {
		if _, err := e.svc.CreateFilter(ctx, e.cp, ana, in); err == nil {
			t.Errorf("%s: se guardó", name)
		}
	}
	// El tope es por lista: el de los propios no gasta el de los compartidos.
	for i := 1; i < issues.MaxOwnFilters; i++ {
		if _, err := e.svc.CreateFilter(ctx, e.cp, ana, issues.NewFilter{Name: "f" + itoa(i), Search: "is:open"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.CreateFilter(ctx, e.cp, ana, issues.NewFilter{Name: "de más", Search: "is:open"}); !errors.Is(err, issues.ErrFilterLimit) {
		t.Errorf("tope de propios: %v", err)
	}
	if _, err := e.svc.CreateFilter(ctx, e.cp, ana, issues.NewFilter{Name: "otro común", Search: "is:closed", Shared: true}); err != nil {
		t.Errorf("tope de compartidos: %v", err)
	}
}

func TestFiltrosGuardanElMotivoDeCierre(t *testing.T) {
	q := issues.ParseQuery("is:closed motivo:no-se-hara")
	if again := issues.ParseQuery(q.String()); again.Reason != q.Reason || q.Reason == "" {
		t.Errorf("la forma canónica pierde el motivo: %q da %q", q.String(), again.Reason)
	}
}

func TestMatchingDelFiltro(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for _, title := range []string{"uno", "dos", "tres"} {
		if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	found, over, err := issues.Matching(ctx, e.q, e.ana.ID, e.cp, issues.ParseQuery("is:open"), 10)
	if err != nil || over || len(found) != 3 || found[0].Number != 1 || found[0].AuthorID == nil || *found[0].AuthorID != e.ana.ID {
		t.Fatalf("coincidencias: %+v %v %v", found, over, err)
	}
	if found, over, err = issues.Matching(ctx, e.q, e.ana.ID, e.cp, issues.ParseQuery("is:open"), 2); err != nil || !over || found != nil {
		t.Fatalf("pasado el tope: %+v %v %v", found, over, err)
	}
}
