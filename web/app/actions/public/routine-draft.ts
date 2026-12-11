import { defaultPolicy, wallTimeInZone, zonedWallTimeToISO } from './routine-format.ts'
import type { PlaceKind, Policy, Routine, RoutineAction, RoutineInput, RoutineTriggerInput, TriggerKind } from './types.ts'

export interface DraftTrigger {
  key: string
  id?: string
  kind: TriggerKind
  at: string
  cron: string
  every: string
  describe?: string
  nextFireAt?: string
}

export interface RoutineDraft {
  name: string
  prompt: string
  triggers: DraftTrigger[]
  action: RoutineAction
  sessionSandbox: string
  sessionId: string
  placeKind: PlaceKind
  placeSandbox: string
  placeTemplate: string
  cwd: string
  model: string
  policy: Policy
}

let draftKeys = 0

export function newDraftTrigger(kind: TriggerKind, now: number, zone: string): DraftTrigger {
  let inAnHour = new Date(Math.ceil((now + 3_600_000) / 900_000) * 900_000).toISOString()
  return { key: `new-${++draftKeys}`, kind, at: wallTimeInZone(inAnHour, zone), cron: '0 9 * * 1-5', every: '2h' }
}

export function emptyDraft(now: number, zone: string): RoutineDraft {
  return {
    name: '',
    prompt: '',
    triggers: [newDraftTrigger('cron', now, zone)],
    action: 'start',
    sessionSandbox: '',
    sessionId: '',
    placeKind: 'sandbox',
    placeSandbox: '',
    placeTemplate: '',
    cwd: '',
    model: '',
    policy: { ...defaultPolicy },
  }
}

export function draftFromRoutine(routine: Routine, zone: string): RoutineDraft {
  return {
    name: routine.name,
    prompt: routine.prompt,
    triggers: (routine.triggers ?? []).map((trigger) => ({
      key: trigger.id,
      id: trigger.id,
      kind: trigger.kind,
      at: trigger.at ? wallTimeInZone(trigger.at, zone) : '',
      cron: trigger.cron ?? '',
      every: trigger.every ?? '',
      describe: trigger.describe,
      nextFireAt: trigger.nextFireAt,
    })),
    action: routine.action,
    sessionSandbox: routine.session?.sandboxName ?? '',
    sessionId: routine.session?.claudeId ?? '',
    placeKind: routine.place?.kind ?? 'sandbox',
    placeSandbox: routine.place?.kind !== 'template' ? (routine.placeName || routine.place?.sandbox || '') : '',
    placeTemplate: routine.place?.kind === 'template' ? (routine.placeName || routine.place?.template || '') : '',
    cwd: routine.sessionOpts?.cwd ?? '',
    model: routine.sessionOpts?.model ?? '',
    policy: { ...defaultPolicy, ...routine.policy },
  }
}

export function triggerInput(trigger: DraftTrigger, zone: string): RoutineTriggerInput & { id?: string } {
  let base = trigger.id ? { id: trigger.id } : {}
  if (trigger.kind === 'once') return { ...base, kind: 'once', at: zonedWallTimeToISO(trigger.at, zone) ?? trigger.at }
  if (trigger.kind === 'cron') return { ...base, kind: 'cron', cron: trigger.cron.trim() }
  if (trigger.kind === 'interval') return { ...base, kind: 'interval', every: trigger.every.trim() }
  return { ...base, kind: 'webhook' }
}

export function draftProblem(draft: RoutineDraft) {
  if (!draft.prompt.trim()) return 'Write what Claude should do.'
  for (let trigger of draft.triggers) {
    if (trigger.kind === 'once' && !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(trigger.at)) return 'Pick a date and time for the one-time run.'
    if (trigger.kind === 'cron' && trigger.cron.trim().split(/\s+/).length !== 5) return 'A schedule needs five cron fields, like 0 9 * * 1-5.'
    if (trigger.kind === 'interval' && !/^(\d+(d|h|m))+$/.test(trigger.every.trim())) return 'Write the interval like 30m, 2h or 1d.'
  }
  if (draft.action === 'message' && (!draft.sessionSandbox || !draft.sessionId)) return 'Pick the session to message.'
  if (draft.action === 'start' && draft.placeKind === 'template' && !draft.placeTemplate) return 'Pick a template.'
  if (draft.action === 'start' && draft.placeKind !== 'template' && !draft.placeSandbox) return 'Pick a sandbox.'
  return null
}

export function draftToInput(draft: RoutineDraft, zone: string): RoutineInput {
  let input: RoutineInput = {
    prompt: draft.prompt,
    action: draft.action,
    triggers: draft.triggers.map((trigger) => triggerInput(trigger, zone)),
    policy: draft.policy,
    timezone: zone,
  }
  if (draft.name.trim()) input.name = draft.name.trim()
  if (draft.action === 'message') {
    input.session = { sandboxName: draft.sessionSandbox, claudeId: draft.sessionId }
  } else {
    input.place =
      draft.placeKind === 'template' ? { kind: 'template', template: draft.placeTemplate } : { kind: draft.placeKind, sandbox: draft.placeSandbox }
    input.sessionOpts = { cwd: draft.cwd.trim() || undefined, model: draft.model || undefined }
  }
  return input
}
