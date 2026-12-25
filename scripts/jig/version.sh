# Se carga con «.»: de scripts/jig/JIG_VERSION deja jig_ref (@N, o v<C>@<K> si es de un tronco de versión de jig) y version
# (nombre de carpeta, sin «@»: N o C-rK).
jig_ref=$(tr -d '[:space:]' <"$(dirname "${BASH_SOURCE[0]}")/JIG_VERSION")
if [[ $jig_ref =~ ^v([0-9]+)@([0-9]+)$ ]]; then
  version=${BASH_REMATCH[1]}-r${BASH_REMATCH[2]}
else
  version=${jig_ref#@} jig_ref=@${jig_ref#@}
fi
