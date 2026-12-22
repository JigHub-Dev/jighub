# Copia de github.com/russellhaering/gosaml2 v0.12.0 (Apache-2.0, ver LICENSE)

Solo las fuentes, sin pruebas, como paquetes del módulo `jighub` (`jighub/third_party/gosaml2`): sin `go.mod` propio ni
`replace`.

Un parche, en `types/encrypted_key.go` (marcado «jighub»): el descifrado de la clave de una aserción cifrada entiende los
identificadores de SHA-256 y SHA-512 de XML Encryption (`xmlenc#sha256`, los que manda Keycloak) y usa en MGF1 el hash que
dice el método (`rsa-oaep-mgf1p`: SHA-1; `rsa-oaep`: su elemento `MGF`). Sin él jighub no abre ninguna aserción cifrada de
Keycloak. La rama principal de la biblioteca sigue igual (mirada el 2026-12-21).

Al subir de versión: copiar las fuentes nuevas, cambiar las importaciones a `jighub/third_party/gosaml2`, volver a aplicar el parche (o quitar la copia si ya lo traen) y correr
`internal/sso`.
