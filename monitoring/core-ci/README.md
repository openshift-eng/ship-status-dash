# SHIP Status monitoring in core-ci

The two applications serve Prometheus on a dedicated listener. The dashboard API and OAuth ingress do not serve these metrics. The application scrape reads only in-memory collectors, including `sql.DB.Stats()` and a bounded-age PostgreSQL snapshot; it never queries PostgreSQL. The independent database exporter, if needed, is not an application scrape target.

## Rollout

The workload manifests live in `openshift/release`, not in this repo. In `clusters/core-ci/ship-status-dash/dashboard/deployment.yaml` and `clusters/core-ci/ship-status-dash/component-monitor/deployment.yaml`, append `--metrics-listen-address=:9090` to the `dashboard` and `component-monitor` containers respectively. Add a named container port `ship-metrics` (`containerPort: 9090`, `protocol: TCP`) to those containers only. The dashboard init migration must run from the new image first; the existing migration adds the nullable `component_report_pings.persisted_at` column. Existing `time` values are report receipts, not evidence of full processing, so do not backfill `persisted_at` from `time`.

Render with `oc kustomize monitoring/core-ci`. Include the resulting resources in the `openshift/release` rollout. The `PodMonitor` lives in `ci` (selected by the core-ci custom Prometheus Agent) and discovers pods in `ship-status`. The Thanos Ruler rule ConfigMap and Grafana dashboard live in `ci-monitoring`. Do not add port 9090 to the dashboard Service, ingress, or OAuth proxy. If the namespace has default-deny policies, allow the monitoring pods to reach the named port without opening it on an existing ingress path. For another monitor deployment in core-ci, use the same `app: component-monitor` pod label and port setup.

In Thanos, check `up{clusterName="core-ci",job=~"ship-status-(dashboard|component-monitor)"}` against the live pods. There must be one target per pod, not a target for the load-balanced Service. Confirm neither dashboard ingress returns Prometheus data at `/metrics`. Compare a known persistent report with the deduplicated freshness series before and after a replica restart. Allow 30 seconds for a refresh and up to a scrape and rule evaluation for propagation. Check that the Grafana instance uses the `thanos-query` Prometheus datasource. Leave production alert routing at warning until the signals have a baseline; deploy alerting after both jobs are scraping.

## Application metrics

Histogram names below refer to the base metric; Prometheus also exposes `_bucket` (`le`), `_count` and `_sum`. The scraper adds target labels such as `clusterName`, `job`, `pod` and `instance`; these are not application labels.

| Metric | Unit / type | Application labels |
| --- | --- | --- |
| `ship_monitor_cycles_total`, `ship_monitor_cycle_duration_seconds` | cycles / counter; seconds / histogram | `outcome`: `no_due_probes`, `no_statuses`, `suppressed`, `delivered`, `delivery_failed`, `canceled` |
| `ship_monitor_cycle_interval_seconds`, `ship_monitor_last_cycle_completed_timestamp_seconds` | seconds / gauges | none; timestamp is Unix time (zero until a cycle finishes) |
| `ship_monitor_collection_timeouts_total` | deadlines / counter | none; a partial report can still be delivered |
| `ship_monitor_probes_total`, `ship_monitor_probe_duration_seconds` | probes / counter; seconds / histogram | `probe_type`: `http`, `prometheus`, `junit`, `systemd`, `jira`, `unknown`; `outcome`: `healthy`, `unhealthy`, `execution_error`, `timeout`, `canceled` |
| `ship_monitor_report_posts_total`, `ship_monitor_report_post_duration_seconds` | POSTs / counter; seconds / histogram | `outcome`: `accepted` (HTTP 200 only), `http_rejected` (other HTTP status), `transport_error` (including client deadline). Cycles without a POST do not increment these metrics. |
| `ship_dashboard_http_requests_total`, `ship_dashboard_http_request_duration_seconds` | requests / counter; seconds / histogram | `route`: static `/api/…` template or `unmatched` (including preflight without routing); `method`: `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`, `OPTIONS`, `other`; `status_class`: `1xx` through `5xx` or `other` |
| `ship_dashboard_report_entries_total` | entries / counter | `outcome`: `persisted`, `skipped`, `failed`; validates the batch first, and counts entries never reached after an early exit as skipped |
| `ship_dashboard_report_last_persisted_timestamp_seconds`, `ship_dashboard_report_expected_interval_seconds` | Unix seconds and duration seconds / gauges | `component`, `sub_component`: configured monitored slugs with positive `monitoring.frequency`, not report payload labels |
| `ship_dashboard_report_cache_available` | 0 or 1 / gauge | none |
| `ship_dashboard_db_pool_{open,in_use,idle,max_open}_connections` | connections / gauges | none; `max_open_connections=0` is unlimited |
| `ship_dashboard_db_pool_wait_total`, `ship_dashboard_db_pool_wait_seconds_total` | waits and cumulative seconds / counters | none; reset when a dashboard process restarts |
| `ship_dashboard_db_operation_duration_seconds` | seconds / histogram | `operation`: `report_ping_write`, `report_mark_write`, `report_cache_read`, `outage_read`, `history_read` (window reads), `slo_read` (workspace list); `outcome`: `success`, `error`, `not_found`. Includes connection acquisition and repository preloads. |

No raw URLs, SQL, secret values, error strings, incident IDs, or payload identifiers are metric labels. Go/process metrics are reused, as are kube-state-metrics and container resource metrics where scraped. No SLO payloads, outage rollups, or query telemetry are exported.

Freshness measures **full entry persistence**, not just HTTP delivery or the receipt timestamp used by the absent-report checker. The marker is written only after required outage work succeeds, including paths that log a failed write but still return HTTP 200. A failed marker is an ingestion failure too. The prior marker is retained on any failure and never moves backwards. Each replica reads the durable row outside the scrape every 30 seconds, with a 5-second timeout. An error invalidates that replica's cache; a snapshot over 90 seconds old is also unusable. A usable cache emits a zero timestamp for a configured sub-component with no marker. An unusable cache emits no timestamps, not zeros.

The recording rules keep one series per `clusterName`, `component`, `sub_component` using the maximum timestamp from scraped replicas. `ship:report_freshness:state` encodes `0` fresh, `1` stale (more than five configured intervals), `2` never reported, and `3` cache unavailable. During staggered config updates the maximum reported cadence is used. If no dashboard is scrapeable, freshness is unknown and the dashboard uses scrape availability rather than inventing per-component data.

## PostgreSQL server signals

Do not infer server saturation from pool waits, and do not put provider credentials or exporter credentials on application pods. The public workload manifests do not identify the database provider or existing telemetry bridge. Confirm both with the database owner. Bring in the existing provider's series first and normalize them to one series per bounded `clusterName` and `db_instance` (and `direction` as noted). Do not sum dashboard replica pools to approximate server connections. These are the Grafana inputs:

| Normalized metric | Unit | Provider-first source and coverage gap |
| --- | --- | --- |
| `ship_postgres_server_connections` | count | Provider connection gauge (for example, RDS `DatabaseConnections`); the optional SQL collector counts PostgreSQL backends and can differ from provider definitions. |
| `ship_postgres_server_max_connections` | count | Provider configured maximum if published, else `current_setting('max_connections')`. The exported limit includes reserved slots, so effective app capacity can be lower. |
| `ship_postgres_server_lock_waits` | count | Provider instantaneous **waiting lock** gauge if available, else count ungranted rows from `pg_locks`. Wait time or DB load are not equivalent, and sampling can miss short waits. |
| `ship_postgres_server_deadlocks_total` | cumulative count | Provider PostgreSQL cumulative deadlocks if available, else `pg_stat_database.deadlocks` for the configured database. Provider interval sums cannot be treated as this counter. |
| `ship_postgres_server_cpu_ratio` | ratio 0-1 | Provider instance CPU (for example, RDS `CPUUtilization` percent divided by 100). No portable SQL source. |
| `ship_postgres_server_disk_io_latency_seconds` | seconds | Provider mean read/write disk latency (for example, RDS `ReadLatency` and `WriteLatency` in seconds); add `direction=read` or `write`. For self-managed PostgreSQL use host volume I/O time per completed operation. No portable SQL equivalent for volume latency. |
| `ship_postgres_server_storage_free_bytes` | bytes | Provider free storage (for example, RDS `FreeStorageSpace`); if only allocated/used are defined, subtract used bytes from the same volume's capacity. Self-managed servers can use filesystem available bytes on the DB volume. PostgreSQL relation sizes are not free storage. |

Provider examples use the [Amazon RDS metric definitions](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/rds-metrics.html); they do not imply core-ci uses RDS. For collection semantics see the [PostgreSQL statistics views](https://www.postgresql.org/docs/current/monitoring-stats.html), [lock view](https://www.postgresql.org/docs/current/view-pg-locks.html), and [SQL exporter configuration](https://github.com/burningalchemist/sql_exporter/blob/master/documentation/sql_exporter.yml).

If the provider leaves SQL-side gaps, run a separate, internal `sql_exporter` with [`postgres-gap.collector.yaml`](postgres-gap.collector.yaml), pruning metrics covered by the provider. Configure a single `target` using `collectors: [ship_postgres_gap]`, load the collector via `collector_files`, set `global.max_connections: 1` and `global.enable_query_metrics: false`, and inject a TLS DSN from a secret using `SQLEXPORTER_TARGET_DSN`. Use an exporter-only login with connection limit 2, `default_transaction_read_only=on`, and a 3-second `statement_timeout`; grant `CONNECT` only as needed and no application table privileges, superuser, replication, or `pg_read_all_stats`. These queries use aggregate standard catalog fields; confirm visibility under the exporter role on the target PostgreSQL version. If a managed provider denies them, leave the panels showing a gap rather than adding broader privileges. Scrape this exporter separately and restrict it to Prometheus and its database network paths. Attach the stable `db_instance` label in target config, not a raw DSN. CPU, disk latency, and free storage must be wired from the provider or host source before rollout is considered complete.

## Starter alerts and first checks

| Alert | First checks |
| --- | --- |
| `ShipStatusScrapeFailed`, `ShipStatusScrapeMissing` | Check pod readiness/restarts, named container port, Agent target labels and namespace selection, then network policy and Thanos remote-write. A missing individual pod after discovery removal is not a failed scrape; compare targets to Deployment replicas. |
| `ShipStatusMonitorStalled` | Compare cycle interval and last completion with process start. Inspect probe timeouts, pod restarts, and blocked outbound dependencies. A completed suppressed cycle is not a stall. |
| `ShipStatusReportsStale` | Compare monitor probe results and POST outcomes, report entry failures, and confirmed monitor cadence. A 200 does not prove persistence. On rollout, use the never-reported state to identify entries yet to receive a new report. |
| `ShipStatusReportCacheUnavailable` | Look at `report_cache_read` errors, pool waits, DB connection pressure, and dashboard logs. Distinguish this from scrape loss. |
| `ShipStatusDashboardReadErrors`, `ShipStatusDashboardIngestionErrors` | Split route and status class, inspect repository outcomes, compare application pool wait rates with database connections/locks/CPU/storage, then correlate with pod restarts. |

Baseline API/repository p95 and pool wait rates across normal and peak traffic before setting latency or pool pages. Validate the rules with `promtool check rules monitoring/core-ci/ship-status.rules.yaml` and `promtool test rules monitoring/core-ci/ship-status.rules.test.yaml`.
