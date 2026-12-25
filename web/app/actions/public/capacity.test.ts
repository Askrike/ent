import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import {
  memberNoRoom,
  withRoomAdvice,
  customSizeProblem,
  fitAdvice,
  fitProblem,
  fittingCustomSize,
  forkRoomProblem,
  formatFreeMemory,
  freeDiskGB,
  freeMemoryMB,
  mostFreeMemoryMB,
  newSandboxRoom,
  newSandboxCommand,
  overcommit,
  preferredSize,
  smallestSizeProblem,
  quotaProblem,
  quotaRoom,
} from './capacity.ts'

function worker(memoryMB: number, allocMemoryMB: number, reservedMemoryMB = 1024) {
  return { info: { memoryMB } as never, allocMemoryMB, reservedMemoryMB }
}

describe('freeMemoryMB', () => {
  it('keeps back the memory the worker reserves for its host and never goes below zero', () => {
    assert.equal(freeMemoryMB(worker(32768, 8192)), 23552)
    assert.equal(freeMemoryMB(worker(32052, 30208)), 820)
    assert.equal(freeMemoryMB(worker(8192, 16384)), 0)
    assert.equal(freeMemoryMB(worker(31744, 26000, 4761)), 983)
    assert.equal(freeMemoryMB(worker(31744, 30720, 4761)), 0)
  })

  it('picks the roomiest worker', () => {
    assert.equal(mostFreeMemoryMB([worker(8192, 4096), worker(16384, 4096)]), 11264)
    assert.equal(mostFreeMemoryMB([]), 0)
  })
})

describe('formatFreeMemory', () => {
  it('shows gigabytes with one decimal', () => {
    assert.equal(formatFreeMemory(820), '0.8 GB')
    assert.equal(formatFreeMemory(23552), '23.0 GB')
    assert.equal(formatFreeMemory(-5), '0.0 GB')
  })
})

describe('fitAdvice', () => {
  it('says what is missing and what to do about it', () => {
    assert.equal(fitAdvice(4096, [worker(32052, 29696)]), 'No worker has 4 GB of memory free right now (1.3 GB at most). Stop a sandbox you are not using to make room.')
    assert.equal(fitAdvice(4096, [worker(32052, 30700)]), 'No sandbox fits right now, of any size (0.3 GB memory free at most). Stop a sandbox you are not using to make room.')
    assert.equal(fitAdvice(4096, [worker(32768, 0)]), null)
  })
})

describe('fitProblem', () => {
  it('explains when no worker has room', () => {
    assert.equal(fitProblem(8192, [worker(32052, 30208)]), 'Needs 8 GB memory, 0.8 GB free')
    assert.equal(fitProblem(1536, [worker(32052, 30208)]), 'Needs 1.5 GB memory, 0.8 GB free')
  })

  it('stays quiet when something fits or nothing is known', () => {
    assert.equal(fitProblem(4096, [worker(32052, 30208), worker(16384, 0)]), null)
    assert.equal(fitProblem(4096, []), null)
  })
})

describe('customSizeProblem', () => {
  it('accepts the smallest sandbox the server allows', () => {
    assert.equal(customSizeProblem({ cpus: 1, memoryMB: 1024, diskGB: 20 }), null)
  })

  it('rejects sizes below the minimum or malformed numbers', () => {
    assert.ok(customSizeProblem({ cpus: 0, memoryMB: 2048, diskGB: 20 }))
    assert.ok(customSizeProblem({ cpus: 1.5, memoryMB: 2048, diskGB: 20 }))
    assert.ok(customSizeProblem({ cpus: 65, memoryMB: 2048, diskGB: 20 }))
    assert.ok(customSizeProblem({ cpus: 1, memoryMB: 512, diskGB: 20 }))
    assert.ok(customSizeProblem({ cpus: 1, memoryMB: Number.NaN, diskGB: 20 }))
    assert.ok(customSizeProblem({ cpus: 1, memoryMB: 2048, diskGB: 10 }))
  })
})

describe('overcommit', () => {
  it('reports the ratio only when vCPUs exceed threads', () => {
    assert.equal(overcommit(15, 8), 1.9)
    assert.equal(overcommit(8, 8), null)
    assert.equal(overcommit(3, 0), null)
  })
})

describe('newSandboxCommand', () => {
  it('mirrors a preset', () => {
    let size = { name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 }
    assert.equal(newSandboxCommand({ name: 'web', size, node: '', repos: ['a/b'], env: [{ key: 'X', value: 'a b' }] }), "ent new web --size medium --repo a/b --env 'X=a b'")
  })

  it('asks for a clean sandbox', () => {
    let size = { name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 }
    assert.equal(newSandboxCommand({ name: 'agent-1', size, node: '', repos: [], env: [], clean: true }), 'ent new agent-1 --size medium --clean')
  })

  it('mirrors a custom size with the CLI flags', () => {
    let size = { name: 'custom' as const, cpus: 1, memoryMB: 1536, diskGB: 20 }
    assert.equal(newSandboxCommand({ name: '', size, node: 'gcp-n2', repos: [], env: [] }), 'ent new --cpus 1 --memory 1536 --disk 20 --worker gcp-n2')
    assert.equal(newSandboxCommand({ name: '', size, node: '', group: 'gpu', repos: [], env: [] }), 'ent new --cpus 1 --memory 1536 --disk 20 --group gpu')
  })

  it('starts from a template and leaves out the worker, repositories and environment', () => {
    let size = { name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 }
    assert.equal(
      newSandboxCommand({ name: 'qa', size, node: 'gcp-n2', repos: ['a/b'], env: [{ key: 'X', value: '1' }], from: 'web-stack' }),
      'ent new qa --from web-stack --size medium',
    )
  })
})

describe('preferredSize', () => {
  let sizes = [
    { name: 'small', cpus: 2, memoryMB: 4096, diskGB: 30 },
    { name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 },
    { name: 'large', cpus: 8, memoryMB: 16384, diskGB: 100 },
  ]

  it('keeps the default when it fits or nothing is known about workers', () => {
    assert.equal(preferredSize(sizes, [worker(32768, 0)]), 'medium')
    assert.equal(preferredSize(sizes, []), 'medium')
  })

  it('starts from the size the server marks as its default', () => {
    let smallFirst = sizes.map((option) => ({ ...option, default: option.name === 'small' }))
    assert.equal(preferredSize(smallFirst, [worker(32768, 0)]), 'small')
    assert.equal(preferredSize(smallFirst, []), 'small')
  })

  it('falls back to the largest preset that fits', () => {
    assert.equal(preferredSize(sizes, [worker(8192, 2048)]), 'small')
  })

  it('picks a custom size when no preset fits', () => {
    assert.equal(preferredSize(sizes, [worker(32768, 29184)]), 'custom')
  })

  it('never picks a custom size on a server that turned them off', () => {
    assert.equal(preferredSize(sizes, [worker(32768, 29184)], null, false), 'small')
    assert.equal(preferredSize(sizes, [worker(8192, 2048)], null, false), 'small')
    assert.equal(preferredSize(sizes, [worker(32768, 0)], null, false), 'medium')
  })

  it('keeps the smallest preset when not even the smallest custom size fits', () => {
    assert.equal(preferredSize(sizes, [worker(32768, 31500)]), 'small')
  })

  it('keeps within what is left of the quota', () => {
    let room = quotaRoom({ cpus: 2, memoryMB: 4096, diskGB: 30 }, { cpus: 0, memoryMB: 0, diskGB: 0 })
    assert.equal(preferredSize(sizes, [worker(32768, 0)], room), 'small')
    assert.equal(preferredSize(sizes, [], room), 'small')
    assert.equal(preferredSize(sizes, [], quotaRoom({ cpus: 2, memoryMB: 4096, diskGB: 30 }, { cpus: 2, memoryMB: 4096, diskGB: 30 })), 'small')
  })
})

describe('quotaProblem', () => {
  it('names the first resource the size would go over', () => {
    let room = quotaRoom({ cpus: 2, memoryMB: 4096, diskGB: 0 }, { cpus: 0, memoryMB: 1024, diskGB: 400 })
    assert.equal(quotaProblem({ cpus: 4, memoryMB: 8192, diskGB: 50 }, room), 'Over your limit: 2 vCPU left')
    assert.equal(quotaProblem({ cpus: 2, memoryMB: 4096, diskGB: 50 }, room), 'Over your limit: 3 GB memory left')
    assert.equal(quotaProblem({ cpus: 2, memoryMB: 2048, diskGB: 500 }, room), null)
    assert.equal(quotaProblem({ cpus: 64, memoryMB: 1, diskGB: 1 }, null), null)
  })
})

describe('fittingCustomSize', () => {
  it('suggests up to 2 GB of whatever memory is free', () => {
    assert.deepEqual(fittingCustomSize([worker(32768, 29184)]), { cpus: 1, memoryMB: 2048, diskGB: 20 })
    assert.deepEqual(fittingCustomSize([worker(32768, 30208)]), { cpus: 1, memoryMB: 1536, diskGB: 20 })
    assert.deepEqual(fittingCustomSize([worker(8192, 8192)]), { cpus: 1, memoryMB: 1024, diskGB: 20 })
    assert.deepEqual(fittingCustomSize([]), { cpus: 1, memoryMB: 2048, diskGB: 20 })
  })

  it('keeps the chosen size and lowers only the memory to what fits, never above what was asked', () => {
    let medium = { cpus: 4, memoryMB: 8192, diskGB: 50 }
    assert.deepEqual(fittingCustomSize([worker(16384, 10600)], null, medium), { cpus: 4, memoryMB: 4608, diskGB: 50 })
    assert.deepEqual(fittingCustomSize([worker(65536, 0)], null, medium), medium)
    assert.deepEqual(fittingCustomSize([worker(16384, 10600)], { cpus: 2, memoryMB: 3072, diskGB: 30 }, medium), { cpus: 2, memoryMB: 3072, diskGB: 30 })
  })
})

describe('forkRoomProblem', () => {
  let placed = (id: string, memoryMB: number, allocMemoryMB: number) => ({ id, group: 'default', schedulable: true, info: { memoryMB } as never, allocMemoryMB, reservedMemoryMB: 1024 })
  let full = placed('full', 16384, 15000)
  let roomy = placed('roomy', 16384, 2048)

  it('says to stop a running sandbox when only another worker has room for its copy', () => {
    let problem = forkRoomProblem({ name: 'web', state: 'running', nodeId: 'full', group: 'default', memoryMB: 4096 }, [full, roomy])
    assert.ok(problem?.includes('Stop web first'))
  })

  it('lets a stopped sandbox fork onto another worker with room', () => {
    assert.equal(forkRoomProblem({ name: 'web', state: 'stopped', nodeId: 'full', group: 'default', memoryMB: 4096 }, [full, roomy]), null)
  })

  it('says to make room when no worker fits the copy', () => {
    let problem = forkRoomProblem({ name: 'web', state: 'stopped', nodeId: 'full', group: 'default', memoryMB: 4096 }, [full])
    assert.ok(problem?.startsWith('No worker has 4 GB of memory free for the copy'))
  })

  it('offers stopping a running sandbox when no worker has room for its copy', () => {
    let problem = forkRoomProblem({ name: 'web', state: 'running', nodeId: 'full', group: 'default', memoryMB: 4096 }, [full])
    assert.ok(problem?.endsWith('or stop web and fork it then.'))
  })

  it('says nothing when its own worker has room', () => {
    assert.equal(forkRoomProblem({ name: 'web', state: 'running', nodeId: 'roomy', group: 'default', memoryMB: 4096 }, [full, roomy]), null)
  })
})

describe('withRoomAdvice', () => {
  it('says how to make room when no worker can start a sandbox', () => {
    assert.equal(withRoomAdvice('no worker has room to start web: w1 has 344 MB memory free'), 'no worker has room to start web: w1 has 344 MB memory free. Stop a sandbox you are not using to make room.')
    assert.equal(withRoomAdvice('web is running'), 'web is running')
  })
})

describe('disk room', () => {
  let full = { info: { memoryMB: 32088, reservedDiskGB: 5 } as never, allocMemoryMB: 12288, reservedMemoryMB: 4813, stats: { diskFreeGB: 50 } as never, diskGrowthMB: 80817 }
  let roomy = { ...full, diskGrowthMB: 0 }

  it('counts disk the way the server does, growth included, and ignores workers that do not report it', () => {
    assert.equal(freeDiskGB(full), 11)
    assert.equal(freeDiskGB(roomy), 45)
    assert.equal(freeDiskGB(worker(32768, 0)), Infinity)
  })

  it('says plainly when not even the smallest custom size fits, naming memory and disk', () => {
    let night = { info: { memoryMB: 32088, reservedDiskGB: 5 } as never, allocMemoryMB: 24576, reservedMemoryMB: 4813, stats: { diskFreeGB: 52 } as never, diskGrowthMB: 92939 }
    assert.equal(smallestSizeProblem([night]), 'Needs 20 GB disk, 3 GB free')
    assert.equal(fitAdvice(4096, [night], 30), 'No sandbox fits right now, of any size (2.6 GB memory and 3 GB disk free at most). Stop a sandbox you are not using or delete one you no longer need to make room.')
    assert.equal(smallestSizeProblem([{ ...night, diskGrowthMB: 0 }]), null)
  })

  it('names memory and disk on a size when both are short, and does not suggest stopping alone', () => {
    let both = { info: { memoryMB: 32088, reservedDiskGB: 5 } as never, allocMemoryMB: 24576, reservedMemoryMB: 4813, stats: { diskFreeGB: 49 } as never, diskGrowthMB: 90357 }
    assert.equal(fitProblem(4096, [both], 30), 'Needs 4 GB memory and 30 GB disk, 2.6 GB and 0 GB free')
    assert.equal(fitProblem(8192, [{ ...both, diskGrowthMB: 0 }], 40), 'Needs 8 GB memory, 2.6 GB free')
    let roomForSmallest = { ...both, allocMemoryMB: 20480, diskGrowthMB: 40000 }
    assert.equal(fitAdvice(16384, [roomForSmallest], 100), 'No worker has 16 GB of memory and 100 GB of disk free right now (6.6 GB and 44 GB at most). Stop a sandbox you are not using or delete one you no longer need to make room.')
  })

  it('does not offer a smaller disk than a template allows', () => {
    let tight = { info: { memoryMB: 32088, reservedDiskGB: 5 } as never, allocMemoryMB: 12288, reservedMemoryMB: 4813, stats: { diskFreeGB: 51 } as never, diskGrowthMB: 63500 }
    assert.match(fitAdvice(4096, [tight], 30) ?? '', /\(29 GB at most\)/)
    assert.match(fitAdvice(4096, [tight], 30) ?? '', /Pick a smaller disk/)
    assert.doesNotMatch(fitAdvice(4096, [tight], 30, 30) ?? '', /Pick a smaller disk/)
  })

  it('flags a size whose disk does not fit although its memory does', () => {
    assert.equal(fitProblem(4096, [full], 30), 'Needs 30 GB disk, 11 GB free')
    assert.equal(fitProblem(4096, [full], 10), null)
    assert.equal(fitProblem(4096, [full, roomy], 30), null)
    assert.equal(fitAdvice(4096, [full], 30), 'No sandbox fits right now, of any size (14.6 GB memory and 11 GB disk free at most). Stop a sandbox you are not using or delete one you no longer need to make room.')
    assert.equal(fitAdvice(4096, [{ ...full, diskGrowthMB: 70000 }], 30), "There isn’t 30 GB of disk free right now (21 GB at most). Pick a smaller disk, or stop a sandbox you are not using or delete one you no longer need to make room.")
    assert.equal(fitAdvice(4096, [{ ...roomy, stats: { diskFreeGB: 20 } as never }], 30), 'No sandbox fits right now, of any size (14.6 GB memory and 15 GB disk free at most). Delete a sandbox you no longer need to make room.')
    assert.equal(fitAdvice(4096, [{ ...roomy, stats: { diskFreeGB: 30 } as never }], 30), "There isn’t 30 GB of disk free right now (25 GB at most). Pick a smaller disk, or delete a sandbox you no longer need to make room.")
    assert.deepEqual(fittingCustomSize([{ ...full, diskGrowthMB: 60000 }], null, { cpus: 4, memoryMB: 8192, diskGB: 50 }), { cpus: 4, memoryMB: 8192, diskGB: 31 })
    assert.deepEqual(fittingCustomSize([full], null, { cpus: 2, memoryMB: 4096, diskGB: 30 }).diskGB, 20)
    assert.equal(fitAdvice(4096, [{ ...full, diskGrowthMB: 60000 }], 50), "There isn’t 50 GB of disk free right now (31 GB at most). Pick a smaller disk, or stop a sandbox you are not using or delete one you no longer need to make room.")
  })
})

describe('forkRoomProblem and disk', () => {
  it('says when a copy fits in memory but not on disk', () => {
    let worker = { id: 'w2', group: 'default', schedulable: true, info: { memoryMB: 32088 } as never, allocMemoryMB: 12288, reservedMemoryMB: 4813, stats: { diskFreeGB: 50 } as never, diskGrowthMB: 80817 }
    assert.equal(
      forkRoomProblem({ name: 'web', state: 'running', nodeId: 'w2', group: 'default', memoryMB: 4096, diskGB: 30 }, [worker]),
      'A copy needs 30 GB of disk and there is only 11 GB free for it right now. Stop a sandbox you are not using or delete one you no longer need to make room.',
    )
    assert.equal(forkRoomProblem({ name: 'web', state: 'running', nodeId: 'w2', group: 'default', memoryMB: 4096, diskGB: 30 }, [{ ...worker, diskGrowthMB: 0 }]), null)
  })
})

describe('newSandboxRoom', () => {
  let online = (memoryMB: number, allocMemoryMB: number, diskFreeGB: number, diskGrowthMB: number) => ({
    connected: true,
    schedulable: true,
    info: { memoryMB } as never,
    allocMemoryMB,
    reservedMemoryMB: 1024,
    stats: { diskFreeGB } as never,
    diskGrowthMB,
  })

  it('says which resource keeps every worker from taking the smallest sandbox', () => {
    assert.equal(newSandboxRoom([online(32768, 4096, 200, 0)]), 'room')
    assert.equal(newSandboxRoom([online(32768, 4096, 50, 80 * 1024)]), 'disk')
    assert.equal(newSandboxRoom([online(8192, 7000, 200, 0)]), 'memory')
    assert.equal(newSandboxRoom([online(8192, 7000, 200, 0), online(32768, 4096, 50, 80 * 1024)]), 'both')
    assert.equal(newSandboxRoom([{ ...online(32768, 0, 200, 0), connected: false }]), 'no workers')
  })
})

describe('memberNoRoom', () => {
  it('names no workers and asks to stop a sandbox only when the member runs one', () => {
    assert.equal(memberNoRoom(false, false), 'There’s no room for a new sandbox right now. Try again in a few minutes.')
    assert.equal(memberNoRoom(true, false), 'There’s no room for a sandbox this size right now. Pick a smaller size, or try again in a few minutes.')
    assert.ok(memberNoRoom(false, true).includes('Stop a sandbox you aren’t using'))
    assert.ok(!/worker|GB/.test(memberNoRoom(true, true)))
  })
})
