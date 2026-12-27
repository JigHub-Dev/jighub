package db

// Qué decir a quien instala cuando no se puede conectar: qué ajuste mirar, qué se espera y el paso siguiente.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

const formaDeLaDireccion = "postgres://usuario:contraseña@host:5432/base?sslmode=…" // idioma: no

// direccionMala no lleva el error de pgx: al leer mal una dirección puede repetir un trozo de la contraseña. Sí el del
// archivo de certificado que la dirección nombra y no se puede leer.
func direccionMala(err error) error {
	var archivo *fs.PathError
	if errors.As(err, &archivo) {
		return fmt.Errorf("JIGHUB_DATABASE_URL nombra un archivo que no se puede leer (sslrootcert, sslcert o sslkey): "+ // idioma: no
			"pon la ruta de un archivo que jighub pueda leer: %w", archivo) // idioma: no
	}
	return errors.New("JIGHUB_DATABASE_URL no es una dirección de PostgreSQL válida: se espera " + formaDeLaDireccion + //
		". Si la contraseña lleva @ : / ? # o %, escríbelos codificados (%40 %3A %2F %3F %23 %25)") // idioma: no
}

// noResponde antepone al fallo de conexión la causa probable. El error de pgx va detrás: nombra usuario, base y host, nunca la
// contraseña.
func noResponde(err error) error {
	pista := pistaDeConexion(err)
	if strings.TrimSpace(os.Getenv("JIGHUB_DATABASE_URL")) == "" {
		pista = "JIGHUB_DATABASE_URL no está puesta (o su nombre está mal escrito) y se usa la base de desarrollo de este equipo: " + // idioma: no
			"ponla como " + formaDeLaDireccion + ". Si querías la de desarrollo: " + pista // idioma: no
	}
	return fmt.Errorf("la base de datos no responde: %s. Detalle: %w", pista, err) // idioma: no
}

func pistaDeConexion(err error) string {
	var pg *pgconn.PgError
	var dns *net.DNSError
	var red net.Error
	var certificado *tls.CertificateVerificationError
	var autoridad x509.UnknownAuthorityError
	var nombre x509.HostnameError
	switch {
	case errors.As(err, &pg):
		switch pg.Code {
		case "28P01", "28000":
			return "PostgreSQL rechaza la entrada: revisa el usuario y la contraseña de JIGHUB_DATABASE_URL, y que pg_hba.conf admita a ese usuario desde este equipo" // idioma: no
		case "3D000":
			return "la base que nombra JIGHUB_DATABASE_URL no existe: créala (createdb -O <usuario> <base>) o corrige el nombre" // idioma: no
		case "42501":
			return "el usuario de JIGHUB_DATABASE_URL no puede conectarse a esa base: dale permiso (GRANT CONNECT ON DATABASE <base> TO <usuario>)" // idioma: no
		case "57P03":
			return "PostgreSQL está arrancando, parando o recuperándose: espera un momento y repite" // idioma: no
		}
	case errors.As(err, &certificado), errors.As(err, &autoridad), errors.As(err, &nombre):
		return "no se admite el certificado de PostgreSQL: revisa sslmode y sslrootcert en JIGHUB_DATABASE_URL" // idioma: no
	case errors.As(err, &dns):
		return "no se encuentra el host de JIGHUB_DATABASE_URL: corrige su nombre; con Docker Compose es el del servicio (db) y esto suele ser que ese contenedor está parado (docker compose up -d)" // idioma: no
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENOENT):
		return "no hay nada escuchando donde dice JIGHUB_DATABASE_URL: arranca PostgreSQL o corrige el host y el puerto" // idioma: no
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &red) && red.Timeout():
		return "no contesta a tiempo: mira la red y el cortafuegos entre jighub y el host de JIGHUB_DATABASE_URL" // idioma: no
	}
	return "mira que PostgreSQL esté en marcha y que JIGHUB_DATABASE_URL (" + formaDeLaDireccion + ") apunte a él" // idioma: no
}
