import type { Handle } from 'remix/component'

import { formatDisk, formatMemory } from './format.ts'
import type { IconName } from './icons.tsx'
import type { Quota, Usage } from './types.ts'
import { Meter } from './ui.tsx'

export const defaultQuota: Quota = { cpus: 8, memoryMB: 16384, diskGB: 200 }

type Resource = { key: 'cpus' | 'memoryMB' | 'diskGB'; label: string; icon: IconName; format: (value: number) => string }

export const resources: Resource[] = [
  { key: 'cpus', label: 'vCPU', icon: 'cpu', format: (value) => `${value} vCPU` },
  { key: 'memoryMB', label: 'Memory', icon: 'memory', format: formatMemory },
  { key: 'diskGB', label: 'Disk', icon: 'disk', format: formatDisk },
]

export function usageText(resource: Resource, used: number, limit: number) {
  if (!limit) return `${resource.format(used)} · no limit`
  let usedText = used === 0 ? '0' : resource.format(used).replace(/ vCPU$/, '')
  return `${usedText} / ${resource.format(limit)}`
}

export function hasQuota(quota: Quota) {
  return quota.cpus > 0 || quota.memoryMB > 0 || quota.diskGB > 0
}

export function QuotaMeters(handle: Handle<{ quota: Quota; usage: Usage }>) {
  return () => {
    let { quota, usage } = handle.props
    return (
      <div class="quota-meters">
        {resources.map((resource) => (
          <Meter
            key={resource.key}
            label={resource.label}
            icon={resource.icon}
            value={usage[resource.key]}
            max={quota[resource.key]}
            display={usageText(resource, usage[resource.key], quota[resource.key])}
          />
        ))}
      </div>
    )
  }
}
