package md

import (
	"context"
	"testing"
)

func TestTaskListAndLink(t *testing.T) {
	ctx := context.Background()
	src := "- [ ] Arreglar **login** <!-- oculto -->![foto](a.png)\u202e\n  segunda línea\n- [x] hecho\n- [ ] #12 ya enlazada\n- [ ] \n\n`- [ ] no`"
	got, err := TaskList(ctx, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 3 || got[0] != (Task{Title: "Arreglar login"}) || !got[1].Checked || got[2].Item != 12 {
		t.Fatalf("TaskList = %+v", got)
	}
	out, err := LinkTask(ctx, "- [ ] uno\n- [ ] dos", 2, 7)
	if err != nil || out != "- [ ] uno\n- [ ] #7 dos" {
		t.Fatalf("LinkTask = %q, %v", out, err)
	}
	if _, err := LinkTask(ctx, "- [x] uno", 1, 7); err != ErrNoTask {
		t.Fatalf("una casilla marcada no se enlaza: %v", err)
	}
}

func TestRenderLinkedTask(t *testing.T) {
	src := "- [ ] #12 cerrado\n- [x] #13 abierto\n- [ ] suelta"
	o := taskOpts
	form := *o.Tasks
	form.Convert = "/e/p/issues/1/casilla"
	o.Tasks = &form
	o.Subs = []SubTask{{N: 12, Closed: true}, {N: 13}}
	out := richOf(t, src, o)
	checkHas(t, out,
		[]string{`aria-label="Sub-issue #12 cerrado"`, `aria-label="Sub-issue #13 abierto"`, `name="n" value="3" role="checkbox"`,
			`formaction="/e/p/issues/1/casilla" name="n" value="3" aria-label="Convertir en sub-issue: suelta"`},
		[]string{`name="n" value="1"`, `name="n" value="2"`})
	// Sin permiso para editar, la enlazada se ve igual y no hay botones.
	checkHas(t, richOf(t, src, RichOptions{Subs: o.Subs}), []string{`aria-label="Sub-issue #12 cerrado"`}, []string{"<button", "<form"})
}
