import type { ReactNode } from 'react'

import type { PayloadStreamsWorkspaceProps } from './payload-streams/v1/PayloadStreamsWorkspace'
import PayloadStreamsWorkspace from './payload-streams/v1/PayloadStreamsWorkspace'
import UnknownSLOWorkspace from './unknown/UnknownSLOWorkspace'

export const renderTeamWorkspace = (props: PayloadStreamsWorkspaceProps): ReactNode => {
  const { workspace, items } = props
  if (workspace.kind === 'payload_streams' && workspace.schema_version === 1) {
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
