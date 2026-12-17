import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

import { newTranscriptState, reduceTranscript, terminalQueue, type TranscriptState } from '../app/actions/public/session-state.ts'
import type { SessionEvent } from '../app/actions/public/types.ts'

const quietMs = 2000

interface Totals {
  transcripts: number
  events: number
  turns: number
  queued: number
  dequeued: number
  absorbed: number
  removed: number
  unmatched: number
  quietChecks: number
  upNextWithoutTurn: number
  dequeuedWithoutPrompt: number
  oldModelClearedQueue: number
  endedWithTurnOpen: number
  failures: string[]
}

function check(name: string, events: SessionEvent[], totals: Totals) {
  let state: TranscriptState = newTranscriptState()
  let awaitingPrompt = 0
  let oldQueue = 0
  for (let index = 0; index < events.length; index++) {
    let event = events[index]
    reduceTranscript(state, event)
    if (event.kind === 'queued') {
      totals.queued++
      oldQueue++
    }
    if (event.kind === 'dequeued') {
      totals.dequeued++
      awaitingPrompt++
      oldQueue = Math.max(0, oldQueue - 1)
    }
    if (event.kind === 'unqueued') oldQueue = Math.max(0, oldQueue - 1)
    if (awaitingPrompt > 0 && (event.kind === 'user' || event.kind === 'assistant' || event.kind === 'tool_use' || (event.kind === 'notice' && event.text === 'Background task finished'))) awaitingPrompt = 0
    if (event.kind === 'notice' && event.text === 'Interrupted' && oldQueue > 0) {
      totals.oldModelClearedQueue++
      oldQueue = 0
    }
    if (event.kind === 'turn_end' && awaitingPrompt > 0 && !state.turnOpen) {
      totals.dequeuedWithoutPrompt++
      totals.failures.push(`${name}: a dequeued message never became a turn (event ${index})`)
      awaitingPrompt = 0
    }
    let next = events[index + 1]
    let quiet = !next || Date.parse(next.time) - Date.parse(event.time) >= quietMs
    if (!quiet) continue
    totals.quietChecks++
    if (!state.turnOpen && terminalQueue(state).length > 0) {
      totals.upNextWithoutTurn++
      totals.failures.push(`${name}: Up next shown with no open turn (event ${index}, ${terminalQueue(state).length} waiting)`)
    }
  }
  totals.events += events.length
  totals.turns += state.turns
  totals.absorbed += state.absorbed
  totals.removed += state.removed
  totals.unmatched += state.unmatched
  if (state.turnOpen) totals.endedWithTurnOpen++
  if (state.unmatched > 0) totals.failures.push(`${name}: ${state.unmatched} queue operations matched nothing in Claude Code's queue`)
}

function main() {
  let dir = process.argv[2]
  if (!dir) {
    console.error('usage: node --import remix/node-tsx scripts/replay-sessions.ts <folder of exported .ndjson event files>')
    process.exit(2)
  }
  let totals: Totals = {
    transcripts: 0,
    events: 0,
    turns: 0,
    queued: 0,
    dequeued: 0,
    absorbed: 0,
    removed: 0,
    unmatched: 0,
    quietChecks: 0,
    upNextWithoutTurn: 0,
    dequeuedWithoutPrompt: 0,
    oldModelClearedQueue: 0,
    endedWithTurnOpen: 0,
    failures: [],
  }
  for (let file of readdirSync(dir).filter((name) => name.endsWith('.ndjson')).sort()) {
    let events = readFileSync(join(dir, file), 'utf8')
      .split('\n')
      .filter(Boolean)
      .map((line) => JSON.parse(line) as SessionEvent)
    totals.transcripts++
    check(file, events, totals)
  }
  let { failures, ...numbers } = totals
  console.log(JSON.stringify(numbers, null, 2))
  for (let failure of failures.slice(0, 40)) console.log(failure)
  if (failures.length > 0) process.exit(1)
}

main()
