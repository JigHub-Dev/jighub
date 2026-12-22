#!/usr/bin/env bash
# Copia las reglas de alerta de Prometheus al chart de Helm. La fuente de verdad es deploy/observabilidad/jighub.rules.yml;
# deploy/helm/jighub/files/jighub.rules.yml es una copia exacta que templates/prometheusrule.yaml carga con .Files.Get.
#   scripts/helm-sync-reglas.sh           copia la fuente al chart
#   scripts/helm-sync-reglas.sh --check   sale con 1 si la copia del chart no coincide con la fuente (para CI)
set -euo pipefail

raiz="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
origen="$raiz/deploy/observabilidad/jighub.rules.yml"
destino="$raiz/deploy/helm/jighub/files/jighub.rules.yml"

case "${1:-}" in
  "")
    mkdir -p "$(dirname "$destino")"
    cp "$origen" "$destino"
    echo "copiado: ${destino#"$raiz"/}"
    ;;
  --check)
    if ! cmp -s "$origen" "$destino"; then
      echo "deploy/helm/jighub/files/jighub.rules.yml no coincide con deploy/observabilidad/jighub.rules.yml: corre scripts/helm-sync-reglas.sh" >&2
      exit 1
    fi
    echo "reglas del chart al día"
    ;;
  *)
    echo "uso: $0 [--check]" >&2
    exit 2
    ;;
esac
