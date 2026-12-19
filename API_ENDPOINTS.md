# API Endpoints

This document lists all API endpoints available in the SHIP Status Dashboard.

For authentication details, see [cmd/dashboard/README.md](cmd/dashboard/README.md).

Write endpoints support delegated authorization via the `X-Acting-For` HTTP header. Trusted service accounts (configured in `trusted_delegators`) must provide this header to identify the user they are acting on behalf of; the auth middleware resolves the delegated identity before handlers run, so authorization and auditing use the delegated user transparently. Regular authenticated users do not need this header and are authorized directly.

## Endpoints

### Component Status

- **GET** `/api/status` - Get status of all components
  - **Public:** Yes

- **GET** `/api/status/{componentName}` - Get status of a specific component
  - **Public:** Yes

- **GET** `/api/status/{componentName}/{subComponentName}` - Get status of a specific sub-component
  - **Public:** Yes
  - Response includes an optional `suspected_outage` object (`{ outage_id, report_count, description, start_time }`) when an unconfirmed community-reported outage exists. Suspected outages are excluded from the `active_outages` list.

### Component Information

- **GET** `/api/components` - Get list of all configured components
  - **Public:** Yes

- **GET** `/api/components/{componentName}` - Get information for a specific component
  - **Public:** Yes

- **GET** `/api/sub-components` - List sub-components; optional query parameters `componentName`, `tag`, `team`, and `status`. Filters combine with AND across parameter names (`componentName`, `tag`, `team`, and `status`). Within `status`, multiple values are matched with OR: `status` may be repeated and/or comma-separated (e.g. `status=Down&status=Degraded` or `status=Down,Degraded`) and returns sub-components matching any listed status. Valid `status` values are `Healthy`, `Degraded`, `Down`, `CapacityExhausted`, and `Suspected` (`Partial` is component-level only and is rejected). Each returned item includes a `status` field with the sub-component's current status.
  - **Public:** Yes

### Team SLOs

- **GET** `/api/teams/slo-summary` - Home-page roll-up. One block per `team_slos` entry. Evaluations and compact active outages for components listed in that entry's `slo_components`. No workspace item lists.
  - **Public:** Yes

- **GET** `/api/teams/{team}/slo` - Team page SLO: evaluations, active outages for components listed in `team_slos[].slo_components`, and stored workspace items.
  - **Public:** Yes

- **PUT** `/api/teams/{team}/slo/items` - Create or replace one workspace item (`kind`, `schema_version`, `item_key`, `group_key`, `occurred_at`, `outcome`, `details`, `notes`).
  - **Public:** No (requires authentication and team SLO authorization)
  - Supports `X-Acting-For` header for delegated authorization
  - For `payload_streams` v1, write an in-flight payload with `outcome: "Pending"`, the payload tag as `item_key`, and the tag timestamp as `occurred_at` (used for ordering). Supply `details.payload_url` and only jobs whose retries are exhausted in `details.jobs` (`[]` if none). Qualifiers are optional. The server accepts `details.finished_at`, `details.analysis_url`, and `notes` on in-flight pending rows, but the UI hides them there; publishers should omit them. Rows awaiting analysis (below) may include `details.finished_at`, which the UI displays. When skipping already-written tags, treat a stored `Pending` key as not yet written for completion. Send a replacing PUT with the same `item_key` and the completed outcome. Pending items do not count toward payload acceptance SLOs.
  - When the release controller has already marked a payload `Rejected` but its payload-agent async job has not finished, keep `outcome: "Pending"` and add `details.controller_verdict: "Rejected"` and `details.analysis_status: "Pending"`. Both fields are optional. `analysis_status` requires `controller_verdict: "Rejected"` and `outcome: "Pending"`, and a Pending row with `controller_verdict` must send `"Rejected"` together with `analysis_status` (400 otherwise). An ordinary in-flight Pending row omits both. `null` or `""` is rejected for either field. When the analysis finishes, send the completed outcome to the same `item_key` without `analysis_status`; the row is updated in place. A completed row may send `controller_verdict` as `"Accepted"`, `"Rejected"`, or `"Failed"` to record the release controller's decision, independent of the row's `outcome`.
  - The UI shows at most one in-flight pending row per stream (a Pending row without `controller_verdict`), and only if its timestamp is strictly newer than every completed row and every row awaiting analysis, or if none exist. This extra slot does not count toward `recent_payloads` and can retain the row beyond the window. Pending rows have no edit or delete controls in the UI.
  - Rows awaiting analysis show as `Rejected · analysis pending`, ordered by timestamp among the completed rows. Every such row for a watched stream is shown and retained, whatever its age and even when newer payloads complete. They do not count toward `recent_payloads` or payload acceptance.

- **DELETE** `/api/teams/{team}/slo/items/{kind}/{itemKey}` - Delete one workspace item.
  - **Public:** No (requires authentication and team SLO authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **PUT** `/api/teams/{team}/slo/items/{kind}/{itemKey}/links` - Attach a link (`url`, `link_type` of `jira`, `outage`, or `other`, optional `outage_id`).
  - **Public:** No (requires authentication and team SLO authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **DELETE** `/api/teams/{team}/slo/items/{kind}/{itemKey}/links/{linkId}` - Delete one workspace link.
  - **Public:** No (requires authentication and team SLO authorization)
  - Supports `X-Acting-For` header for delegated authorization

### Tags

- **GET** `/api/tags` - Get the configured tag definitions
  - **Public:** Yes

### Outages

Outage responses that include `reasons` list them oldest first. Each reason's `CreatedAt` is its first-reported timestamp for component-monitor outages.

- **GET** `/api/components/{componentName}/outages` - Get all outages for a component
  - **Public:** Yes

- **GET** `/api/components/{componentName}/{subComponentName}/outages` - Get all outages for a sub-component
  - **Public:** Yes

- **GET** `/api/outages/during` - Get outages overlapping a time window or instant (query params: `start` and/or `end` as RFC3339 or RFC3339Nano, at least one required; optional `componentName`, `subComponentName`, `tag`, `team`; `componentName`, `tag`, and `team` use the same AND rules as **GET** `/api/sub-components`; `subComponentName` is only allowed when `componentName` is set and narrows to that sub-component)
  - **Public:** Yes

- **GET** `/api/components/{componentName}/{subComponentName}/outages/{outageId}` - Get a specific outage by ID
  - **Public:** Yes
  - Response includes `last_auditable_update` (RFC3339), maintained by a DB trigger to match `CreatedAt` of the newest audit log for the outage.

- **POST** `/api/components/{componentName}/{subComponentName}/outages` - Create a new outage
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **PATCH** `/api/components/{componentName}/{subComponentName}/outages/{outageId}` - Update an existing outage
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **DELETE** `/api/components/{componentName}/{subComponentName}/outages/{outageId}` - Delete an outage
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **POST** `/api/components/{componentName}/{subComponentName}/outages/report-suspected` - Submit a community suspected outage report
  - **Public:** No (requires authentication)
  - Response: `{ outage, report_count, created }` — `created` is true when a new suspected outage was opened, `report_count` is the total number of reports on the outage.

### Outage History

- **GET** `/api/components/{componentName}/{subComponentName}/outage-history` - Get historical outage data for a sub-component
  - **Public:** Yes

### Audit Logs

- **GET** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/audit-logs` - Get audit logs for a specific outage
  - **Public:** Yes

### Triage Notes

- **GET** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/triage-notes` - Get all triage notes for an outage
  - **Public:** Yes

- **POST** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/triage-notes` - Add a triage note to an outage
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **PATCH** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/triage-notes/{noteId}` - Update a triage note
  - **Public:** No (requires authentication and component authorization or note authorship)
  - Supports `X-Acting-For` header for delegated authorization

- **DELETE** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/triage-notes/{noteId}` - Delete a triage note
  - **Public:** No (requires authentication and component authorization or note authorship)
  - Supports `X-Acting-For` header for delegated authorization

### Outage Links

- **GET** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/links` - Get all links for an outage
  - **Public:** Yes

- **POST** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/links` - Add a link to an outage
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **PATCH** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/links/{linkId}` - Update an outage link
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **DELETE** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/links/{linkId}` - Delete an outage link
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

### Outage Relationships

- **GET** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/relationships` - List relationships for an outage
  - **Public:** Yes

- **POST** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/relationships` - Create a relationship between two outages
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

- **DELETE** `/api/components/{componentName}/{subComponentName}/outages/{outageId}/relationships/{relationshipId}` - Delete an outage relationship
  - **Public:** No (requires authentication and component authorization)
  - Supports `X-Acting-For` header for delegated authorization

### External Pages

- **GET** `/api/external-pages/{pageSlug}` - Get an external page by slug
  - **Public:** Yes

### User Information

- **GET** `/api/user` - Get authenticated user information
  - **Public:** No (requires authentication)

### Component Monitor Reports

- **POST** `/api/component-monitor/report` - Submit component monitor status report
  - **Public:** No (requires service account authentication)
  - Each unhealthy status must provide at least one reason. Every `reasons[]` entry requires a `type` (`prometheus`, `http`, `systemd`, `junit`, or `jira`) and a non-blank `check`. Missing required reasons or invalid reason identities reject the entire report with HTTP 400 before any status is processed.
  - In single-outage mode, an unhealthy report appends previously unseen `(type, check)` reasons to the outage that was active when processing began. A concurrent resolution is preserved. If the next report is still unhealthy, it can reopen a matching outage resolved within one hour or create a new outage if none matches. Repeated identities keep their original results and `CreatedAt`, but can still contribute new links. `outage_per_reason` mode still tracks reasons separately.
  - Errors while appending evidence to the outage selected as active in single-outage mode are logged and collected. Processing continues with the remaining statuses, and the endpoint returns HTTP 500 if any append failed. Successful updates are not rolled back.
  - Each `reasons[]` entry may include `links`, an array of `{url, link_type}`. Valid `link_type` values are `incident_channel_thread`, `rca`, `jira`, and `other` (default if omitted). When an outage is created, reopened, or updated from the report, new URLs become outage links. They are not stored on the reason row.

## Internal Metrics

`GET /metrics` serves Prometheus on the dedicated listener configured by `--metrics-listen-address` in the dashboard and component monitor. This is not served by the API listener, public ingress, or OAuth ingress.

If a dashboard report freshness refresh fails, scrapes keep using the last successful snapshot until it is more than 90 seconds old. Without a usable snapshot, the cache availability gauge is `0` and last-persisted timestamps are omitted.

Dashboard API metrics label CORS preflights as `route="preflight"`. Report entry metrics count entries not attempted after a processing error as `failed`, not `skipped`.
