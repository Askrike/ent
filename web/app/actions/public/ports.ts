import type { ListeningPort, Port } from './types.ts'

export function suggestedPort(listening: ListeningPort[] | null, hosted: Port[]) {
  let shared = new Set(hosted.map((port) => port.port))
  return listening?.find((candidate) => !shared.has(candidate.port))?.port ?? null
}

export function snippetPort(suggested: number | null, hosted: Port[]) {
  return suggested ?? hosted.at(-1)?.port ?? 3000
}
