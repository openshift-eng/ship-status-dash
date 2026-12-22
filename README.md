# Ship Status Dashboard

SHIP Status and Availability Dashboard monitor

For architecture overview, production authentication, and dataflow diagrams, see [ARCHITECTURE.md](ARCHITECTURE.md).

## Project Structure

This project consists of multiple components:

- **Dashboard**: Web application for viewing and managing component status, availability, and outages
  - Backend: Go server (`cmd/dashboard`)
  - Frontend: React application (`frontend/`)
- **Component Monitor**: Monitoring service that periodically probes components and reports their status to the dashboard
  - Go service (`cmd/component-monitor`)
  - Supports HTTP, Prometheus, JUnit (Prow GCS canary), systemd, and Jira monitoring; see [`cmd/component-monitor/README.md`](cmd/component-monitor/README.md)

For local development setup, see [DEVELOPMENT.md](DEVELOPMENT.md).
The devcontainer installs Claude Code during post-create setup by default and
supports an optional OpenCode install. See the [devcontainer environment guide](.devcontainer/README.md#reusing-the-toolchain)
for `SKIP_CLAUDE_INSTALL`, `INSTALL_OPENCODE`, and `OPENCODE_VERSION`.

## Dashboard Component

The dashboard is a web application for viewing and managing component status, availability, and outages. It consists of:

- Backend: Go server (`cmd/dashboard`)
- Frontend: React application (`frontend/`)

Frontend views include a team page at `/team/:team`, which lists sub-components owned by that SHIP team. The `:team` path segment is the URL-encoded team name (for example `/team/TRT`).

For detailed documentation, see [`cmd/dashboard/README.md`](cmd/dashboard/README.md).

## Component Monitor

The component-monitor is a service that periodically probes sub-components to detect outages and report their status to the dashboard API.

For detailed documentation, see [`cmd/component-monitor/README.md`](cmd/component-monitor/README.md).

## Configuration

Both Go services accept `--metrics-listen-address` (empty by default). Use a dedicated loopback address for local Prometheus, or an internal pod port for production scrapes. Never add this port to a public or OAuth ingress. Run the dashboard database migration before starting the new dashboard. Production deployment and scrape configuration belong in `openshift/release`.

Application metrics use the prefixes `ship_status_dashboard_` (including database metrics) and `ship_status_component_monitor_`. See [local development](DEVELOPMENT.md#manual-setup-optional) for loopback scrape targets.

The dashboard reads component definitions and settings from a YAML config file (synced from openshift/release via git-sync in production). This includes component owners, monitoring config, and `trusted_delegators` for delegated write authorization. Set `exclude_from_main_outage_well: true` on a sub-component to keep it out of the home-page In Outage well and the ship-logo fire indicator. `team_slos` defines per-team SLO objectives. See [API_ENDPOINTS.md](API_ENDPOINTS.md) for endpoint details.

Payload SLOs can opt into Slack notifications with `team_slos[].slos[].slack_notifications`. Set `channel` and a `cadence` of at least `1m` (such as `24h`), and optionally set `reminder_message` and `breach_message`. Breaches use the existing `workspace.min_accepted` and `workspace.window` settings, including per-stream overrides. The dashboard must have `SLACK_BOT_TOKEN` and `--dashboard-base-url` set to deliver notifications (`--slack-base-url` is a compatibility alias). See [Slack integration](cmd/dashboard/README.md#slack-integration) for scheduling and an example.

`--payload-prune-interval` sets how often the dashboard deletes payload rows outside retention for configured workspaces. `--trt-payload-prune-interval` remains a compatibility alias.

Each configured `monitoring` block must set `frequency` to a positive Go duration such as `30s` or `5m`. The dashboard rejects invalid cadences at startup and on config reload.

Component names must produce unique slugs across the dashboard. Sub-component names must produce unique slugs within their parent component.
