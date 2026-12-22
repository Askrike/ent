import { api } from './api.ts'
import type { Routine } from './types.ts'

export type CardState = 'loading' | 'ready' | 'gone'

const routineListTtlMs = 5000
let routineList: { at: number; routines: Promise<Routine[]> } | null = null
let lastRoutineList: { at: number; routines: Routine[] } | null = null
let seededFrom: Routine[] | null = null

export function seedRoutineList(routines: Routine[] | undefined) {
  if (typeof window === 'undefined' || !routines || routines === seededFrom) return
  seededFrom = routines
  let at = Date.now()
  routineList = { at, routines: Promise.resolve(routines) }
  lastRoutineList = { at, routines }
}

export function knownRoutines() {
  if (!routineList || Date.now() - routineList.at > routineListTtlMs) {
    let at = Date.now()
    let routines = api<Routine[]>('/api/v1/routines').then((list) => list ?? [])
    routineList = { at, routines }
    routines.then(
      (list) => {
        lastRoutineList = { at, routines: list }
      },
      () => {
        routineList = null
      },
    )
  }
  return routineList
}

export function lastKnownRoutine(id: string, madeAt: string | undefined): { routine: Routine | null; state: CardState } | null {
  if (!lastRoutineList) return null
  let found = lastRoutineList.routines.find((candidate) => candidate.id === id)
  if (found) return { routine: found, state: 'ready' }
  return listedBefore(lastRoutineList, madeAt) ? { routine: null, state: 'gone' } : null
}

export function listedBefore(list: { at: number }, time: string | undefined) {
  let made = time ? Date.parse(time) : NaN
  return Number.isFinite(made) && made < list.at - routineListTtlMs
}

