import {
  AccessTime,
  ArrowBack,
  Assignment,
  BugReport,
  Forum,
  History,
  Info,
  Notes,
  Settings,
} from '@mui/icons-material'
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Container,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Paper,
  Snackbar,
  Typography,
  styled,
} from '@mui/material'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router'

import { useAuth } from '../../contexts/AuthContext'
import useIntervalRefresh from '../../hooks/useIntervalRefresh'
import type { Outage, OutageLink, OutageRelationship, TriageNote } from '../../types'
import { deferMountFetch } from '../../utils/deferMountFetch'
import { getOutageEndpoint } from '../../utils/endpoints'
import { formatDuration, formatStatusSeverityText, relativeTime } from '../../utils/helpers'
import { deslugify, slugify } from '../../utils/slugify'
import { getStatusTintStyles } from '../../utils/styles'
import MarkdownRenderer from '../MarkdownRenderer'
import { StatusChip } from '../StatusColors'

import OutageActions from './actions/OutageActions'
import AuditLogModal from './AuditLogModal'
import Field, { FieldBox, FieldLabel } from './OutageDetailsField'
import Section from './OutageDetailsSection'
import OutageLinksSection from './OutageLinksSection'
import OutageRelationshipsSection from './OutageRelationshipsSection'
import TriageNotesSection from './TriageNotesSection'

const StyledContainer = styled(Container)(({ theme }) => ({
  marginTop: theme.spacing(4),
  marginBottom: theme.spacing(4),
}))

const HeaderPaper = styled(Paper)<{
  severity: string
  resolved: boolean
  unconfirmed: boolean
}>(({ theme, severity, resolved, unconfirmed }) => {
  let severityStatus: string
  if (resolved) {
    severityStatus = 'Healthy'
  } else if (unconfirmed) {
    severityStatus = 'Suspected'
  } else {
    severityStatus = severity
  }

  return {
    ...getStatusTintStyles(theme, severityStatus, 2),
    padding: theme.spacing(4),
    marginBottom: theme.spacing(3),
    borderRadius: theme.spacing(2),
    boxShadow: theme.shadows[4],
  }
})

const BackButton = styled(Button)(({ theme }) => ({
  marginBottom: theme.spacing(3),
}))

const PageTitle = styled(Typography)(() => ({
  fontWeight: 600,
  marginBottom: 8,
}))

const ChipSpacer = styled(Box)(({ theme }) => ({
  marginTop: theme.spacing(0.5),
}))

const HeaderChipSx = { fontSize: '0.95rem', fontWeight: 600, height: 32 }

const GridContainer = styled(Box)(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: '1fr',
  gap: theme.spacing(3),
  [theme.breakpoints.up('md')]: {
    gridTemplateColumns: 'repeat(2, 1fr)',
  },
}))

const FullWidthGridItem = styled(Box)(({ theme }) => ({
  gridColumn: '1',
  [theme.breakpoints.up('md')]: {
    gridColumn: '1 / -1',
  },
}))

const SystemGrid = styled(Box)(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: '1fr',
  gap: theme.spacing(2),
  [theme.breakpoints.up('sm')]: {
    gridTemplateColumns: 'repeat(3, 1fr)',
  },
}))

const ConfirmationChipContainer = styled(Box)(({ theme }) => ({
  marginTop: theme.spacing(0.5),
  display: 'flex',
  alignItems: 'center',
  gap: theme.spacing(1),
  flexWrap: 'wrap',
}))

const HeaderContent = styled(Box)(({ theme }) => ({
  display: 'flex',
  justifyContent: 'space-between',
  alignItems: 'flex-start',
  flexWrap: 'wrap',
  gap: theme.spacing(2),
}))

const HeaderTitleBox = styled(Box)(() => ({}))

const ErrorAlert = styled(Alert)(({ theme }) => ({
  marginBottom: theme.spacing(2),
}))

const LoadingContainer = styled(Box)(() => ({
  display: 'flex',
  justifyContent: 'center',
  alignItems: 'center',
  minHeight: '400px',
}))

const TopActionsContainer = styled(Box)(({ theme }) => ({
  display: 'flex',
  justifyContent: 'flex-end',
  alignItems: 'center',
  gap: theme.spacing(2),
  '& button': {
    border: `1px solid ${theme.palette.divider}`,
  },
}))

const ReasonCard = styled(Paper)(({ theme }) => ({
  padding: theme.spacing(2),
  marginBottom: theme.spacing(2),
  borderRadius: theme.spacing(1),
  border: `1px solid ${theme.palette.divider}`,
  '&:last-child': {
    marginBottom: 0,
  },
}))

const ReasonTypeChip = styled(Chip)(({ theme }) => ({
  marginBottom: theme.spacing(1),
  fontWeight: 600,
}))

const ReasonContentBox = styled(Box)(({ theme }) => ({
  marginTop: theme.spacing(1),
  '& > *:not(:last-child)': {
    marginBottom: theme.spacing(1),
  },
}))

const ReasonLabel = styled(Typography)(({ theme }) => ({
  fontWeight: 600,
  color: theme.palette.text.secondary,
  fontSize: '0.875rem',
  marginBottom: theme.spacing(0.5),
}))

const ReasonValue = styled(Typography)(() => ({
  fontFamily: 'monospace',
  fontSize: '0.875rem',
  wordBreak: 'break-word',
}))

const ResultsContainer = styled(Box)(({ theme }) => ({
  maxHeight: '300px',
  overflowY: 'auto',
  padding: theme.spacing(1),
  backgroundColor: theme.palette.mode === 'dark' ? theme.palette.grey[900] : theme.palette.grey[50],
  borderRadius: theme.spacing(0.5),
  border: `1px solid ${theme.palette.divider}`,
}))

const ResultItem = styled(Typography)(({ theme }) => ({
  fontFamily: 'monospace',
  fontSize: '0.8125rem',
  padding: theme.spacing(0.5),
  marginBottom: theme.spacing(0.25),
  wordBreak: 'break-word',
  '&:last-child': {
    marginBottom: 0,
  },
}))

const OutageDetailsPage = () => {
  const navigate = useNavigate()
  const { componentSlug, subComponentSlug, outageId } = useParams<{
    componentSlug: string
    subComponentSlug: string
    outageId: string
  }>()
  const componentName = componentSlug ? deslugify(componentSlug) : ''
  const subComponentName = subComponentSlug ? deslugify(subComponentSlug) : ''
  const [outage, setOutage] = useState<Outage | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [auditLogModalOpen, setAuditLogModalOpen] = useState(false)
  const [snackbarMessage, setSnackbarMessage] = useState<string | null>(null)
  // null = not loaded yet (polling gated).
  const [lastAuditableUpdate, setLastAuditableUpdate] = useState<string | null>(null)
  const [updatesDialogOpen, setUpdatesDialogOpen] = useState(false)
  const [pollingEnabled, setPollingEnabled] = useState(true)
  const watermarkRequestIdRef = useRef(0)
  const lastAuditableUpdateRef = useRef<string | null>(null)
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    lastAuditableUpdateRef.current = lastAuditableUpdate
  }, [lastAuditableUpdate])

  const { user, isComponentAdmin } = useAuth()
  const isAdmin = outage ? isComponentAdmin(outage.component_name) : false
  const currentUser = user?.username ?? ''

  const validationError =
    !componentName || !subComponentName || !outageId
      ? 'Missing component, subcomponent, or outage ID'
      : null
  const [loading, setLoading] = useState(!!(componentName && subComponentName && outageId))

  const fetchLastAuditableUpdate = useCallback(async (): Promise<string | null> => {
    if (!componentName || !subComponentName || !outageId) {
      return null
    }

    try {
      const response = await fetch(
        getOutageEndpoint(componentName, subComponentName, parseInt(outageId, 10)),
      )
      if (!response.ok) {
        return null
      }
      const data: Outage = await response.json()
      return data.last_auditable_update ?? null
    } catch (err) {
      console.warn('Failed to fetch outage for change detection', err)
      return null
    }
  }, [componentName, subComponentName, outageId])

  const refreshAuditWatermark = useCallback(async () => {
    const requestId = ++watermarkRequestIdRef.current
    const watermark = await fetchLastAuditableUpdate()
    if (requestId !== watermarkRequestIdRef.current) {
      return
    }
    if (watermark !== null) {
      setLastAuditableUpdate(watermark)
    }
  }, [fetchLastAuditableUpdate])

  const fetchOutage = useCallback(() => {
    if (!componentName || !subComponentName || !outageId) {
      return
    }

    abortRef.current?.abort()
    const controller = new AbortController()
    abortRef.current = controller

    setLoading(true)
    setError(null)

    fetch(getOutageEndpoint(componentName, subComponentName, parseInt(outageId, 10)), {
      signal: controller.signal,
    })
      .then((outageResponse) => {
        if (!outageResponse.ok) {
          if (outageResponse.status === 404) {
            if (componentName && subComponentName) {
              navigate(`/${slugify(componentName)}/${slugify(subComponentName)}`)
            } else {
              navigate('/')
            }
            return
          }
          throw new Error(`Failed to fetch outage: ${outageResponse.statusText}`)
        }
        return outageResponse.json()
      })
      .then((outageData: Outage | undefined) => {
        if (controller.signal.aborted || !outageData) {
          return
        }
        setOutage(outageData)
        setLastAuditableUpdate(outageData.last_auditable_update ?? null)
      })
      .catch((err) => {
        if (err instanceof DOMException && err.name === 'AbortError') {
          return
        }
        setError(err.message || 'Failed to fetch data')
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setLoading(false)
        }
      })
  }, [componentName, subComponentName, outageId, navigate])

  const checkForRemoteUpdates = useCallback(async () => {
    if (lastAuditableUpdateRef.current === null) {
      return
    }

    // Capture generation so a concurrent local watermark refresh invalidates this check.
    const requestId = watermarkRequestIdRef.current
    const newest = await fetchLastAuditableUpdate()
    if (requestId !== watermarkRequestIdRef.current) {
      return
    }
    if (newest !== null && newest !== lastAuditableUpdateRef.current) {
      setUpdatesDialogOpen(true)
    }
  }, [fetchLastAuditableUpdate])

  useEffect(() => {
    if (!componentName || !subComponentName || !outageId) {
      return
    }

    const cancel = deferMountFetch(() => {
      setPollingEnabled(true)
      setUpdatesDialogOpen(false)
      setLastAuditableUpdate(null)
      fetchOutage()
    })
    return () => {
      cancel()
      abortRef.current?.abort()
      watermarkRequestIdRef.current += 1
    }
  }, [componentName, subComponentName, outageId, fetchOutage])

  useIntervalRefresh(
    () => {
      void checkForRemoteUpdates()
    },
    undefined,
    pollingEnabled && !updatesDialogOpen && lastAuditableUpdate !== null,
  )

  const handleRefreshFromRemote = () => {
    setUpdatesDialogOpen(false)
    fetchOutage()
  }

  const handleDismissRemoteUpdates = () => {
    setUpdatesDialogOpen(false)
    // Intentional: dismiss stops change-detection for this page session only.
    setPollingEnabled(false)
  }

  const handleNoteAdded = (note: TriageNote) => {
    setOutage((prev) => {
      if (!prev) return prev
      return { ...prev, triage_notes: [...(prev.triage_notes ?? []), note] }
    })
    void refreshAuditWatermark()
  }

  const handleNoteUpdated = (note: TriageNote) => {
    setOutage((prev) => {
      if (!prev) return prev
      return {
        ...prev,
        triage_notes: (prev.triage_notes ?? []).map((n) => (n.ID === note.ID ? note : n)),
      }
    })
    void refreshAuditWatermark()
  }

  const handleNoteDeleted = (noteId: number) => {
    setOutage((prev) => {
      if (!prev) return prev
      return { ...prev, triage_notes: (prev.triage_notes ?? []).filter((n) => n.ID !== noteId) }
    })
    void refreshAuditWatermark()
  }

  const handleLinkAdded = (link: OutageLink) => {
    setOutage((prev) => {
      if (!prev) return prev
      return { ...prev, links: [...(prev.links ?? []), link] }
    })
    void refreshAuditWatermark()
  }

  const handleLinkUpdated = (link: OutageLink) => {
    setOutage((prev) => {
      if (!prev) return prev
      return { ...prev, links: (prev.links ?? []).map((l) => (l.ID === link.ID ? link : l)) }
    })
    void refreshAuditWatermark()
  }

  const handleLinkDeleted = (linkId: number) => {
    setOutage((prev) => {
      if (!prev) return prev
      return { ...prev, links: (prev.links ?? []).filter((l) => l.ID !== linkId) }
    })
    void refreshAuditWatermark()
  }

  const handleRelationshipAdded = (rel: OutageRelationship) => {
    setOutage((prev) => {
      if (!prev) return prev
      return { ...prev, relationships: [...(prev.relationships ?? []), rel] }
    })
    void refreshAuditWatermark()
  }

  const handleRelationshipDeleted = (relId: number) => {
    setOutage((prev) => {
      if (!prev) return prev
      return {
        ...prev,
        relationships: (prev.relationships ?? []).filter((r) => r.ID !== relId),
      }
    })
    void refreshAuditWatermark()
  }

  const formatDateTime = (dateString: string) => {
    const date = new Date(dateString)
    return `${date.toLocaleString()} (${relativeTime(date, new Date())})`
  }

  const formatNullableDateTime = (nullableTime: { Time: string; Valid: boolean }) => {
    if (!nullableTime.Valid) {
      return 'Not set'
    }
    return formatDateTime(nullableTime.Time)
  }

  const handleBack = () => {
    if (componentSlug && subComponentSlug) {
      navigate(`/${componentSlug}/${subComponentSlug}`)
    } else {
      navigate('/')
    }
  }

  const isResolved = () => {
    if (!outage?.end_time.Valid) {
      return false
    }
    const endTime = new Date(outage.end_time.Time)
    const now = new Date()
    return endTime < now
  }

  const getBackButtonLabel = () => {
    if (outage) {
      return `${deslugify(outage.component_name)} / ${deslugify(outage.sub_component_name)} Outages`
    }
    return 'Go Back'
  }

  const formatResults = (results: string): string[] => {
    if (!results) return ['']
    const items = results
      .split(',')
      .map((item) => item.trim())
      .filter((item) => item.length > 0)
    return items.length > 0 ? items : [results]
  }

  if (loading) {
    return (
      <StyledContainer maxWidth="lg">
        <LoadingContainer>
          <CircularProgress />
        </LoadingContainer>
      </StyledContainer>
    )
  }

  if (validationError || error || !outage) {
    return (
      <StyledContainer maxWidth="lg">
        <ErrorAlert severity="error">{validationError || error || 'Outage not found'}</ErrorAlert>
        <BackButton onClick={handleBack} variant="contained" startIcon={<ArrowBack />}>
          {getBackButtonLabel()}
        </BackButton>
      </StyledContainer>
    )
  }

  return (
    <StyledContainer maxWidth="lg">
      <Box display="flex" justifyContent="space-between" alignItems="flex-start" marginBottom={3}>
        <BackButton onClick={handleBack} variant="outlined" startIcon={<ArrowBack />}>
          {getBackButtonLabel()}
        </BackButton>
        <TopActionsContainer data-tour="outage-detail-actions">
          {outage && (
            <>
              <OutageActions outage={outage} onSuccess={fetchOutage} onError={setError} />
              <Button
                variant="outlined"
                size="small"
                startIcon={<History />}
                onClick={() => setAuditLogModalOpen(true)}
              >
                Audit Logs
              </Button>
            </>
          )}
        </TopActionsContainer>
      </Box>

      <HeaderPaper
        severity={outage.severity}
        resolved={isResolved()}
        unconfirmed={!outage.confirmed_at.Valid}
        elevation={2}
        data-tour="outage-detail-header"
      >
        <HeaderContent>
          <HeaderTitleBox>
            <PageTitle variant="h4">Outage Details</PageTitle>
            <Typography variant="body1" color="text.secondary">
              {deslugify(outage.component_name)} / {deslugify(outage.sub_component_name)}
            </Typography>
          </HeaderTitleBox>
          {isResolved() ? (
            <StatusChip label="Resolved" status="Healthy" variant="filled" sx={HeaderChipSx} />
          ) : (
            <StatusChip
              label={formatStatusSeverityText(outage.severity)}
              status={outage.severity}
              variant="filled"
              sx={HeaderChipSx}
            />
          )}
        </HeaderContent>
      </HeaderPaper>

      <GridContainer>
        <FullWidthGridItem>
          <Section icon={<Info />} title="Basic Information">
            <Field label="Component" value={deslugify(outage.component_name)} />
            <Field label="Sub-Component" value={deslugify(outage.sub_component_name)} />
            <FieldBox>
              <FieldLabel variant="caption" color="text.secondary">
                Severity
              </FieldLabel>
              <ChipSpacer>
                <StatusChip
                  label={formatStatusSeverityText(outage.severity)}
                  status={outage.severity}
                  variant="filled"
                  size="small"
                />
              </ChipSpacer>
            </FieldBox>
            {outage.description && (
              <FieldBox>
                <FieldLabel variant="caption" color="text.secondary">
                  Description
                </FieldLabel>
                <MarkdownRenderer content={outage.description} />
              </FieldBox>
            )}
          </Section>
        </FullWidthGridItem>

        <Section icon={<AccessTime />} title="Timing Information">
          <Field label="Start Time" value={formatDateTime(outage.start_time)} />
          <Field label="End Time" value={formatNullableDateTime(outage.end_time)} />
          <Field
            label="Duration"
            value={formatDuration(outage.start_time, outage.end_time)}
            valueVariant="primary"
          />
        </Section>

        <Section icon={<Assignment />} title="Additional Information">
          <Field label="Created By" value={outage.created_by} />
          <Field label="Discovered From" value={outage.discovered_from} />
          <FieldBox>
            <FieldLabel variant="caption" color="text.secondary">
              Confirmed
            </FieldLabel>
            <ConfirmationChipContainer>
              {outage.confirmed_at.Valid ? (
                <StatusChip label="Yes" status="Healthy" variant="filled" size="small" />
              ) : (
                <Chip label="No" color="default" size="small" />
              )}
              {outage.confirmed_at.Valid && (
                <Typography variant="body2" color="text.secondary">
                  {formatDateTime(outage.confirmed_at.Time)}
                </Typography>
              )}
            </ConfirmationChipContainer>
          </FieldBox>
        </Section>

        <FullWidthGridItem>
          <Section icon={<Notes />} title="Triage Notes">
            <TriageNotesSection
              notes={outage.triage_notes ?? []}
              isAdmin={isAdmin}
              currentUser={currentUser}
              componentName={componentName}
              subComponentName={subComponentName}
              outageId={outage.ID}
              onNoteAdded={handleNoteAdded}
              onNoteUpdated={handleNoteUpdated}
              onNoteDeleted={handleNoteDeleted}
              onDeleteSuccess={setSnackbarMessage}
            />
          </Section>
        </FullWidthGridItem>

        <FullWidthGridItem>
          <OutageLinksSection
            links={outage.links ?? []}
            isAdmin={isAdmin}
            componentName={componentName}
            subComponentName={subComponentName}
            outageId={outage.ID}
            onLinkAdded={handleLinkAdded}
            onLinkUpdated={handleLinkUpdated}
            onLinkDeleted={handleLinkDeleted}
            onDeleteSuccess={setSnackbarMessage}
          />
        </FullWidthGridItem>

        <FullWidthGridItem>
          <OutageRelationshipsSection
            relationships={outage.relationships ?? []}
            isAdmin={isAdmin}
            componentName={componentName}
            subComponentName={subComponentName}
            outageId={outage.ID}
            onRelationshipAdded={handleRelationshipAdded}
            onRelationshipDeleted={handleRelationshipDeleted}
            onDeleteSuccess={setSnackbarMessage}
          />
        </FullWidthGridItem>

        {outage.reasons && outage.reasons.length > 0 && (
          <FullWidthGridItem>
            <Section icon={<BugReport />} title="Automated Monitoring Failures">
              {outage.reasons.map((reason) => (
                <ReasonCard key={reason.ID} elevation={0}>
                  <ReasonTypeChip
                    label={reason.type}
                    color="primary"
                    size="small"
                    variant="outlined"
                  />
                  <ReasonContentBox>
                    <Box>
                      <ReasonLabel variant="caption">Health Check</ReasonLabel>
                      <ReasonValue variant="body2">{reason.check}</ReasonValue>
                    </Box>
                    <Box>
                      <ReasonLabel variant="caption">First Reported</ReasonLabel>
                      <ReasonValue variant="body2">
                        <time dateTime={reason.CreatedAt}>{formatDateTime(reason.CreatedAt)}</time>
                      </ReasonValue>
                    </Box>
                    <Box>
                      <ReasonLabel variant="caption">Failure Results</ReasonLabel>
                      <ResultsContainer>
                        {formatResults(reason.results).map((item, index) => (
                          <ResultItem key={index} variant="body2">
                            {item}
                          </ResultItem>
                        ))}
                      </ResultsContainer>
                    </Box>
                  </ReasonContentBox>
                </ReasonCard>
              ))}
            </Section>
          </FullWidthGridItem>
        )}

        {outage.slack_threads && outage.slack_threads.length > 0 && (
          <Section icon={<Forum />} title="Automated Slack Reporting">
            {outage.slack_threads.map((thread) => (
              <FieldBox key={thread.channel}>
                <FieldLabel variant="caption" color="text.secondary">
                  {thread.channel}
                </FieldLabel>
                <Box>
                  <Button
                    variant="outlined"
                    size="small"
                    href={thread.thread_url}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    View Thread
                  </Button>
                </Box>
              </FieldBox>
            ))}
          </Section>
        )}

        <FullWidthGridItem>
          <Section icon={<Settings />} title="System Information">
            <SystemGrid>
              <Field label="Outage ID" value={outage.ID} valueVariant="monospace" />
              <Field label="Created At" value={formatDateTime(outage.CreatedAt)} />
              <Field label="Updated At" value={formatDateTime(outage.UpdatedAt)} />
            </SystemGrid>
          </Section>
        </FullWidthGridItem>
      </GridContainer>

      {outage && (
        <AuditLogModal
          open={auditLogModalOpen}
          onClose={() => setAuditLogModalOpen(false)}
          componentName={deslugify(outage.component_name)}
          subComponentName={deslugify(outage.sub_component_name)}
          outageId={outage.ID}
        />
      )}

      <Snackbar
        open={snackbarMessage !== null}
        autoHideDuration={4000}
        onClose={() => setSnackbarMessage(null)}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
      >
        <Alert severity="success" onClose={() => setSnackbarMessage(null)} sx={{ width: '100%' }}>
          {snackbarMessage}
        </Alert>
      </Snackbar>

      <Dialog open={updatesDialogOpen} onClose={handleDismissRemoteUpdates}>
        <DialogTitle>Outage updated</DialogTitle>
        <DialogContent>
          <DialogContentText>
            This outage has been updated. Refresh to see the latest changes.
          </DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button onClick={handleDismissRemoteUpdates}>Dismiss</Button>
          <Button onClick={handleRefreshFromRemote} variant="contained" autoFocus>
            Refresh
          </Button>
        </DialogActions>
      </Dialog>
    </StyledContainer>
  )
}

export default OutageDetailsPage
