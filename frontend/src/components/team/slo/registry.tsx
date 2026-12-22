import type { ReactNode } from 'react'

import type { PayloadStreamsWorkspaceProps } from './payload-streams/v1/PayloadStreamsWorkspace'
import PayloadStreamsWorkspace from './payload-streams/v1/PayloadStreamsWorkspace'
import { PAYLOAD_STREAMS_KIND, PAYLOAD_STREAMS_SCHEMA_VERSION } from './payload-streams/v1/result'
import UnknownSLOWorkspace from './unknown/UnknownSLOWorkspace'

export const renderTeamWorkspace = (props: PayloadStreamsWorkspaceProps): ReactNode => {
  const { workspace, items } = props
  if (
    workspace.kind === PAYLOAD_STREAMS_KIND &&
    workspace.schema_version === PAYLOAD_STREAMS_SCHEMA_VERSION
  ) {
    return <PayloadStreamsWorkspace {...props} />
  }
  return (
    <UnknownSLOWorkspace
      kind={workspace.kind}
      schemaVersion={workspace.schema_version}
      itemCount={items.length}
    />
  )
}
