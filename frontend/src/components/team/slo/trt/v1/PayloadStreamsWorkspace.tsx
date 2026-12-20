import CheckCircle from '@mui/icons-material/CheckCircle'
import ExpandLess from '@mui/icons-material/ExpandLess'
import ExpandMore from '@mui/icons-material/ExpandMore'
import Schedule from '@mui/icons-material/Schedule'
import { Box, Button, Card, Chip, Link, styled, Tooltip, Typography } from '@mui/material'
import { useState } from 'react'

import type {
  SLOEvaluation,
  SLOItem,
  SLOJob,
  SLOSharedCause,
  SLOWorkspace,
} from '../../../../../types'
import { getStatusChipColor } from '../../../../../utils/helpers'
import { slugify } from '../../../../../utils/slugify'
import { getStatusTintStyles } from '../../../../../utils/styles'
import MarkdownRenderer from '../../../../MarkdownRenderer'
import { controllerDomId, finishedLabel, linkLabel, startedLabel, streamDomId } from '../../format'

import {
  groupStreamsByController,
  streamTooltip,
  trtPayloadResult,
  trtPayloadSettings,
} from './result'
import UpsertPayloadItemDialog from './UpsertPayloadItemDialog'

const OUTCOME_PENDING = 'Pending'
const OUTCOME_ACCEPTED = 'Accepted'
const OUTCOME_REJECTED = 'Rejected'
const OUTCOME_FAILED = 'Failed'
const PAYLOAD_STACK_BREAKPOINT = 800

type AnalysisStatus = 'Pending'

const ANALYSIS_PENDING: AnalysisStatus = 'Pending'
const AWAITING_ANALYSIS_LABEL: 'Rejected · analysis pending' = `${OUTCOME_REJECTED} · analysis pending`

const occurredAt = (item: SLOItem) => Date.parse(item.occurred_at)

const newestFirst = (first: SLOItem, second: SLOItem) => occurredAt(second) - occurredAt(first)

const newestFirstByID = (first: SLOItem, second: SLOItem) =>
  newestFirst(first, second) || second.id - first.id

// A Pending row the release controller already rejected, waiting only on payload-agent analysis.
const awaitingAnalysis = (item: SLOItem) =>
  item.outcome === OUTCOME_PENDING &&
  item.details.controller_verdict === OUTCOME_REJECTED &&
  item.details.analysis_status === ANALYSIS_PENDING

// Mirrors DisplayItems in pkg/slo/payloadstreams/v1/prune.go, including its
// tie-break on ID for equal timestamps. Rows awaiting analysis already have a
// verdict: they always show, never take a completed slot, and hide an older
// in-flight row.
const streamPayloads = (
  items: SLOItem[],
  stream: string,
  recent: number,
): { rows: SLOItem[]; newestCompleted?: SLOItem } => {
  const streamRows = items.filter((item) => item.group_key === stream)
  const completed = streamRows
    .filter((item) => item.outcome !== OUTCOME_PENDING)
    .sort(newestFirstByID)
    .slice(0, recent)
  const awaiting = streamRows.filter(awaitingAnalysis)
  const verdicts = [...completed, ...awaiting].sort(newestFirstByID)
  const inFlight = streamRows
    .filter((item) => item.outcome === OUTCOME_PENDING && !awaitingAnalysis(item))
    .sort(newestFirstByID)[0]
  const showInFlight =
    inFlight !== undefined &&
    (verdicts.length === 0 || occurredAt(inFlight) > occurredAt(verdicts[0]))
  return {
    rows: showInFlight ? [inFlight, ...verdicts] : verdicts,
    newestCompleted: completed[0],
  }
}

const qualifierChipColor = (state: string): 'success' | 'error' | 'warning' => {
  if (state === 'Passed' || state === 'Accepted') {
    return 'success'
  }
  if (state === 'Failed' || state === 'Rejected') {
    return 'error'
  }
  return 'warning'
}

const outcomeChipColor = (outcome: string): 'default' | 'success' | 'error' => {
  switch (outcome) {
    case OUTCOME_PENDING:
      return 'default'
    case OUTCOME_ACCEPTED:
      return 'success'
    default:
      return 'error'
  }
}

const payloadTintStatus = (outcome?: string): string | undefined => {
  switch (outcome) {
    case OUTCOME_ACCEPTED:
      return 'Healthy'
    case OUTCOME_REJECTED:
    case OUTCOME_FAILED:
      return 'Down'
    default:
      return outcome ? 'Unknown' : undefined
  }
}

const Header = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  justifyContent: 'space-between',
  alignItems: 'center',
  gap: theme.spacing(2),
  marginBottom: theme.spacing(2),
}))

const StreamWell = styled(Card, {
  shouldForwardProp: (prop) => prop !== 'status',
})<{ status?: string }>(({ theme, status }) => ({
  ...(status
    ? getStatusTintStyles(theme, status, 2)
    : { backgroundColor: theme.palette.background.paper }),
  borderRadius: theme.spacing(2),
  padding: theme.spacing(3),
  marginBottom: theme.spacing(3),
  border: status
    ? `1px solid ${getStatusChipColor(theme, status)}66`
    : `1px solid ${theme.palette.divider}`,
  scrollMarginTop: theme.spacing(10),
  [theme.breakpoints.down('sm')]: {
    padding: theme.spacing(2),
  },
}))

const StreamHead = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  justifyContent: 'space-between',
  alignItems: 'center',
  gap: theme.spacing(1),
  marginBottom: theme.spacing(1),
  overflowWrap: 'anywhere',
}))

const PayloadList = styled(Box)({
  display: 'flex',
  flexDirection: 'column',
})

type RowTone = 'healthy' | 'down' | 'pending'

const PayloadArticle = styled('article', {
  shouldForwardProp: (prop) => prop !== 'tone',
})<{ tone?: RowTone }>(({ theme, tone }) => ({
  display: 'grid',
  minWidth: 0,
  gridTemplateColumns: 'minmax(240px, 0.7fr) minmax(0, 1.5fr)',
  gap: theme.spacing(3),
  alignItems: tone === 'healthy' ? 'center' : 'start',
  padding: tone ? theme.spacing(1.5) : theme.spacing(1.5, 0),
  borderBottom: tone ? 'none' : `1px solid ${theme.palette.divider}`,
  borderRadius: tone ? theme.spacing(1) : 0,
  margin: tone ? theme.spacing(1, 0) : 0,
  ...(tone === 'healthy' ? getStatusTintStyles(theme, 'Healthy', 1) : {}),
  ...(tone === 'down' ? getStatusTintStyles(theme, 'Down', 1) : {}),
  ...(tone === 'pending' ? { backgroundColor: theme.palette.action.hover } : {}),
  [theme.breakpoints.down(PAYLOAD_STACK_BREAKPOINT)]: {
    gridTemplateColumns: 'minmax(0, 1fr)',
    gap: theme.spacing(2),
  },
}))

const FactPanel = styled(Box, {
  shouldForwardProp: (prop) => prop !== 'pendingWithoutJobs',
})<{ pendingWithoutJobs: boolean }>(({ theme, pendingWithoutJobs }) => ({
  backgroundColor:
    theme.palette.mode === 'dark' ? theme.palette.grey[800] : theme.palette.grey[100],
  border: `1px solid ${theme.palette.divider}`,
  borderRadius: theme.spacing(1),
  padding: theme.spacing(1.5, 2),
  gridColumn: 1,
  gridRow: 1,
  minWidth: 0,
  overflowWrap: 'anywhere',
  ...(pendingWithoutJobs && { gridColumn: '1 / -1' }),
  [theme.breakpoints.down('sm')]: {
    padding: theme.spacing(1.5),
  },
  [theme.breakpoints.down(PAYLOAD_STACK_BREAKPOINT)]: {
    ...(pendingWithoutJobs && { paddingRight: theme.spacing(7) }),
  },
}))

const FactList = styled('dl')(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: 'auto minmax(0, 1fr)',
  margin: 0,
  alignItems: 'start',
  '& > dt, & > dd': {
    paddingBottom: theme.spacing(1.25),
  },
  '& > dt:not(:first-of-type), & > dd:not(:first-of-type)': {
    borderTop: `1px solid ${theme.palette.divider}`,
    paddingTop: theme.spacing(1.25),
  },
  '& > dt:last-of-type, & > dd:last-of-type': {
    paddingBottom: 0,
  },
}))

const FactLabel = styled('dt')(({ theme }) => ({
  color: theme.palette.text.secondary,
  fontWeight: 600,
  fontSize: '0.8125rem',
  whiteSpace: 'nowrap',
  paddingRight: theme.spacing(2),
}))

const FactValue = styled('dd')({
  margin: 0,
  minWidth: 0,
})

const PhaseValue = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  alignItems: 'center',
  gap: theme.spacing(1),
}))

const EditAction = styled(Box)(({ theme }) => ({
  marginTop: theme.spacing(1.5),
}))

const JobNote = styled(Typography)(({ theme }) => ({
  color: theme.palette.text.secondary,
  fontSize: '0.75rem',
}))

const PayloadNote = styled('div')({
  fontSize: '0.875rem',
  whiteSpace: 'pre-wrap',
  overflowWrap: 'anywhere',
})

const JobsToggle = styled(Button)(({ theme }) => ({
  justifyContent: 'flex-start',
  marginBottom: theme.spacing(0.75),
  maxWidth: '100%',
  minWidth: 0,
  overflowWrap: 'anywhere',
  padding: 0,
  textTransform: 'none',
  fontWeight: 600,
  color: theme.palette.text.primary,
  whiteSpace: 'normal',
  minHeight: theme.spacing(5.5),
  '&:hover': {
    backgroundColor: 'transparent',
  },
}))

const SectionLabel = styled(Typography)(({ theme }) => ({
  color: theme.palette.text.secondary,
  fontSize: '0.65rem',
  fontWeight: 700,
  letterSpacing: '0.06em',
  textTransform: 'uppercase',
  marginBottom: theme.spacing(0.75),
}))

const FieldLabel = styled(Typography)(({ theme }) => ({
  color: theme.palette.text.secondary,
  display: 'block',
  fontSize: '0.7rem',
  marginBottom: theme.spacing(0.25),
}))

const CauseList = styled(Box)(({ theme }) => ({
  border: `1px solid ${theme.palette.divider}`,
  borderRadius: theme.spacing(1),
  overflow: 'hidden',
}))

const CauseRow = styled(Box, {
  shouldForwardProp: (prop) => prop !== 'highlighted',
})<{ highlighted?: boolean }>(({ theme, highlighted }) => ({
  display: 'grid',
  gridTemplateColumns: 'minmax(0, 1fr) auto',
  gap: theme.spacing(1),
  alignItems: 'center',
  padding: theme.spacing(1),
  overflowWrap: 'anywhere',
  backgroundColor: theme.palette.action.hover,
  outline: highlighted ? `2px solid ${theme.palette.primary.main}` : 'none',
  '& + &': {
    borderTop: `1px solid ${theme.palette.divider}`,
  },
}))

const CauseMeta = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  gap: theme.spacing(1),
  marginTop: theme.spacing(0.5),
}))

const ClearJobs = styled(Box)({
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  height: '100%',
})

const PendingJobsArea = styled(Box)(({ theme }) => ({
  display: 'grid',
  gridColumn: 2,
  gridRow: 1,
  minWidth: 0,
  position: 'relative',
  [theme.breakpoints.down(PAYLOAD_STACK_BREAKPOINT)]: { gridColumn: 1, gridRow: 'auto' },
}))

const PendingJobsContent = styled(Box)({
  gridArea: '1 / 1',
  minWidth: 0,
  zIndex: 2,
})

const ClearJobsIcon = styled(CheckCircle)(({ theme }) => ({
  fontSize: theme.spacing(10),
  color: theme.palette.success.main,
  opacity: 0.35,
}))

const PendingIcon = styled(Schedule)(({ theme }) => ({
  color: theme.palette.text.secondary,
  fontSize: theme.spacing(5),
  opacity: 0.2,
  pointerEvents: 'none',
  gridColumn: 1,
  gridRow: 1,
  alignSelf: 'center',
  justifySelf: 'center',
  zIndex: 1,
}))

const PendingStatusIcon = styled(PendingIcon)(({ theme }) => ({
  gridColumn: 2,
  [theme.breakpoints.down(PAYLOAD_STACK_BREAKPOINT)]: {
    gridColumn: 1,
    justifySelf: 'end',
    marginRight: theme.spacing(1.5),
  },
}))

const PendingJobList = styled('ul')(({ theme }) => ({
  ...theme.typography.body2,
  display: 'grid',
  gap: theme.spacing(0.5),
  listStyle: 'none',
  margin: 0,
  overflowWrap: 'anywhere',
  padding: 0,
  '& a': {
    display: 'inline-block',
    padding: theme.spacing(0.75, 0),
  },
}))

const JobList = styled(Box)(({ theme }) => ({
  border: `1px solid ${theme.palette.divider}`,
  borderRadius: theme.spacing(1),
  listStyle: 'none',
  margin: 0,
  overflow: 'hidden',
  padding: 0,
}))

const JobRow = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexDirection: 'column',
  gap: theme.spacing(1),
  minWidth: 0,
  padding: theme.spacing(1),
  '& + &': {
    borderTop: `1px solid ${theme.palette.divider}`,
  },
}))

const JobHeader = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  alignItems: 'center',
  gap: theme.spacing(0.5, 1),
  minWidth: 0,
}))

const JobHeading = styled(Typography)({
  flex: '1 1 18rem',
  minWidth: 0,
  overflowWrap: 'anywhere',
})

const JobDetails = styled(Box)({
  minWidth: 0,
})

const JobFailure = styled(Typography)({
  fontSize: '0.8125rem',
  overflowWrap: 'anywhere',
  whiteSpace: 'pre-wrap',
})

const CauseRefs = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  gap: theme.spacing(0.5),
}))

const StreakChip = styled(Chip)({
  flexShrink: 0,
})

const PassLine = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexWrap: 'wrap',
  alignItems: 'center',
  gap: theme.spacing(0.75),
  overflowWrap: 'anywhere',
}))

const CompletedJobsArea = styled(Box)({
  minWidth: 0,
})

const causeDomId = (itemKey: string, noteId: string, index: number) =>
  `cause-${slugify(itemKey) || 'payload'}-${index}-${slugify(noteId) || 'cause'}`

const causeLinks = (note: SLOSharedCause) => {
  if (note.links && note.links.length > 0) {
    return note.links
  }
  if (note.url) {
    return [{ label: 'Link', url: note.url }]
  }
  return []
}

const jobsReferencing = (jobs: SLOJob[], noteId: string) =>
  jobs.filter((job) => (job.note_ids ?? []).includes(noteId)).length

interface FailedJobsProps {
  itemKey: string
  jobs: SLOJob[]
  notes: SLOSharedCause[]
  showAllClear: boolean
  highlightedCause: string
  onFocusCause: (domId: string) => void
}

const failedJobsLabel = (count: number) =>
  `${count} blocking ${count === 1 ? 'job' : 'jobs'} failed`

const PendingJobs = ({ jobs, heading }: { jobs: SLOJob[]; heading: string }) => {
  const [jobsOpen, setJobsOpen] = useState(true)
  if (jobs.length === 0) {
    return null
  }
  return (
    <PendingJobsArea>
      <PendingIcon data-testid="ScheduleIcon" aria-hidden="true" />
      <PendingJobsContent>
        <JobsToggle
          aria-expanded={jobsOpen}
          startIcon={jobsOpen ? <ExpandLess /> : <ExpandMore />}
          onClick={() => setJobsOpen((open) => !open)}
        >
          {heading}
        </JobsToggle>
        {jobsOpen && (
          <PendingJobList>
            {jobs.map((job) => (
              <li key={job.name}>
                <Link href={job.url} target="_blank" rel="noopener noreferrer">
                  {job.name}
                </Link>
              </li>
            ))}
          </PendingJobList>
        )}
      </PendingJobsContent>
    </PendingJobsArea>
  )
}

const FailedJobs = ({
  itemKey,
  jobs,
  notes,
  showAllClear,
  highlightedCause,
  onFocusCause,
}: FailedJobsProps) => {
  const causesById = new Map(notes.map((note) => [note.id, note]))
  const [jobsOpen, setJobsOpen] = useState(jobs.length <= 3)
  return (
    <>
      {jobs.length > 0 ? (
        <Box>
          <JobsToggle
            aria-expanded={jobsOpen}
            startIcon={jobsOpen ? <ExpandLess /> : <ExpandMore />}
            onClick={() => setJobsOpen((open) => !open)}
          >
            {jobsOpen ? 'Failed blocking jobs' : failedJobsLabel(jobs.length)}
          </JobsToggle>
          {jobsOpen && (
            <JobList component="ul">
              {jobs.map((job) => {
                const noteIDs = job.note_ids ?? []
                return (
                  <JobRow component="li" key={job.name}>
                    <JobHeader>
                      <JobHeading component="h4" variant="subtitle2">
                        <Link href={job.url} target="_blank" rel="noopener noreferrer">
                          {job.name}
                        </Link>
                      </JobHeading>
                      {job.recurring_count !== undefined && job.recurring_count >= 2 && (
                        <StreakChip
                          size="small"
                          color="warning"
                          label={`${job.recurring_count} Payload Streak`}
                        />
                      )}
                    </JobHeader>
                    {job.notes && (
                      <JobDetails>
                        <FieldLabel>Failure</FieldLabel>
                        <JobFailure>{job.notes}</JobFailure>
                      </JobDetails>
                    )}
                    {(notes.length > 0 || noteIDs.length > 0) && (
                      <JobDetails>
                        {notes.length > 0 && <FieldLabel>Root causes</FieldLabel>}
                        {noteIDs.length > 0 ? (
                          <CauseRefs>
                            {noteIDs.map((noteId) => {
                              const cause = causesById.get(noteId)
                              if (!cause) {
                                return (
                                  <Chip
                                    key={noteId}
                                    size="small"
                                    label={`${noteId} unavailable`}
                                    aria-label={`Root cause ${noteId} unavailable`}
                                  />
                                )
                              }
                              const domId = causeDomId(
                                itemKey,
                                cause.id,
                                notes.findIndex((item) => item.id === cause.id),
                              )
                              return (
                                <Chip
                                  key={noteId}
                                  size="small"
                                  component="button"
                                  type="button"
                                  clickable
                                  label={noteId}
                                  aria-label={`Root cause ${noteId}: ${cause.text}`}
                                  onClick={() => onFocusCause(domId)}
                                />
                              )
                            })}
                          </CauseRefs>
                        ) : (
                          notes.length > 0 && <JobNote>Cause pending</JobNote>
                        )}
                      </JobDetails>
                    )}
                    {job.later_pass && (
                      <PassLine>
                        <Chip size="small" color="success" variant="outlined" label="Later pass" />
                        <JobNote component="span">Passed on {job.later_pass.tag}</JobNote>
                        <Link href={job.later_pass.url} target="_blank" rel="noopener noreferrer">
                          Prow run
                        </Link>
                      </PassLine>
                    )}
                  </JobRow>
                )
              })}
            </JobList>
          )}
        </Box>
      ) : (
        <ClearJobs>
          {showAllClear ? (
            <ClearJobsIcon role="img" aria-label="No failed blocking jobs" />
          ) : (
            <JobNote>No job results recorded</JobNote>
          )}
        </ClearJobs>
      )}
      {notes.length > 0 && (
        <Box marginTop={jobs.length > 0 ? 1.5 : 0}>
          <SectionLabel>Shared root causes</SectionLabel>
          <CauseList>
            {notes.map((note, index) => {
              const domId = causeDomId(itemKey, note.id, index)
              const count = jobsReferencing(jobs, note.id)
              const links = causeLinks(note)
              return (
                <CauseRow
                  key={note.id}
                  id={domId}
                  tabIndex={-1}
                  highlighted={highlightedCause === domId}
                >
                  <div>
                    <Typography component="span" fontWeight={700} fontSize="0.75rem">
                      {note.id}
                    </Typography>
                    <Typography
                      component="span"
                      fontWeight={600}
                      fontSize="0.8125rem"
                      marginLeft={0.75}
                    >
                      {note.text}
                    </Typography>
                    {links.length > 0 && (
                      <CauseMeta>
                        {links.map((link) => (
                          <Link
                            key={`${link.label}-${link.url}`}
                            href={link.url}
                            target="_blank"
                            rel="noopener noreferrer"
                            fontSize="0.75rem"
                          >
                            {link.label}
                          </Link>
                        ))}
                      </CauseMeta>
                    )}
                  </div>
                  <Chip size="small" label={count === 1 ? '1 job' : `${count} jobs`} />
                </CauseRow>
              )
            })}
          </CauseList>
        </Box>
      )}
    </>
  )
}

interface PayloadRowProps {
  row: SLOItem
  highlightedCause: string
  onFocusCause: (domId: string) => void
  onEdit?: () => void
}

const PayloadRow = ({ row, highlightedCause, onFocusCause, onEdit }: PayloadRowProps) => {
  const isPending = row.outcome === OUTCOME_PENDING
  const awaiting = awaitingAnalysis(row)
  const status = payloadTintStatus(row.outcome)
  const note = (row.notes ?? '').trim()
  const verdict = row.details.controller_verdict
  const showAllClear =
    row.outcome === OUTCOME_ACCEPTED &&
    !note &&
    (verdict === undefined || verdict === OUTCOME_ACCEPTED)
  const finished =
    (!isPending || awaiting) && row.details.finished_at
      ? finishedLabel(row.details.finished_at)
      : ''
  const started = isPending && !awaiting ? startedLabel(row.occurred_at) : ''
  const tone: RowTone | undefined = awaiting
    ? 'down'
    : isPending
      ? 'pending'
      : status === 'Down'
        ? 'down'
        : status === 'Healthy'
          ? 'healthy'
          : undefined
  return (
    <PayloadArticle tone={tone} aria-label={row.item_key}>
      <FactPanel pendingWithoutJobs={isPending && row.details.jobs.length === 0}>
        <FactList>
          <FactLabel>Payload</FactLabel>
          <FactValue>
            <div>{row.item_key}</div>
            {row.details.payload_url && (
              <div>
                <Link href={row.details.payload_url} target="_blank" rel="noopener noreferrer">
                  Release controller
                </Link>
              </div>
            )}
            {!isPending && row.details.analysis_url && (
              <div>
                <Link href={row.details.analysis_url} target="_blank" rel="noopener noreferrer">
                  Payload agent
                </Link>
              </div>
            )}
          </FactValue>
          <FactLabel>Phase</FactLabel>
          <FactValue>
            <PhaseValue>
              <Chip
                size="small"
                label={awaiting ? AWAITING_ANALYSIS_LABEL : row.outcome}
                color={awaiting ? 'error' : outcomeChipColor(row.outcome)}
              />
              {started && <JobNote component="span">{started}</JobNote>}
              {finished && <JobNote component="span">{finished}</JobNote>}
            </PhaseValue>
          </FactValue>
          {(row.details.qualifiers ?? []).length > 0 && (
            <>
              <FactLabel>Qualifiers</FactLabel>
              <FactValue>
                <PhaseValue>
                  {(row.details.qualifiers ?? []).map((qualifier) => (
                    <Chip
                      key={qualifier.id}
                      size="small"
                      label={qualifier.name}
                      color={qualifierChipColor(qualifier.state)}
                      component="a"
                      href={qualifier.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      clickable
                      aria-label={`${qualifier.name}: ${qualifier.state}`}
                      data-qualifier-state={qualifier.state}
                    />
                  ))}
                </PhaseValue>
              </FactValue>
            </>
          )}
          {(!isPending || row.links.length > 0) && (
            <>
              <FactLabel>Links</FactLabel>
              <FactValue>
                {row.links.length === 0 && '-'}
                {row.links.map((link) => (
                  <div key={link.ID}>
                    <Link href={link.url} target="_blank" rel="noopener noreferrer">
                      {linkLabel(link)}
                    </Link>
                  </div>
                ))}
              </FactValue>
            </>
          )}
          {!isPending && note !== '' && (
            <>
              <FactLabel>Note</FactLabel>
              <FactValue>
                <PayloadNote>
                  <MarkdownRenderer content={row.notes ?? ''} />
                </PayloadNote>
              </FactValue>
            </>
          )}
        </FactList>
        {onEdit && !isPending && (
          <EditAction>
            <Button variant="outlined" color="primary" size="small" onClick={onEdit}>
              Edit
            </Button>
          </EditAction>
        )}
      </FactPanel>
      {isPending && row.details.jobs.length === 0 && (
        <PendingStatusIcon data-testid="ScheduleIcon" aria-hidden="true" />
      )}
      {isPending ? (
        <PendingJobs
          jobs={row.details.jobs}
          heading={
            awaiting ? 'Failed blocking jobs' : 'Failed blocking jobs with exhausted retries'
          }
        />
      ) : (
        <CompletedJobsArea>
          <FailedJobs
            itemKey={row.item_key}
            jobs={row.details.jobs}
            notes={row.details.shared_causes ?? []}
            showAllClear={showAllClear}
            highlightedCause={highlightedCause}
            onFocusCause={onFocusCause}
          />
        </CompletedJobsArea>
      )}
    </PayloadArticle>
  )
}

export interface PayloadStreamsWorkspaceProps {
  team: string
  workspace: SLOWorkspace
  evaluations: SLOEvaluation[]
  items: SLOItem[]
  canEdit: boolean
  onChanged: () => void
}

const PayloadStreamsWorkspace = ({
  team,
  workspace,
  evaluations,
  items,
  canEdit,
  onChanged,
}: PayloadStreamsWorkspaceProps) => {
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editing, setEditing] = useState<SLOItem | undefined>(undefined)
  const [highlightedCause, setHighlightedCause] = useState('')
  const focusCause = (domId: string) => {
    const node = document.getElementById(domId)
    node?.scrollIntoView({ block: 'nearest' })
    node?.focus()
    setHighlightedCause(domId)
  }
  const editPayload = (row: SLOItem) => {
    setEditing(row)
    setDialogOpen(true)
  }
  const settings = trtPayloadSettings(workspace)
  const result = trtPayloadResult(evaluations[0])
  if (!settings) {
    return null
  }
  const streamEvals = result ? result.streams : []
  const streams = settings.streams

  const controllerGroups = groupStreamsByController(streams)
  const multipleControllers = controllerGroups.length > 1

  return (
    <Box>
      <Header>
        <Typography variant="h6">Payload streams</Typography>
        {canEdit && (
          <Button
            variant="outlined"
            onClick={() => {
              setEditing(undefined)
              setDialogOpen(true)
            }}
          >
            Add payload
          </Button>
        )}
      </Header>
      {controllerGroups.map(({ controller, url, streams: groupStreams }, groupIndex) => (
        <Box key={`${controller}-${groupIndex}`} id={controllerDomId(controller)}>
          {multipleControllers && (
            <Box sx={{ mt: 2, mb: 1 }}>
              {url ? (
                <Link href={url} target="_blank" rel="noopener noreferrer" underline="hover">
                  <Typography variant="subtitle1" fontWeight={600}>
                    {controller}
                  </Typography>
                </Link>
              ) : (
                <Typography variant="subtitle1" fontWeight={600}>
                  {controller}
                </Typography>
              )}
            </Box>
          )}
          {groupStreams.map((stream) => {
            const streamEval = streamEvals.find((item) => item.key === stream.name)
            const { rows, newestCompleted } = streamPayloads(
              items,
              stream.name,
              settings.recent_payloads,
            )
            return (
              <StreamWell
                key={stream.name}
                id={streamDomId(stream.name)}
                elevation={0}
                status={payloadTintStatus(newestCompleted?.outcome)}
              >
                <StreamHead>
                  <Typography fontWeight={600}>{stream.name}</Typography>
                  {streamEval && (
                    <Tooltip title={streamTooltip(streamEval, settings.window)} describeChild arrow>
                      <Chip
                        size="small"
                        tabIndex={0}
                        color={streamEval.met ? 'success' : 'warning'}
                        label={streamEval.met ? 'SLO met' : 'SLO missed'}
                      />
                    </Tooltip>
                  )}
                </StreamHead>
                <PayloadList>
                  {rows.length === 0 && <Typography>No payloads stored</Typography>}
                  {rows.map((row) => (
                    <PayloadRow
                      key={row.item_key}
                      row={row}
                      highlightedCause={highlightedCause}
                      onFocusCause={focusCause}
                      onEdit={canEdit ? () => editPayload(row) : undefined}
                    />
                  ))}
                </PayloadList>
              </StreamWell>
            )
          })}
        </Box>
      ))}
      {canEdit && (
        <UpsertPayloadItemDialog
          key={`${dialogOpen}-${editing?.item_key ?? 'new'}`}
          open={dialogOpen}
          team={team}
          streams={streams.map((stream) => stream.name)}
          items={items}
          item={editing}
          onClose={() => setDialogOpen(false)}
          onSuccess={() => {
            setDialogOpen(false)
            onChanged()
          }}
        />
      )}
    </Box>
  )
}

export default PayloadStreamsWorkspace
