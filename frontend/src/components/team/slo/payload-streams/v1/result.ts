import type { SLOEvaluation, SLOWorkspace } from '../../../../../types'
import { formatAge } from '../../format'

export const PAYLOAD_STREAMS_KIND = 'payload_streams'
export const PAYLOAD_STREAMS_SCHEMA_VERSION = 1
export const PAYLOAD_ACCEPTANCE_SOURCE = 'payload_acceptance'

export interface PayloadStream {
  release_controller: string
  release_controller_url?: string
  name: string
  window?: string
  min_accepted?: number
}

export interface PayloadSettings {
  window: string
  min_accepted: number
  recent_payloads: number
  streams: PayloadStream[]
}

export interface PayloadStreamEval {
  key: string
  release_controller: string
  release_controller_url?: string
  accepted: number
  met: boolean
  last_accepted_at?: string
  window?: string
  target?: { min_accepted: number }
}

export interface PayloadResult {
  window: string
  target: { min_accepted: number }
  streams: PayloadStreamEval[]
}

interface Controllered {
  release_controller: string
  release_controller_url?: string
}

export interface ControllerGroup<T extends Controllered = PayloadStreamEval> {
  controller: string
  url?: string
  streams: T[]
}

export const groupStreamsByController = <T extends Controllered>(
  streams: T[],
): ControllerGroup<T>[] => {
  const map = new Map<string, ControllerGroup<T>>()
  const order: string[] = []
  for (const stream of streams) {
    const key = stream.release_controller
    let group = map.get(key)
    if (!group) {
      group = { controller: key, url: stream.release_controller_url, streams: [] }
      map.set(key, group)
      order.push(key)
    }
    if (!group.url && stream.release_controller_url) {
      group.url = stream.release_controller_url
    }
    group.streams.push(stream)
  }
  return order.map((key) => map.get(key)!)
}

export const streamTooltip = (
  stream: { last_accepted_at?: string; window?: string },
  defaultWindow: string,
): string => {
  const windowHours = parseHours(stream.window || defaultWindow) || parseHours(defaultWindow)
  if (!stream.last_accepted_at) {
    return `Never accepted; expected every ${windowHours}h`
  }
  return `Last accepted ${formatAge(stream.last_accepted_at)} ago; expected every ${windowHours}h`
}

export const payloadSettings = (workspace: SLOWorkspace): PayloadSettings | undefined => {
  if (
    workspace.kind !== PAYLOAD_STREAMS_KIND ||
    workspace.schema_version !== PAYLOAD_STREAMS_SCHEMA_VERSION ||
    !workspace.spec
  ) {
    return undefined
  }
  return workspace.spec as PayloadSettings
}

export const payloadResult = (evaluation?: SLOEvaluation): PayloadResult | undefined => {
  if (!evaluation || evaluation.source !== PAYLOAD_ACCEPTANCE_SOURCE || !evaluation.result) {
    return undefined
  }
  return evaluation.result as PayloadResult
}

export const parseHours = (duration: string): number => {
  const units: Record<string, number> = { h: 1, m: 1 / 60, s: 1 / 3600, ms: 1 / 3_600_000 }
  if (!/^(\d+(?:\.\d+)?(?:h|ms|m|s))+$/.test(duration)) {
    return 0
  }
  let hours = 0
  for (const [, value, unit] of duration.matchAll(/(\d+(?:\.\d+)?)(h|ms|m|s)/g)) {
    hours += parseFloat(value) * units[unit]
  }
  return hours
}

export const worstMiss = (result: PayloadResult): PayloadStreamEval | undefined => {
  const missed = result.streams.filter((stream) => !stream.met)
  if (missed.length === 0) {
    return undefined
  }
  const defaultWindowHours = parseHours(result.window)
  return missed.reduce((worst, stream) => {
    const worstWindow = parseHours(worst.window || result.window) || defaultWindowHours
    const streamWindow = parseHours(stream.window || result.window) || defaultWindowHours
    const worstElapsed = worst.last_accepted_at
      ? (Date.now() - new Date(worst.last_accepted_at).getTime()) / 36e5
      : Infinity
    const streamElapsed = stream.last_accepted_at
      ? (Date.now() - new Date(stream.last_accepted_at).getTime()) / 36e5
      : Infinity
    const worstExcess = worstElapsed - worstWindow
    const streamExcess = streamElapsed - streamWindow
    return streamExcess > worstExcess ? stream : worst
  })
}
