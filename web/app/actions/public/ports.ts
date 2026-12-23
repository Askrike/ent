import type { ListeningPort, Port } from './types.ts'

export function suggestedPort(listening: ListeningPort[] | null, hosted: Port[]) {
  let shared = new Set(hosted.map((port) => port.port))
  return listening?.find((candidate) => !shared.has(candidate.port))?.port ?? null
}

const commonPorts = [3000, 5173, 8000, 8080, 4000, 5000]

export function placeholderPort(suggested: number | null, hosted: Port[]) {
  let shared = new Set(hosted.map((port) => port.port))
  return suggested ?? commonPorts.find((port) => !shared.has(port)) ?? null
}

export function snippetPort(suggested: number | null, hosted: Port[]) {
  return suggested ?? hosted.at(-1)?.port ?? 3000
}
