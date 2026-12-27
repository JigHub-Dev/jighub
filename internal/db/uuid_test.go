package db

import (
	"bytes"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Los uuid van y vienen en binario, sin el rodeo por texto: si vuelve, mandar una lista asigna memoria por cada elemento.
func TestUUIDDirecto(t *testing.T) {
	m := pgtype.NewMap()
	registrarUUID(m)
	a, b := uuid.New(), uuid.New()

	var buf []byte
	mandar := func(oid uint32, v any) []byte {
		t.Helper()
		out, err := m.Encode(oid, pgtype.BinaryFormatCode, v, buf[:0])
		if err != nil {
			t.Fatalf("%T: %v", v, err)
		}
		return out
	}
	for _, v := range []any{a, &a, pgtype.UUID{Bytes: a, Valid: true}} {
		if got := mandar(pgtype.UUIDOID, v); !bytes.Equal(got, a[:]) {
			t.Errorf("%T: %x", v, got)
		}
	}
	if got := mandar(pgtype.UUIDOID, (*uuid.UUID)(nil)); got != nil {
		t.Errorf("un puntero nulo es NULL, salió %x", got)
	}

	var leida []uuid.UUID
	wire := mandar(pgtype.UUIDArrayOID, []uuid.UUID{a, b})
	if err := m.Scan(pgtype.UUIDArrayOID, pgtype.BinaryFormatCode, wire, &leida); err != nil || len(leida) != 2 || leida[0] != a || leida[1] != b {
		t.Fatalf("la lista: %v %v", leida, err)
	}

	uno := b
	if err := m.Scan(pgtype.UUIDOID, pgtype.BinaryFormatCode, a[:], &uno); err != nil || uno != a {
		t.Fatalf("leer uno: %v %v", uno, err)
	}
	if err := m.Scan(pgtype.UUIDOID, pgtype.BinaryFormatCode, nil, &uno); err != nil || uno != a {
		t.Errorf("un NULL deja el valor como estaba: %v %v", uno, err)
	}
	opcional := &uno
	if err := m.Scan(pgtype.UUIDOID, pgtype.BinaryFormatCode, nil, &opcional); err != nil || opcional != nil {
		t.Errorf("un NULL deja nulo el puntero: %v %v", opcional, err)
	}
	if err := m.Scan(pgtype.UUIDOID, pgtype.BinaryFormatCode, b[:], &opcional); err != nil || opcional == nil || *opcional != b {
		t.Errorf("leer en un puntero: %v %v", opcional, err)
	}

	lista := make([]uuid.UUID, 200)
	buf = make([]byte, 0, 8<<10)
	// Una por elemento es de pgx, al sacarlo de la lista; con el rodeo por texto son varias veces eso.
	if n := testing.AllocsPerRun(20, func() { mandar(pgtype.UUIDArrayOID, lista) }); n > 250 {
		t.Errorf("mandar 200 uuid asigna %.0f veces", n)
	}
}
