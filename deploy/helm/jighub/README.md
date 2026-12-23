# Chart de jighub

**Estado: validado, sin instalar.** `helm lint --strict` y `helm template` pasan con los valores por omisión y con todo activado, los manifiestos
validan contra los esquemas de Kubernetes 1.31 (`kubeconform`) y el PrometheusRule con `promtool` (helm 4.3, 2026-12-21). No se ha instalado en
ningún clúster: el camino probado de punta a punta es `docker-compose.yml` (ver `docs/DESPLIEGUE.md`).

## Qué crea

| Recurso | Cuándo | Plantilla |
|---|---|---|
| StatefulSet (1 réplica, jighub y jigd en el mismo pod), Service, Ingress | siempre (Ingress con `ingress.enabled`) | `templates/jighub.yaml` |
| CronJob de respaldos, PVC `<release>-backups` y `<release>-backup-status` | `backup.enabled` | `templates/backup.yaml` |
| NetworkPolicy del pod y del respaldo | `networkPolicy.enabled` | `templates/networkpolicy.yaml` |
| PodDisruptionBudget | `podDisruptionBudget.enabled` | `templates/poddisruptionbudget.yaml` |
| ServiceMonitor (Prometheus Operator) | `serviceMonitor.enabled` | `templates/servicemonitor.yaml` |
| PrometheusRule (las alertas de `deploy/observabilidad/jighub.rules.yml`) | `prometheusRule.enabled` | `templates/prometheusrule.yaml` |
| Pod de `helm test` (`jighub healthcheck` contra el Service) | `helm test` | `templates/tests/healthcheck.yaml` |
| Instrucciones tras instalar | siempre | `templates/NOTES.txt` |

`values.schema.json` valida lo principal (`baseUrl` como URL, `signup` en `invite|open|closed`, `dbMaxConns` entero ≥ 1, tamaños de volumen como texto, tipos de `backup`, `networkPolicy`, `serviceMonitor` y `prometheusRule`); no es estricto con propiedades adicionales. `helm lint` y `helm install` lo aplican.

Decisiones:

- jighub y jigd van en el **mismo pod**: jigd baja las claves públicas de jighub por `127.0.0.1:8080` (`JIGD_JWKS_FETCH`) y jighub habla con jigd por
  `127.0.0.1:7080`. jigd escribe en disco y es de una réplica, de ahí el StatefulSet de 1.
- PostgreSQL es **externo** (gestionado, o un chart aparte): su URL va en el Secret `JIGHUB_DATABASE_URL`. No hay S3 en el chart (jighub aún no guarda archivos de usuarios allí).
- Seguridad: pod con `seccompProfile: RuntimeDefault` y `fsGroup: 10001`; jighub con raíz de solo lectura, sin root ni escalada; jigd sin escalada ni capacidades
  (su raíz sigue escribible: no se ha comprobado que arranque con raíz de solo lectura). Sondas de jighub: `/listo` y `/salud`. Los valores por omisión de
  NetworkPolicy y PodDisruptionBudget son «apagado», explicado en `values.yaml`.

## Instalar

```sh
kubectl create secret generic jighub-secrets \
  --from-literal=JIGHUB_SECRET_KEY="$(openssl rand -base64 32)" \
  --from-literal=JIGHUB_DATABASE_URL='postgres://jighub:…@postgres:5432/jighub?sslmode=require' \
  --from-literal=JIGHUB_METRICS_TOKEN="$(openssl rand -hex 24)"
helm lint deploy/helm/jighub
helm template jighub deploy/helm/jighub --set image.tag=0.1.0   # revisar
helm install jighub deploy/helm/jighub --set image.tag=0.1.0
```

OAuth y SMTP (`JIGHUB_GITHUB_*`, `JIGHUB_GOOGLE_*`, `JIGHUB_SMTP_*`) son claves opcionales del mismo Secret.

## Importar proyectos desde git

`import.*` fija `JIGHUB_IMPORT_MAX_MB`, `JIGHUB_IMPORT_ALLOW_PRIVATE` y `JIGHUB_IMPORT_ALLOW_HTTP`. El directorio de trabajo `/importaciones` es un `emptyDir`
compartido por jighub y jigd (jigd lee lo que jighub clona), con tope `import.sizeLimit` (4Gi): cuenta como almacenamiento efímero del nodo, y si se pasa el
pod se desaloja. Un repositorio de 1 GB necesita sitio para el clon y para armar el proyecto. Para repositorios de la red interna (`allowPrivate: true`),
revisa también `networkPolicy.extraEgress`: la política solo deja salir a HTTPS, DNS y PostgreSQL.

## Respaldos

```sh
helm upgrade --install jighub deploy/helm/jighub \
  --set backup.enabled=true --set backup.database.host=postgres.ejemplo.svc \
  --set backup.database.passwordSecret.name=jighub-db-password        # clave PGPASSWORD (por omisión)
```

Cada noche (`backup.schedule`, 03:17 UTC) el CronJob corre `backup.sh once` de la imagen `jighub-backup` (la de `deploy/backup/`): `pg_dump` de la base,
`jig backup` del hogar de jigd (consistente sin pararlo), tar de los datos de jighub, `MANIFEST.sha256`, poda a `backup.keep` y, si el Secret
`backup.extraSecret` trae `OFFSITE_*`, copia a un S3 externo. Escribe `last_attempt` y `last_success` en el PVC `<release>-backup-status`, que jighub monta de solo
lectura y expone como `jighub_backup_last_success_timestamp_seconds` (las alertas `RespaldoViejo` de `deploy/observabilidad/` funcionan igual que con compose).
El PVC de respaldos y el de estado llevan `helm.sh/resource-policy: keep`: `helm uninstall` no los borra.

**Limitación (ReadWriteOnce).** Los PVC de jigd y de jighub los crea el StatefulSet con `ReadWriteOnce`, que solo se monta en un nodo. El pod del respaldo lleva
`podAffinity` obligatoria hacia el pod de jighub (`backup.sameNode: true`): cae en su mismo nodo y puede montarlos a la vez. Consecuencias: si jighub no corre, el
respaldo queda `Pending`; y no vale con almacenamiento `ReadWriteOncePod`. Alternativas: almacenamiento RWX (`backup.sameNode: false`), o respaldar desde
instantáneas de volumen (VolumeSnapshot) sin tocar los PVC vivos, que este chart no hace.

Con Docker y las mismas restricciones del CronJob (raíz de solo lectura, uid 10001, hogar de jigd de solo lectura) el respaldo termina bien; en un
clúster no se ha probado. La base se describe con `backup.database.*` y no con la URL de
`JIGHUB_DATABASE_URL` porque esa URL puede llevar parámetros del pool (`pool_max_conns`) que libpq no acepta.
**Restaurar** es igual que en compose pero a mano: monta el PVC de respaldos en un pod con la imagen `jighub-backup` y ejecuta `restore.sh /backups/jighub-<UTC>` con los PVC
de jigd y jighub en escritura (jighub y jigd parados: `kubectl scale statefulset jighub --replicas=0`). Córrelo con terminal (`kubectl exec -it`):
antes de tocar nada dice qué se pierde y desde qué hora, y pide escribir `perder desde AAAA-MM-DD HH:MM`; sin respuesta, no cambia nada.
También enseña los proyectos borrados que quedarían cerrados; `--salvar <identificador> --por <tu usuario>` recupera uno.
Ver `docs/DESPLIEGUE.md`, sección 4.

## NetworkPolicy

Con `networkPolicy.enabled=true` (hace falta un CNI que la aplique, como Calico o Cilium):

- **Ingress** al pod de jighub: solo desde el espacio de nombres `networkPolicy.ingressControllerNamespace` (por omisión `ingress-nginx`; ajústalo, y con
  `ingressControllerPodSelector` acótalo al pod del controlador), a los puertos 8080 y 7080. Con `monitoringNamespace` ese espacio puede raspar `:8080`.
- **Egress** del pod: DNS (`dnsNamespace`, por omisión `kube-system`), PostgreSQL (`databasePort`, hacia `databaseCidrs` si los das) y TCP 443. Para SMTP u otros:
  `extraEgressPorts: [587]` o reglas completas en `extraEgress`.
- El pod del respaldo no admite ingress y sale a DNS, PostgreSQL y 443.

## ServiceMonitor

`serviceMonitor.enabled=true` crea el ServiceMonitor (necesita el CRD de Prometheus Operator) con `Authorization: Bearer` desde `JIGHUB_METRICS_TOKEN` de
`existingSecret` (en el mismo espacio de nombres). Si tu Prometheus selecciona por etiqueta: `serviceMonitor.labels.release=kube-prometheus-stack`. El ServiceMonitor
fija `job="jighub"` con un relabeling, que es el job que filtran las reglas de alerta, se llame como se llame el release.

## PrometheusRule

`prometheusRule.enabled=true` crea un PrometheusRule (CRD de Prometheus Operator) con **las mismas** alertas de `deploy/observabilidad/jighub.rules.yml`. Una sola fuente
de verdad: el chart no las repite, las carga de `files/jighub.rules.yml` con `.Files.Get` y las incluye sin pasarlas por `tpl`, de modo que las llaves de las anotaciones
(`{{ $labels.instance }}`) llegan intactas a Prometheus. Esa copia la genera `scripts/helm-sync-reglas.sh` (desde la raíz del repositorio) y CI corre `scripts/helm-sync-reglas.sh --check`:
si cambias las reglas, corre el script y entra los dos archivos juntos. Etiquetas para que tu Prometheus lo seleccione: `prometheusRule.labels.release=kube-prometheus-stack`;
`prometheusRule.namespace` lo pone en otro espacio de nombres. Activa también `serviceMonitor.enabled`, o las alertas no tendrán métricas.

## Probar

`helm test jighub` lanza un Pod con la imagen de jighub que corre `jighub healthcheck` con `JIGHUB_ADDR=<release>:80` (el Service). Ese comando hace `GET /salud` (el proceso
vive), no `/listo` (base y jigd): `/listo` se mira a mano, ver `NOTES.txt`. Con `networkPolicy.enabled=true` la prueba falla, porque el pod de prueba no está en el
espacio de nombres del controlador de ingress ni en `monitoringNamespace`; ponlo a prueba desde `monitoringNamespace` o apaga la política un momento.

## Qué falta

- Instalar en un clúster real (kind o k3d): `helm test`, un respaldo completo y una restauración.
- Respaldos por VolumeSnapshot (sin la restricción de nodo) y un Job de restauración.
- Que `helm test` pruebe también `/listo` (hoy `jighub healthcheck` solo consulta `/salud`).
