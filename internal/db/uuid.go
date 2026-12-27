package db

// pgx no conoce google/uuid: al mandarlo lo convertía a texto, fallaba como binario, lo volvía a leer y reintentaba (con un error
// armado y tirado por el camino), y al leerlo armaba el texto para que uuid lo analizara. Pasaba con cada id de cada consulta y
// con cada elemento de cada ANY($1::uuid[]). Con este códec los 16 bytes van y vienen tal cual.

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// UUIDDirecto hace que las conexiones de cfg pasen los uuid en binario. Respeta el AfterConnect que ya hubiera.
func UUIDDirecto(cfg *pgxpool.Config) {
	antes := cfg.AfterConnect
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		registrarUUID(c.TypeMap())
		if antes != nil {
			return antes(ctx, c)
		}
		return nil
	}
}

func registrarUUID(m *pgtype.Map) {
	u := &pgtype.Type{Name: "uuid", OID: pgtype.UUIDOID, Codec: uuidCodec{}}
	m.RegisterType(u)
	// El de las listas guarda el tipo de sus elementos: hay que registrarlo otra vez para que use este.
	m.RegisterType(&pgtype.Type{Name: "_uuid", OID: pgtype.UUIDArrayOID, Codec: &pgtype.ArrayCodec{ElementType: u}})
}

// uuidCodec es el de pgx más uuid.UUID en binario. Lo demás (texto, pgtype.UUID, nil) sigue como estaba; los punteros los
// resuelve pgx y acaban aquí.
type uuidCodec struct{ pgtype.UUIDCodec }

func (c uuidCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	if _, ok := value.(uuid.UUID); ok && format == pgtype.BinaryFormatCode {
		return mandaUUID{}
	}
	return c.UUIDCodec.PlanEncode(m, oid, format, value)
}

func (c uuidCodec) PlanScan(m *pgtype.Map, oid uint32, format int16, target any) pgtype.ScanPlan {
	if _, ok := target.(*uuid.UUID); ok && format == pgtype.BinaryFormatCode {
		return leeUUID{}
	}
	return c.UUIDCodec.PlanScan(m, oid, format, target)
}

type mandaUUID struct{}

func (mandaUUID) Encode(value any, buf []byte) ([]byte, error) {
	u := value.(uuid.UUID)
	return append(buf, u[:]...), nil
}

type leeUUID struct{}

// Scan deja el valor como está ante un NULL, que es lo que hacía uuid.UUID.Scan.
func (leeUUID) Scan(src []byte, target any) error {
	if src == nil {
		return nil
	}
	u, err := uuid.FromBytes(src)
	if err != nil {
		return err
	}
	*target.(*uuid.UUID) = u
	return nil
}
