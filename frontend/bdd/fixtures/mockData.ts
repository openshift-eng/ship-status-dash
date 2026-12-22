import type {
  Component,
  ComponentStatus,
  Outage,
  OutageAuditLog,
  OutageDayBucket,
  SubComponent,
  SubComponentListItem,
  SuspectedOutageInfo,
  Tag,
  TriageNote,
  OutageLink,
  OutageRelationship,
  SLOEvaluation,
  SLOItem,
  TeamSLO,
  TeamSLOSummary,
} from '../../src/types'

interface MockAuthUser {
  username: string
  components: string[]
  team_slos?: string[]
}

const now = new Date().toISOString()
const oneHourAgo = new Date(Date.now() - 3600_000).toISOString()
const oneDayAgo = new Date(Date.now() - 86_400_000).toISOString()
const twoDaysAgo = new Date(Date.now() - 2 * 86_400_000).toISOString()

export const mockTags: Tag[] = [
  { name: 'ci', description: 'CI/CD related', color: '#1976d2' },
  { name: 'testing', description: 'Testing infrastructure', color: '#388e3c' },
]

const tideSubComponent: SubComponent = {
  name: 'Tide',
  slug: 'tide',
  description: 'Manages merge queue',
  requires_confirmation: false,
  tags: ['ci'],
  monitoring: { frequency: '5m', component_monitor: 'http', auto_resolve: true },
}

const deckSubComponent: SubComponent = {
  name: 'Deck',
  slug: 'deck',
  description: 'Prow dashboard UI',
  requires_confirmation: true,
  tags: ['ci'],
}

const hookSubComponent: SubComponent = {
  name: 'Hook',
  slug: 'hook',
  description: 'Webhook handler',
  requires_confirmation: false,
}

const registrySubComponent: SubComponent = {
  name: 'Registry',
  slug: 'registry',
  description: 'Container image registry',
  requires_confirmation: false,
  tags: ['testing'],
  monitoring: { frequency: '10m', component_monitor: 'http', auto_resolve: false },
}

const sippyUISubComponent: SubComponent = {
  name: 'Sippy UI',
  slug: 'sippy-ui',
  description: 'Test analytics dashboard',
  requires_confirmation: false,
}

export const incidentsSubComponent: SubComponent = {
  name: 'Incidents',
  slug: 'incidents',
  description: 'Currently open TRT incidents',
  requires_confirmation: false,
  exclude_from_main_outage_well: true,
}

export const mockComponents: Component[] = [
  {
    name: 'Prow',
    slug: 'prow',
    description: 'CI/CD system for Kubernetes',
    ship_team: 'TRT',
    sub_components: [tideSubComponent, deckSubComponent, hookSubComponent],
    owners: [{ rover_group: 'trt-team' }],
  },
  {
    name: 'Build Farm',
    slug: 'build-farm',
    description: 'Shared build infrastructure',
    ship_team: 'DPTP',
    sub_components: [registrySubComponent],
    owners: [{ rover_group: 'dptp-team' }],
  },
  {
    name: 'Sippy',
    slug: 'sippy',
    description: 'Test and job analysis platform',
    ship_team: 'TRT',
    sub_components: [sippyUISubComponent],
    owners: [{ rover_group: 'trt-team' }],
  },
]

export const mockComponentStatuses: ComponentStatus[] = [
  {
    component_name: 'Prow',
    status: 'Degraded',
    active_outages: [],
    sub_component_statuses: { Tide: 'Healthy', Deck: 'Degraded', Hook: 'Healthy' },
  },
  {
    component_name: 'Build Farm',
    status: 'Healthy',
    active_outages: [],
    sub_component_statuses: { Registry: 'Healthy' },
  },
  {
    component_name: 'Sippy',
    status: 'Down',
    active_outages: [],
    sub_component_statuses: { 'Sippy UI': 'Down' },
  },
]

export const mockActiveOutage: Outage = {
  ID: 1,
  CreatedAt: oneHourAgo,
  UpdatedAt: oneHourAgo,
  last_auditable_update: oneHourAgo,
  component_name: 'Prow',
  sub_component_name: 'Deck',
  severity: 'Degraded',
  start_time: oneHourAgo,
  end_time: { Time: '', Valid: false },
  auto_resolve: false,
  description: 'Deck UI is slow to respond',
  created_by: 'testuser',
  confirmed_at: { Time: '', Valid: false },
  reasons: [
    {
      ID: 2,
      CreatedAt: '2026-08-10T12:30:00Z',
      UpdatedAt: '2026-08-10T12:30:00Z',
      type: 'http',
      check: 'Deck HTTP health',
      results: 'Check timed out',
    },
    {
      ID: 1,
      CreatedAt: '2026-08-10T12:35:00Z',
      UpdatedAt: '2026-08-10T12:35:00Z',
      type: 'prometheus',
      check: 'Deck replica availability',
      results: 'No healthy targets',
    },
  ],
}

export const mockResolvedOutage: Outage = {
  ID: 2,
  CreatedAt: twoDaysAgo,
  UpdatedAt: oneDayAgo,
  last_auditable_update: oneDayAgo,
  component_name: 'Sippy',
  sub_component_name: 'Sippy UI',
  severity: 'Down',
  start_time: twoDaysAgo,
  end_time: { Time: oneDayAgo, Valid: true },
  auto_resolve: false,
  description:
    '## Summary\n\nSippy UI was completely unavailable.\n\n- Dashboard returned **500 errors**\n- API endpoints unreachable\n\nSee [incident report](https://example.com/incident) for details.\n\n```\nHTTP 500 Internal Server Error\n```',
  created_by: 'admin',
  resolved_by: 'admin',
  confirmed_by: 'admin',
  confirmed_at: { Time: twoDaysAgo, Valid: true },
  triage_notes: [
    {
      ID: 1,
      CreatedAt: twoDaysAgo,
      outage_id: 2,
      body: 'Investigating root cause\n\n- Checked **database logs**\n- Found `connection timeout` errors',
      author: 'admin',
    },
  ],
  links: [
    {
      ID: 1,
      CreatedAt: twoDaysAgo,
      outage_id: 2,
      url: 'https://example.com/incident',
      link_type: 'incident_channel_thread',
      description: 'Slack thread',
    },
  ],
  relationships: [
    {
      ID: 30,
      CreatedAt: twoDaysAgo,
      outage_id: 2,
      related_outage_id: 1,
      relationship_type: 'caused_by',
      related_outage: {
        ID: 1,
        CreatedAt: oneHourAgo,
        UpdatedAt: oneHourAgo,
        last_auditable_update: oneHourAgo,
        component_name: 'prow',
        sub_component_name: 'deck',
        severity: 'Degraded',
        start_time: oneHourAgo,
        end_time: { Time: '', Valid: false },
        auto_resolve: false,
        description: 'Deck UI is slow to respond',
      },
    },
  ],
}

export const mockXssOutage: Outage = {
  ID: 3,
  CreatedAt: oneHourAgo,
  UpdatedAt: oneHourAgo,
  last_auditable_update: oneHourAgo,
  component_name: 'Prow',
  sub_component_name: 'Hook',
  severity: 'Down',
  start_time: oneHourAgo,
  end_time: { Time: '', Valid: false },
  auto_resolve: false,
  description: '<script>alert("xss")</script>\n\n[click me](javascript:alert(1))',
  created_by: 'testuser',
  confirmed_at: { Time: oneHourAgo, Valid: true },
  triage_notes: [
    {
      ID: 3,
      CreatedAt: oneHourAgo,
      outage_id: 3,
      body: '<img src=x onerror=alert(1)>\n\nSafe text here',
      author: 'admin',
    },
  ],
}

export const mockOutages: Outage[] = [mockActiveOutage, mockResolvedOutage, mockXssOutage]

export const mockOutageAuditLogs: OutageAuditLog[] = [
  {
    ID: 1,
    CreatedAt: twoDaysAgo,
    UpdatedAt: twoDaysAgo,
    outage_id: 2,
    user: 'admin',
    operation: 'create',
    new: JSON.stringify({ severity: 'Down', description: 'Sippy UI was completely unavailable' }),
  },
  {
    ID: 2,
    CreatedAt: oneDayAgo,
    UpdatedAt: oneDayAgo,
    outage_id: 2,
    user: 'admin',
    operation: 'update',
    old: JSON.stringify({ end_time: null }),
    new: JSON.stringify({ end_time: oneDayAgo }),
  },
]

export const mockTriageNote: TriageNote = {
  ID: 10,
  CreatedAt: now,
  outage_id: 1,
  body: 'New triage note',
  author: 'testuser',
}

export const mockOutageLink: OutageLink = {
  ID: 10,
  CreatedAt: now,
  outage_id: 1,
  url: 'https://example.com/rca',
  link_type: 'rca',
  description: 'Root cause analysis',
}

export const mockOutageRelationship: OutageRelationship = {
  ID: 20,
  CreatedAt: now,
  outage_id: 1,
  related_outage_id: 2,
  relationship_type: 'causes',
  related_outage: {
    ID: 2,
    CreatedAt: now,
    UpdatedAt: now,
    last_auditable_update: now,
    component_name: 'prow',
    sub_component_name: 'tide',
    severity: 'Down',
    start_time: oneDayAgo,
    end_time: { Time: now, Valid: true },
    auto_resolve: false,
    confirmed_at: { Time: now, Valid: true },
    description: 'Related outage',
  },
}

export const mockHistoryBuckets: OutageDayBucket[] = Array.from({ length: 14 }, (_, i) => {
  const date = new Date(Date.now() - (13 - i) * 86_400_000)
  return {
    date: date.toISOString().split('T')[0],
    highest_severity: i === 5 ? 'Degraded' : null,
    total_outage_minutes: i === 5 ? 45 : 0,
    outage_count: i === 5 ? 1 : 0,
  } as OutageDayBucket
})

export const mockUnhealthySubComponents: SubComponentListItem[] = [
  {
    ...deckSubComponent,
    component_name: 'Prow',
    status: 'Degraded',
    active_outages: [mockActiveOutage],
  },
  {
    ...sippyUISubComponent,
    component_name: 'Sippy',
    status: 'Down',
    active_outages: [],
  },
]

export const mockExcludedUnhealthySubComponent: SubComponentListItem = {
  ...incidentsSubComponent,
  component_name: 'TRT Incidents',
  status: 'Degraded',
  active_outages: [],
}

export const mockAuthUser: MockAuthUser = {
  username: 'testuser',
  components: ['prow', 'build-farm', 'sippy', 'Prow', 'Build Farm', 'Sippy'],
}

export const mockTRTSLOUser: MockAuthUser = {
  username: 'trt-owner',
  components: [],
  team_slos: ['TRT'],
}

const trtOccurredAt = '2026-09-25T12:00:00Z'

export const mockLongUnbrokenPayloadNote = 'x'.repeat(300)
export const mockMarkdownPayloadNote = `Payload [release notes](https://example.com/release-notes):

- review the blocking jobs
- confirm the payload

Run \`oc adm release info\` before reporting:

\`\`\`text
payload accepted
\`\`\`

[unsafe payload link](javascript:alert('unsafe'))

<script>alert('unsafe')</script><strong>unsafe raw HTML</strong>

Safe payload text`
export const mockLongUnbrokenJobName = `periodic-ci-example-${'longjobsegment'.repeat(24)}`
export const mockLongUnbrokenJobURL = 'https://example.com/long-exhausted-job'
export const mockLongUnbrokenJobFailure = `Synthetic failure: ${'connectiontimeout'.repeat(24)}`

export const mockTRTPayloadItem: SLOItem = {
  id: 7,
  kind: 'payload_streams',
  schema_version: 1,
  item_key: 'nightly-rejected',
  group_key: '5.1.0-0.nightly',
  occurred_at: trtOccurredAt,
  outcome: 'Rejected',
  details: {
    payload_url: 'https://example.com/payload',
    qualifiers: [
      {
        id: 'driver-toolkit',
        name: 'dtk',
        state: 'Failed',
        url: 'https://example.com/qualifier/driver-toolkit',
      },
      {
        id: 'fips',
        name: 'fips',
        state: 'Passed',
        url: 'https://example.com/qualifier/fips',
      },
    ],
    shared_causes: [
      {
        id: 'C1',
        text: 'Synthetic infrastructure interruption',
        links: [{ label: 'Public runbook', url: 'https://example.com/runbook' }],
      },
    ],
    jobs: [
      {
        name: mockLongUnbrokenJobName,
        url: 'https://example.com/payload/job',
        state: 'failure',
        notes: mockLongUnbrokenJobFailure,
        note_ids: ['C1'],
        later_pass: {
          tag: 'example-later-pass',
          url: 'https://example.com/payload/job/later-pass',
        },
        recurring_count: 3,
      },
    ],
  },
  notes: mockLongUnbrokenPayloadNote,
  updated_by: 'developer',
  links: [{ ID: 4, url: 'https://example.com/issues/1', link_type: 'other' }],
}

export const mockTRTQualifierStatesItem: SLOItem = {
  id: 9,
  kind: 'payload_streams',
  schema_version: 1,
  item_key: 'nightly-states',
  group_key: '5.1.0-0.nightly',
  occurred_at: trtOccurredAt,
  outcome: 'Accepted',
  details: {
    payload_url: 'https://example.com/payload-states',
    qualifiers: [
      {
        id: 'preview',
        name: 'preview',
        state: 'Pending',
        url: 'https://example.com/qualifier/preview',
      },
      {
        id: 'signoff',
        name: 'sign',
        state: 'Accepted',
        url: 'https://example.com/qualifier/signoff',
      },
      {
        id: 'gate',
        name: 'gate',
        state: 'Rejected',
        url: 'https://example.com/qualifier/gate',
      },
    ],
    jobs: [],
  },
  updated_by: 'developer',
  links: [],
}

const trtEvaluation: SLOEvaluation = {
  name: 'accepted-payload-per-day',
  display_name: '1 accepted payload per day',
  source: 'payload_acceptance',
  met: false,
  result: {
    window: '24h',
    target: { min_accepted: 1 },
    streams: [
      {
        key: '5.1.0-0.nightly',
        release_controller: 'amd64',
        accepted: 0,
        met: false,
        last_accepted_at: trtOccurredAt,
      },
    ],
  },
}

const trtIncident: Outage = {
  ID: 42,
  CreatedAt: trtOccurredAt,
  UpdatedAt: trtOccurredAt,
  last_auditable_update: trtOccurredAt,
  component_name: 'trt-incidents',
  sub_component_name: 'incidents',
  severity: 'Degraded',
  start_time: trtOccurredAt,
  end_time: { Time: '', Valid: false },
  auto_resolve: false,
  description: 'CI payload rejected',
  confirmed_at: { Time: trtOccurredAt, Valid: true },
}

const trtSLOComponents = [
  {
    component: 'TRT Incidents',
    sub_component: 'Incidents',
    outages: [trtIncident],
  },
]

export const mockTRTTeamSLO: TeamSLO = {
  team: 'TRT',
  workspace: {
    kind: 'payload_streams',
    schema_version: 1,
    spec: {
      window: '24h',
      min_accepted: 1,
      recent_payloads: 2,
      streams: [{ release_controller: 'amd64', name: '5.1.0-0.nightly' }],
    },
  },
  evaluations: [trtEvaluation],
  slo_components: trtSLOComponents,
  items: [mockTRTPayloadItem, mockTRTQualifierStatesItem],
}

const patchStream = '4.20.0-0.patch'

export const mockPatchManagerTeamSLO: TeamSLO = {
  team: 'Patch Manager',
  workspace: {
    kind: 'payload_streams',
    schema_version: 1,
    spec: {
      window: '24h',
      min_accepted: 1,
      recent_payloads: 2,
      streams: [{ release_controller: 'amd64', name: patchStream }],
    },
  },
  evaluations: [
    {
      ...trtEvaluation,
      name: 'accepted-patch-payload',
      display_name: 'Accepted patch payloads',
      result: {
        window: '24h',
        target: { min_accepted: 1 },
        streams: [{ key: patchStream, release_controller: 'amd64', accepted: 0, met: false }],
      },
    },
  ],
  slo_components: [],
  items: [
    {
      ...mockTRTPayloadItem,
      id: 91,
      group_key: patchStream,
      item_key: 'patch-rejected',
      details: { jobs: [] },
      links: [],
    },
  ],
}

export const mockForceAcceptReason = 'Force-accepted: the blocking failure was a known flake.'

const completedWithoutJobs: SLOItem = {
  ...mockTRTPayloadItem,
  id: 10,
  item_key: 'accepted-empty',
  outcome: 'Accepted',
  details: { payload_url: 'https://example.com/payload', jobs: [] },
  notes: '',
  links: [],
}

export const mockTRTCompletedOutcomesTeamSLO: TeamSLO = {
  ...mockTRTTeamSLO,
  workspace: {
    kind: 'payload_streams',
    schema_version: 1,
    spec: {
      window: '24h',
      min_accepted: 1,
      recent_payloads: 5,
      streams: [{ release_controller: 'amd64', name: completedWithoutJobs.group_key }],
    },
  },
  evaluations: [
    {
      ...trtEvaluation,
      met: true,
      result: {
        window: '24h',
        target: { min_accepted: 1 },
        streams: [
          {
            key: completedWithoutJobs.group_key,
            release_controller: 'amd64',
            accepted: 3,
            met: true,
            last_accepted_at: trtOccurredAt,
          },
        ],
      },
    },
  ],
  items: [
    completedWithoutJobs,
    {
      ...completedWithoutJobs,
      id: 11,
      item_key: 'force-accepted-with-jobs',
      notes: mockForceAcceptReason,
      details: {
        ...completedWithoutJobs.details,
        controller_verdict: 'Rejected',
        jobs: [
          {
            name: 'retained-failed-job',
            url: 'https://example.com/retained-job',
            state: 'failure',
          },
        ],
      },
    },
    {
      ...completedWithoutJobs,
      id: 12,
      item_key: 'force-accepted-empty',
      notes: mockForceAcceptReason,
    },
    { ...completedWithoutJobs, id: 13, item_key: 'rejected-empty', outcome: 'Rejected' },
    { ...completedWithoutJobs, id: 14, item_key: 'failed-empty', outcome: 'Failed' },
  ],
}

const nightlyPending: SLOItem = {
  ...mockTRTPayloadItem,
  id: 12,
  item_key: 'nightly-pending',
  outcome: 'Pending',
  occurred_at: new Date(Date.parse(trtOccurredAt) + 60_000).toISOString(),
  details: {
    ...mockTRTPayloadItem.details,
    payload_url: 'https://example.com/nightly-pending',
    analysis_url: 'https://example.com/stale-analysis',
    finished_at: trtOccurredAt,
    jobs: [
      {
        ...mockTRTPayloadItem.details.jobs[0],
        name: 'exhausted-e2e-job',
        url: 'https://example.com/exhausted-job',
      },
      {
        name: mockLongUnbrokenJobName,
        url: mockLongUnbrokenJobURL,
        state: 'failure',
      },
    ],
  },
  links: [{ ID: 12, url: 'https://example.com/pending-investigation', link_type: 'other' }],
}

export const mockTRTPendingTeamSLO: TeamSLO = {
  ...mockTRTTeamSLO,
  workspace: {
    kind: 'payload_streams',
    schema_version: 1,
    spec: {
      window: '24h',
      min_accepted: 1,
      recent_payloads: 2,
      streams: [
        { release_controller: 'amd64', name: '5.1.0-0.nightly' },
        { release_controller: 'amd64', name: '5.1.0-0.ci' },
        { release_controller: 'amd64', name: '5.0.0-0.nightly' },
        { release_controller: 'amd64', name: '5.0.0-0.ci' },
      ],
    },
  },
  items: [
    { ...nightlyPending, id: 11, item_key: 'nightly-pending-tie' },
    {
      ...nightlyPending,
      id: 14,
      item_key: 'nightly-pending-older',
      occurred_at: '2026-01-01T00:00:00Z',
    },
    nightlyPending,
    ...mockTRTTeamSLO.items,
    {
      ...mockTRTPayloadItem,
      id: 16,
      item_key: 'nightly-older',
      occurred_at: '2026-01-01T00:00:00Z',
    },
    {
      ...nightlyPending,
      id: 17,
      item_key: 'ci-pending',
      group_key: '5.1.0-0.ci',
      details: { payload_url: 'https://example.com/ci-pending', jobs: [] },
      notes: '',
      links: [],
    },
    {
      ...nightlyPending,
      id: 18,
      item_key: 'previous-nightly-pending',
      group_key: '5.0.0-0.nightly',
      occurred_at: new Date(Date.parse(trtOccurredAt) - 60_000).toISOString(),
    },
    {
      ...mockTRTPayloadItem,
      id: 19,
      item_key: 'previous-nightly-completed',
      group_key: '5.0.0-0.nightly',
    },
    {
      ...mockTRTPayloadItem,
      id: 20,
      item_key: 'previous-ci-completed',
      group_key: '5.0.0-0.ci',
    },
    {
      ...nightlyPending,
      id: 21,
      item_key: 'previous-ci-pending',
      group_key: '5.0.0-0.ci',
      occurred_at: mockTRTPayloadItem.occurred_at,
    },
  ],
}

const minutesFromTRTOccurredAt = (minutes: number) =>
  new Date(Date.parse(trtOccurredAt) + minutes * 60_000).toISOString()

const inFlightPayload = (
  id: number,
  itemKey: string,
  stream: string,
  minutes: number,
): SLOItem => ({
  ...mockTRTPayloadItem,
  id,
  item_key: itemKey,
  group_key: stream,
  outcome: 'Pending',
  occurred_at: minutesFromTRTOccurredAt(minutes),
  details: { payload_url: `https://example.com/${itemKey}`, jobs: [] },
  notes: '',
  links: [],
})

const awaitingAnalysisPayload = (
  id: number,
  itemKey: string,
  stream: string,
  minutes: number,
): SLOItem => ({
  ...inFlightPayload(id, itemKey, stream, minutes),
  details: {
    payload_url: `https://example.com/${itemKey}`,
    controller_verdict: 'Rejected',
    analysis_status: 'Pending',
    finished_at: minutesFromTRTOccurredAt(minutes + 5),
    jobs: [
      {
        name: 'e2e-hypershift-conformance',
        url: `https://example.com/${itemKey}/job`,
        state: 'failure',
      },
    ],
  },
})

const completedPayload = (
  id: number,
  itemKey: string,
  stream: string,
  minutes: number,
  outcome: string,
): SLOItem => ({
  ...mockTRTPayloadItem,
  id,
  item_key: itemKey,
  group_key: stream,
  outcome,
  occurred_at: minutesFromTRTOccurredAt(minutes),
})

export const mockTRTAwaitingAnalysisTeamSLO: TeamSLO = {
  ...mockTRTTeamSLO,
  workspace: {
    kind: 'payload_streams',
    schema_version: 1,
    spec: {
      window: '24h',
      min_accepted: 1,
      recent_payloads: 1,
      streams: [
        { release_controller: 'amd64', name: '5.2.0-0.nightly' },
        { release_controller: 'amd64', name: '5.2.0-0.ci' },
        { release_controller: 'amd64', name: '5.1.0-0.nightly' },
        { release_controller: 'amd64', name: '5.1.0-0.ci' },
      ],
    },
  },
  items: [
    inFlightPayload(31, 'nightly-in-flight', '5.2.0-0.nightly', 1),
    inFlightPayload(32, 'nightly-in-flight-older', '5.2.0-0.nightly', -30),
    completedPayload(33, 'nightly-completed', '5.2.0-0.nightly', -60, 'Accepted'),
    awaitingAnalysisPayload(34, 'nightly-awaiting-analysis', '5.2.0-0.nightly', -360),
    completedPayload(35, 'nightly-completed-older', '5.2.0-0.nightly', -480, 'Rejected'),
    awaitingAnalysisPayload(36, 'nightly-awaiting-stale', '5.2.0-0.nightly', -2400),
    completedPayload(37, 'ci-finished-first', '5.2.0-0.ci', -10, 'Accepted'),
    awaitingAnalysisPayload(38, 'ci-awaiting-analysis', '5.2.0-0.ci', -120),
    inFlightPayload(39, 'superseded-in-flight', '5.1.0-0.nightly', -20),
    awaitingAnalysisPayload(40, 'newer-awaiting-analysis', '5.1.0-0.nightly', -10),
    // Equal timestamps: the higher ID shows first, matching sortNewestFirst in prune.go.
    completedPayload(41, 'tie-completed', '5.1.0-0.ci', -90, 'Rejected'),
    awaitingAnalysisPayload(42, 'tie-awaiting-analysis', '5.1.0-0.ci', -90),
  ],
}

export const mockLongUnbrokenStreamName = 'nightlystream'.repeat(8)

export const mockTRTResponsiveStreams = [
  { release_controller: 'amd64', name: '5.1.0-0.nightly' },
  { release_controller: 'amd64', name: '5.1.0-0.ci' },
  { release_controller: 'amd64', name: '5.0.0-0.nightly' },
  { release_controller: 'amd64', name: '5.0.0-0.ci' },
  { release_controller: 'multi', name: '5.1.0-0.nightly-multi' },
  { release_controller: 'multi', name: '5.1.0-0.nightly-multi-release-validation' },
  { release_controller: 'multi', name: mockLongUnbrokenStreamName },
]

export const mockTRTResponsiveTeamSLO: TeamSLO = {
  ...mockTRTPendingTeamSLO,
  workspace: {
    kind: 'payload_streams',
    schema_version: 1,
    spec: {
      window: '24h',
      min_accepted: 1,
      recent_payloads: 2,
      streams: mockTRTResponsiveStreams,
    },
  },
  evaluations: [
    {
      ...trtEvaluation,
      result: {
        window: '24h',
        target: { min_accepted: 1 },
        streams: mockTRTResponsiveStreams.map((stream, index) => ({
          key: stream.name,
          release_controller: stream.release_controller,
          accepted: index % 2,
          met: index % 2 === 1,
          last_accepted_at: stream.name === mockLongUnbrokenStreamName ? undefined : trtOccurredAt,
        })),
      },
    },
  ],
  items: [
    ...mockTRTPendingTeamSLO.items,
    {
      ...mockTRTQualifierStatesItem,
      id: 22,
      item_key: '5.1.0-0.nightly-multi-2026-09-25-120000',
      group_key: '5.1.0-0.nightly-multi',
      details: {
        ...mockTRTQualifierStatesItem.details,
        finished_at: trtOccurredAt,
      },
    },
  ],
}

export const mockTRTMarkdownTeamSLO: TeamSLO = {
  ...mockTRTTeamSLO,
  items: [
    {
      ...mockTRTPayloadItem,
      id: 8,
      item_key: 'nightly-markdown',
      details: { jobs: [] },
      notes: mockMarkdownPayloadNote,
      links: [],
    },
  ],
}

export const mockTRTSummary: TeamSLOSummary = {
  teams: [
    {
      team: 'TRT',
      evaluations: [trtEvaluation],
      slo_components: trtSLOComponents,
    },
  ],
}

export const mockSuspectedOutage: SuspectedOutageInfo = {
  outage_id: 50,
  report_count: 3,
  description: 'Dashboard loading slowly',
  start_time: new Date(Date.now() - 600_000).toISOString(),
  reporters: ['user1', 'user2', 'user3'],
}
