package celdas

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func kinds(rows []Row) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Op+":"+strconv.Itoa(r.A)+"/"+strconv.Itoa(r.B))
	}
	return strings.Join(out, " ")
}

func TestTablaFilasYColumnas(t *testing.T) {
	a := "id,nombre,precio\n1,pan,10\n2,leche,20\n3,sal,5\n"
	b := "id,nombre,precio,stock\n1,pan,10,4\n2,leche,25,0\n4,té,7,1\n3,sal,5,9\n"
	r := Tables(context.Background(), []byte(a), []byte(b), 0, 0)
	if r.Why != "" {
		t.Fatal(r.Why)
	}
	if got := kinds(r.Table.Rows); got != ":1/1 mod:2/2 add:0/3 :3/4" {
		t.Errorf("filas: %s", got)
	}
	if r.Table.Added != 1 || r.Table.Changed != 1 || r.Table.Removed != 0 {
		t.Errorf("cuentas: %+v", r.Table)
	}
	if len(r.Table.Cols) != 4 || r.Table.Cols[3].Op != "add" {
		t.Errorf("columnas: %+v", r.Table.Cols)
	}
	if c := r.Table.Rows[1].Cells[2]; !c.C || c.O != "20" || c.T != "25" {
		t.Errorf("celda cambiada: %+v", c)
	}
}

func TestTablaColumnaRenombradaYFormato(t *testing.T) {
	r := Tables(context.Background(), []byte("a,b\n1,2\n"), []byte("a,c\n1,2\n"), 0, 0)
	if r.Table.Cols[1].Op != "ren" || r.Table.Cols[1].Old != "b" || r.Table.Changed != 0 {
		t.Errorf("renombrada: %+v", r.Table)
	}
	r = Tables(context.Background(), []byte("a,b\r\n1,2\r\n"), []byte("a,b\n\"1\",2\n"), 0, 0)
	if r.Table.Added+r.Table.Removed+r.Table.Changed != 0 || len(r.Notes) == 0 {
		t.Errorf("solo formato: %+v %v", r.Table, r.Notes)
	}
}

func TestTablaMovidas(t *testing.T) {
	a := "id,nombre,precio\n1,pan,10\n2,leche,20\n3,sal,5\n4,té,7\n"
	b := "id,precio,nombre\n4,7,té\n1,10,pan\n2,20,leche\n3,5,sal\n"
	r := Tables(context.Background(), []byte(a), []byte(b), 0, 0)
	if r.Why != "" {
		t.Fatal(r.Why)
	}
	if r.Table.Moved != 1 || r.Table.Added+r.Table.Removed+r.Table.Changed != 0 {
		t.Errorf("cuentas: %+v", r.Table)
	}
	if got := kinds(r.Table.Rows); !strings.HasPrefix(got, "mov:4/1 :1/2") {
		t.Errorf("filas: %s", got)
	}
	moved := 0
	for _, c := range r.Table.Cols {
		if c.Op == "mov" && c.From > 0 {
			moved++
		}
		if c.Op == "add" || c.Op == "del" || c.Op == "ren" {
			t.Errorf("columna: %+v", c)
		}
	}
	if moved != 1 {
		t.Errorf("columnas movidas: %+v", r.Table.Cols)
	}
}

func TestFilasMovidasTope(t *testing.T) {
	all := func(int) bool { return true }
	if _, ok := movedRows([]int32{1, 2}, []int32{2, 1}, []int{-1, -1}, all, 1); ok {
		t.Error("pasado el tope no se buscan")
	}
	from, ok := movedRows([]int32{7, 7}, []int32{7, 7, 7}, []int{-1, -1, -1}, all, 10)
	if !ok || len(from) != 2 || from[0] != 0 || from[1] != 1 {
		t.Errorf("repetidas, en orden y una vez cada una: %v", from)
	}
}

func TestTablaTopesDichos(t *testing.T) {
	var a, b strings.Builder
	a.WriteString("id,v\n")
	b.WriteString("id,v\n")
	for i := range 3000 {
		a.WriteString(strconv.Itoa(i) + ",x\n")
		b.WriteString(strconv.Itoa(i) + ",y\n")
	}
	r := Tables(context.Background(), []byte(a.String()), []byte(b.String()), 0, 0)
	if len(r.Table.Rows) > maxRowsShown+1 || r.Table.Changed != 3000 {
		t.Errorf("%d filas mandadas, %d cambiadas", len(r.Table.Rows), r.Table.Changed)
	}
	if !strings.Contains(strings.Join(r.Notes, " "), "de 3000 filas con cambios") {
		t.Errorf("lo recortado no se dice: %v", r.Notes)
	}
	// Una diferencia más allá del recorte de la celda sigue a la vista.
	long := strings.Repeat("a", 900)
	r = Tables(context.Background(), []byte("v\n"+long+"x\n"), []byte("v\n"+long+"y\n"), ',', ',')
	if c := r.Table.Rows[0].Cells[0]; !strings.HasSuffix(c.T, "y") || !strings.HasSuffix(c.O, "x") {
		t.Errorf("recorte: %q %q", c.O, c.T)
	}
	if r := Tables(context.Background(), []byte("a\x00b"), []byte("a\n"), 0, 0); r.Why == "" {
		t.Error("un binario no se compara")
	}
}

func nb(t *testing.T, cells ...map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"nbformat": 4, "nbformat_minor": 5, "metadata": map[string]any{}, "cells": cells})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func code(src string, exec int, outputs ...map[string]any) map[string]any {
	return map[string]any{"cell_type": "code", "source": src, "execution_count": exec, "outputs": outputs}
}

func stream(text string) map[string]any {
	return map[string]any{"output_type": "stream", "name": "stdout", "text": text}
}

func TestCuadernoCeldasYSalidas(t *testing.T) {
	md := map[string]any{"cell_type": "markdown", "source": "# Título"}
	a := nb(t, md, code("x = 1\nprint(x)", 1, stream("1\n")), code("print('a')", 2, stream("a\n")))
	b := nb(t, md, code("x = 2\nprint(x)", 7, stream("2\n")), code("print('a')", 8, stream("a\n")), code("y = 3", 9))
	r := Notebooks(context.Background(), a, b)
	if r.Why != "" {
		t.Fatal(r.Why)
	}
	n := r.Notebook
	if n.Changed != 1 || n.Added != 1 || n.Removed != 0 {
		t.Fatalf("cuentas: %+v", n)
	}
	// La primera y la tercera no cambiaron: el número de ejecución no cuenta.
	if len(n.Cells) != 4 || n.Cells[0].Op != "gap" || n.Cells[1].Op != "mod" || n.Cells[2].Op != "gap" || n.Cells[3].Op != "add" {
		t.Fatalf("celdas: %+v", n.Cells)
	}
	m := n.Cells[1]
	if !m.Outputs || len(m.Before) != 1 || m.Before[0].Text != "1\n" || m.After[0].Text != "2\n" {
		t.Errorf("salidas: %+v", m)
	}
	var ops string
	for _, l := range m.Lines {
		ops += "[" + l.Op + l.T + "]"
	}
	if ops != "[delx = 1][addx = 2][print(x)]" {
		t.Errorf("líneas: %s", ops)
	}
}

func TestCuadernoSalidasSeguras(t *testing.T) {
	// Un PNG que dice medir 100 000 × 100 000 no se manda; el HTML no se compara y se dice.
	huge := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x01\x86\xa0\x00\x01\x86\xa0\x08\x06\x00\x00\x00"), 0, 0, 0, 0)
	img := map[string]any{"output_type": "display_data", "data": map[string]any{"image/png": base64.StdEncoding.EncodeToString(huge)}}
	html := map[string]any{"output_type": "display_data", "data": map[string]any{"text/html": "<script>alert(1)</script>"}}
	r := Notebooks(context.Background(), nb(t, code("a", 1)), nb(t, code("a", 1, img, html)))
	out, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out); strings.Contains(s, "data:image") || strings.Contains(s, "alert(1)") {
		t.Errorf("se mandó contenido que no debía: %s", s)
	}
	if !strings.Contains(strings.Join(r.Notes, " "), "no se comparan") {
		t.Errorf("notas: %v", r.Notes)
	}
	if r := Notebooks(context.Background(), nil, []byte("{no")); r.Why == "" {
		t.Error("un JSON roto no se compara")
	}
}

func TestCuadernoDemasiadasCeldas(t *testing.T) {
	var cells []map[string]any
	for i := range 401 {
		cells = append(cells, code("x"+strconv.Itoa(i), i))
	}
	if r := Notebooks(context.Background(), nil, nb(t, cells...)); !strings.Contains(r.Why, "celdas") {
		t.Errorf("%q", r.Why)
	}
}
