package tope

import (
	"context"
	"time"
)

// Las lecturas caras sin sesión (un archivo, un diff, la autoría, la historia) van de pocas en pocas por dirección; las demás
// hacen cola, así que leer con normalidad no se nota. Sin ese turno, una sola dirección llena la parte de Heavy y las lecturas de
// jig que comparten todos los visitantes. No hay tope común: el total ya lo acotan Heavy y jig, y uno común dejaría que unas
// pocas direcciones se lo quedaran.
const (
	VisitorReadsPerOrigin = 6
	visitorReadWait       = 15 * time.Second
)

var visitorReads = New(1<<20, VisitorReadsPerOrigin, visitorReadWait)

// VisitorRead toma el turno de una lectura cara. Quien tiene cuenta (y el propio servidor) no espera ni cuenta. Se pide antes de
// apartar memoria, para no esperar con ella apartada, y no se pide otro teniendo uno. release se llama siempre que ok. ok es
// false si el contexto terminó o no se liberó ningún turno a tiempo.
func VisitorRead(ctx context.Context) (release func(), ok bool) {
	if _, _, anon := Who(ctx); !anon {
		return func() {}, true
	}
	return visitorReads.Acquire(ctx)
}
