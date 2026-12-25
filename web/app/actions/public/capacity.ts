import { cliQuote, formatMemory } from './format.ts'
import type { Sandbox, Size, Worker } from './types.ts'

export const defaultGroup = 'default'
export const groupPrefix = 'group:'

export function workerGroups(workers: Pick<Worker, 'group'>[]) {
  let groups = [...new Set(workers.map((worker) => worker.group))]
  return groups.sort((a, b) => (a === defaultGroup ? -1 : b === defaultGroup ? 1 : a.localeCompare(b)))
}
export const nearlyFullMemoryMB = 4096
export const minimumSize = { cpus: 1, memoryMB: 1024, diskGB: 20 }
export const maximumCpus = 64

type Capacity = Pick<Worker, 'info' | 'allocMemoryMB' | 'reservedMemoryMB'> & Partial<Pick<Worker, 'stats' | 'diskGrowthMB'>>

export const reservedDiskGB = 5
export const diskOvercommit = 2

export function freeDiskGB(worker: Capacity) {
  if (!worker.stats || worker.diskGrowthMB === undefined) return Infinity
  let usable = worker.stats.diskFreeGB - (worker.info.reservedDiskGB || reservedDiskGB)
  if (usable <= 0) return 0
  return Math.max(0, Math.min(usable, Math.floor((usable * 1024 * diskOvercommit - worker.diskGrowthMB) / 1024)))
}

function mostFreeDiskGB(workers: Capacity[]) {
  return workers.reduce((most, worker) => Math.max(most, freeDiskGB(worker)), 0)
}

export function freeMemoryMB(worker: Capacity) {
  return Math.max(0, worker.info.memoryMB - worker.reservedMemoryMB - worker.allocMemoryMB)
}

export function formatFreeMemory(megabytes: number) {
  return `${(Math.max(0, megabytes) / 1024).toFixed(1)} GB`
}

export function mostFreeMemoryMB(workers: Capacity[]) {
  return workers.reduce((most, worker) => Math.max(most, freeMemoryMB(worker)), 0)
}

export type NewSandboxRoom = 'room' | 'disk' | 'memory' | 'both' | 'no workers'

export function newSandboxRoom(workers: (Capacity & Pick<Worker, 'connected' | 'schedulable'>)[]): NewSandboxRoom {
  let online = workers.filter((worker) => worker.connected && worker.schedulable)
  if (online.length === 0) return 'no workers'
  let memoryShort = (worker: Capacity) => freeMemoryMB(worker) < minimumSize.memoryMB
  let diskShort = (worker: Capacity) => freeDiskGB(worker) < minimumSize.diskGB
  if (online.some((worker) => !memoryShort(worker) && !diskShort(worker))) return 'room'
  if (online.every((worker) => diskShort(worker) && !memoryShort(worker))) return 'disk'
  if (online.every((worker) => memoryShort(worker) && !diskShort(worker))) return 'memory'
  return 'both'
}

export function overcommit(allocated: number, threads: number) {
  if (threads <= 0 || allocated <= threads) return null
  return Math.round((allocated / threads) * 10) / 10
}

export type QuotaRoom = { cpus: number; memoryMB: number; diskGB: number }

export function quotaRoom(quota: QuotaRoom, usage: QuotaRoom): QuotaRoom {
  let left = (limit: number, used: number) => (limit > 0 ? Math.max(0, limit - used) : Infinity)
  return { cpus: left(quota.cpus, usage.cpus), memoryMB: left(quota.memoryMB, usage.memoryMB), diskGB: left(quota.diskGB, usage.diskGB) }
}

export function quotaProblem(size: QuotaRoom, room: QuotaRoom | null | undefined) {
  if (!room) return null
  if (size.cpus > room.cpus) return `Over your limit: ${room.cpus} vCPU left`
  if (size.memoryMB > room.memoryMB) return `Over your limit: ${formatMemory(room.memoryMB)} memory left`
  if (size.diskGB > room.diskGB) return `Over your limit: ${room.diskGB} GB disk left`
  return null
}

function diskShortOn(memoryMB: number, diskGB: number, workers: Capacity[]) {
  let roomy = workers.filter((worker) => freeMemoryMB(worker) >= memoryMB)
  if (diskGB <= 0 || roomy.length === 0 || roomy.some((worker) => freeDiskGB(worker) >= diskGB)) return null
  return roomy
}

function diskRoomAdvice(short: Capacity[]) {
  let growthHeld = short.some((worker) => (worker.diskGrowthMB ?? 0) > 0)
  return growthHeld ? 'stop a sandbox you are not using or delete one you no longer need to make room.' : 'delete a sandbox you no longer need to make room.'
}

function capitalized(text: string) {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function fitProblem(memoryMB: number, workers: Capacity[], diskGB = 0) {
  if (workers.length === 0) return null
  let free = mostFreeMemoryMB(workers)
  if (free < memoryMB) {
    let freeDisk = mostFreeDiskGB(workers)
    if (freeDisk < diskGB) return `Needs ${formatMemory(memoryMB)} memory and ${diskGB} GB disk, ${formatFreeMemory(free)} and ${freeDisk} GB free`
    return `Needs ${formatMemory(memoryMB)} memory, ${formatFreeMemory(free)} free`
  }
  let short = diskShortOn(memoryMB, diskGB, workers)
  return short ? `Needs ${diskGB} GB disk, ${mostFreeDiskGB(short)} GB free` : null
}

export function smallestSizeProblem(workers: Capacity[]) {
  return fitProblem(minimumSize.memoryMB, workers, minimumSize.diskGB)
}

function nothingFitsAdvice(workers: Capacity[]) {
  let freeMemory = mostFreeMemoryMB(workers)
  let freeDisk = mostFreeDiskGB(workers)
  let free = Number.isFinite(freeDisk) ? `${formatFreeMemory(freeMemory)} memory and ${freeDisk} GB disk` : `${formatFreeMemory(freeMemory)} memory`
  let advice = freeDisk < minimumSize.diskGB ? diskRoomAdvice(workers) : 'stop a sandbox you are not using to make room.'
  return `No sandbox fits right now, of any size (${free} free at most). ${capitalized(advice)}`
}

export function fitAdvice(memoryMB: number, workers: Capacity[], diskGB = 0, smallestDiskGB = minimumSize.diskGB) {
  if (!fitProblem(memoryMB, workers, diskGB)) return null
  if (smallestSizeProblem(workers)) return nothingFitsAdvice(workers)
  let short = diskShortOn(memoryMB, diskGB, workers)
  if (short) {
    let most = mostFreeDiskGB(short)
    let next = most >= Math.max(minimumSize.diskGB, smallestDiskGB) ? 'Pick a smaller disk, or ' : ''
    return `There isn’t ${diskGB} GB of disk free right now (${most} GB at most). ${capitalized(next + diskRoomAdvice(short))}`
  }
  let freeDisk = mostFreeDiskGB(workers)
  if (freeDisk < diskGB) {
    return `No worker has ${formatMemory(memoryMB)} of memory and ${diskGB} GB of disk free right now (${formatFreeMemory(mostFreeMemoryMB(workers))} and ${freeDisk} GB at most). ${capitalized(diskRoomAdvice(workers))}`
  }
  return `No worker has ${formatMemory(memoryMB)} of memory free right now (${formatFreeMemory(mostFreeMemoryMB(workers))} at most). Stop a sandbox you are not using to make room.`
}

export function memberNoRoom(smallerFits: boolean, running: boolean) {
  if (smallerFits) {
    return running
      ? 'There’s no room for a sandbox this size right now. Stop a sandbox you aren’t using, pick a smaller size, or try again in a few minutes.'
      : 'There’s no room for a sandbox this size right now. Pick a smaller size, or try again in a few minutes.'
  }
  return running
    ? 'There’s no room for a new sandbox right now, whatever its size. Stop a sandbox you aren’t using, or try again in a few minutes.'
    : 'There’s no room for a new sandbox right now. Try again in a few minutes.'
}

export const defaultSizeName = 'medium'

export function serverDefaultSize(sizes: Pick<Size, 'name' | 'default'>[]) {
  let marked = sizes.find((option) => option.default)
  if (marked) return marked.name
  return sizes.some((option) => option.name === defaultSizeName) ? defaultSizeName : (sizes[0]?.name ?? defaultSizeName)
}

export function preferredSize(
  sizes: Pick<Size, 'name' | 'cpus' | 'memoryMB' | 'diskGB' | 'default'>[],
  workers: Capacity[],
  room?: QuotaRoom | null,
  customSizes = true,
) {
  let fallback = serverDefaultSize(sizes)
  if (workers.length === 0 && !room) return fallback
  let fitting = sizes.filter((option) => !quotaProblem(option, room) && (workers.length === 0 || !fitProblem(option.memoryMB, workers, option.diskGB)))
  if (fitting.some((option) => option.name === fallback)) return fallback
  if (fitting.length === 0) {
    let smallest = sizes.reduce<(typeof sizes)[number] | undefined>((least, option) => (!least || option.memoryMB < least.memoryMB ? option : least), undefined)
    let customFits = !quotaProblem(minimumSize, room) && (workers.length === 0 || !fitProblem(minimumSize.memoryMB, workers, minimumSize.diskGB))
    if (!customSizes) return smallest?.name ?? fallback
    return customFits || !smallest ? 'custom' : smallest.name
  }
  return fitting.reduce((largest, option) => (option.memoryMB > largest.memoryMB ? option : largest)).name
}

export function fittingCustomSize(workers: Capacity[], room?: QuotaRoom | null, wanted?: QuotaRoom) {
  let free = Math.min(workers.length === 0 ? Infinity : mostFreeMemoryMB(workers), room?.memoryMB ?? Infinity)
  let memoryMB = Math.max(minimumSize.memoryMB, Math.min(wanted?.memoryMB ?? 2048, Math.floor(free / 512) * 512))
  if (!wanted) return { cpus: minimumSize.cpus, memoryMB, diskGB: minimumSize.diskGB }
  let roomy = workers.filter((worker) => freeMemoryMB(worker) >= memoryMB)
  let freeDisk = roomy.length === 0 ? Infinity : mostFreeDiskGB(roomy)
  return {
    cpus: Math.max(minimumSize.cpus, Math.min(wanted.cpus, room?.cpus ?? Infinity)),
    memoryMB,
    diskGB: Math.max(minimumSize.diskGB, Math.min(wanted.diskGB, room?.diskGB ?? Infinity, freeDisk)),
  }
}

export function customSizeProblem(size: { cpus: number; memoryMB: number; diskGB: number }) {
  if (!Number.isInteger(size.cpus) || size.cpus < minimumSize.cpus || size.cpus > maximumCpus) return `vCPUs must be a whole number from ${minimumSize.cpus} to ${maximumCpus}.`
  if (!Number.isFinite(size.memoryMB) || size.memoryMB < minimumSize.memoryMB) return 'Memory must be at least 1 GB.'
  if (!Number.isInteger(size.diskGB) || size.diskGB < minimumSize.diskGB) return `Disk must be a whole number of at least ${minimumSize.diskGB} GB.`
  return null
}

export interface NewSandboxCommand {
  name: string
  size: Size | { name: 'custom'; cpus: number; memoryMB: number; diskGB: number }
  node: string
  group?: string
  repos: string[]
  env: { key: string; value: string }[]
  from?: string
  clean?: boolean
}

export function newSandboxCommand(command: NewSandboxCommand) {
  let parts = ['ent new']
  if (command.name.trim()) parts.push(cliQuote(command.name.trim()))
  if (command.from) parts.push(`--from ${cliQuote(command.from)}`)
  if (command.size.name === 'custom') parts.push(`--cpus ${command.size.cpus} --memory ${command.size.memoryMB} --disk ${command.size.diskGB}`)
  else parts.push(`--size ${command.size.name}`)
  if (command.from) return parts.join(' ')
  if (command.node) parts.push(`--worker ${cliQuote(command.node)}`)
  if (command.group) parts.push(`--group ${cliQuote(command.group)}`)
  for (let repo of command.repos) parts.push(`--repo ${repo}`)
  for (let row of command.env) if (row.key.trim()) parts.push(`--env ${cliQuote(`${row.key.trim()}=${row.value}`)}`)
  if (command.clean) parts.push('--clean')
  return parts.join(' ')
}

export function forkRoomProblem(sandbox: Pick<Sandbox, 'name' | 'state' | 'nodeId' | 'group' | 'memoryMB'> & Partial<Pick<Sandbox, 'diskGB'>>, workers: (Capacity & Pick<Worker, 'id' | 'group' | 'schedulable'>)[]) {
  let own = workers.filter((worker) => worker.id === sandbox.nodeId)
  let pool = sandbox.state === 'running' ? own : [...own, ...workers.filter((worker) => worker.id !== sandbox.nodeId && worker.schedulable && worker.group === (sandbox.group || defaultGroup))]
  if (pool.length === 0) return null
  if (mostFreeMemoryMB(pool) >= sandbox.memoryMB) {
    let short = diskShortOn(sandbox.memoryMB, sandbox.diskGB ?? 0, pool)
    if (!short) return null
    return `A copy needs ${sandbox.diskGB} GB of disk and there is only ${mostFreeDiskGB(short)} GB free for it right now. ${capitalized(diskRoomAdvice(short))}`
  }
  let most = formatFreeMemory(mostFreeMemoryMB(pool))
  if (sandbox.state === 'running') {
    let others = workers.filter((worker) => worker.id !== sandbox.nodeId && worker.schedulable && worker.group === (sandbox.group || defaultGroup))
    let roomElsewhere = others.length > 0 && mostFreeMemoryMB(others) >= sandbox.memoryMB
    return roomElsewhere
      ? `A copy of a running sandbox stays on its worker, which has ${most} of memory free; it needs ${formatMemory(sandbox.memoryMB)}. Stop ${sandbox.name} first and the copy goes to a worker with room.`
      : `A copy needs ${formatMemory(sandbox.memoryMB)} of memory and its worker has ${most} free. Stop a sandbox you are not using there, or stop ${sandbox.name} and fork it then.`
  }
  return `No worker has ${formatMemory(sandbox.memoryMB)} of memory free for the copy right now (${most} at most). Stop a sandbox you are not using to make room.`
}

export function withRoomAdvice(message: string) {
  let full = message.startsWith('no worker has room to start ') || (message.includes(' cannot start because ') && message.includes('no other worker can take '))
  return full ? `${message}. Stop a sandbox you are not using to make room.` : message
}
