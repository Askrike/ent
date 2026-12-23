import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { composingText } from './shortcuts.ts'
import { ApiError, api, errorLink, failureMessage, type ServerLink } from './api.ts'
import {
  customSizeProblem,
  defaultGroup,
  fitAdvice,
  fitProblem,
  memberNoRoom,
  fittingCustomSize,
  formatFreeMemory,
  freeMemoryMB,
  groupPrefix,
  minimumSize,
  maximumCpus,
  newSandboxCommand,
  preferredSize,
  quotaProblem,
  type QuotaRoom,
  workerGroups,
} from './capacity.ts'
import { formatMemory } from './format.ts'
import { Icon } from './icons.tsx'
import { largestFixedSizeWithin, templateSizeChoice, usableTemplates, versionLabel } from './templates.ts'
import { toast } from './toast.ts'
import type { Repo, Sandbox, Size, Template, Worker } from './types.ts'
import { CodeBlock, Dialog, ErrorText, invalidNameShownInline, moveRovingFocus, nameInPlace, namePattern, prefersAutofocus, rovingIndex, slowAfterMs, Spinner } from './ui.tsx'

const sizeBlurbs: Record<string, string> = {
  small: 'Scripts and quick fixes',
  medium: 'Most agent sessions',
  large: 'Big builds and test suites',
  xlarge: 'The heaviest builds and many agents at once',
}

function sizeHint(option: Size) {
  return [option.price, sizeBlurbs[option.name]].filter(Boolean).join(' · ')
}

const repoPattern = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/
const desktopMemoryGB = 2
const loadRetries = 5
const loadRetryDelayMs = 3000
const shownRepos = 100
const firstPaintRepos = 8

export function NewSandboxDialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    sizes: Size[]
    customSizes?: boolean
    workers: Worker[]
    githubInstalled: boolean
    room?: QuotaRoom | null
    member?: { running: boolean }
    initialFrom?: string
    onCreated: (sandbox: Sandbox) => void
  }>,
) {
  let name = ''
  let size = 'medium'
  let custom = { cpus: '1', memoryGB: '2', diskGB: '20' }
  let placement = ''
  let from = ''
  let templates: Template[] | null = null
  let repos: string[] = []
  let repoQuery = ''
  let repoList: Repo[] | null = null
  let repoError: string | null = null
  let activeRepo = -1
  let repoListId = `repo-list-${handle.id}`
  let problemId = `size-problem-${handle.id}`
  let env: { id: number; key: string; value: string }[] = []
  let clean = false
  let nextEnvId = 1
  let pending = false
  let slow = false
  let error: string | null = null
  let errorHref: ServerLink | undefined
  let wasOpen = false
  let repoBudget = shownRepos

  function showAllReposAfterFirstPaint() {
    repoBudget = firstPaintRepos
    requestAnimationFrame(() =>
      setTimeout(() => {
        if (handle.signal.aborted || repoBudget === shownRepos) return
        repoBudget = shownRepos
        if (handle.props.open && repoList?.length) handle.update()
      }),
    )
  }

  function customAllowed() {
    return handle.props.customSizes !== false
  }

  function reset() {
    name = ''
    placement = ''
    from = ''
    size = preferredSize(handle.props.sizes, targetWorkers(), handle.props.room, customAllowed())
    if (size === 'custom') custom = fittingCustom()
    repos = []
    repoQuery = ''
    activeRepo = -1
    env = []
    clean = false
    pending = false
    slow = false
    error = null
  }

  function retryWhileOpen(caught: unknown, attempt: number, load: (attempt: number) => void) {
    let transient = caught instanceof ApiError && (caught.status === 0 || caught.status >= 502)
    if (!transient || attempt >= loadRetries) return false
    let timer = setTimeout(() => {
      if (handle.props.open) load(attempt + 1)
    }, loadRetryDelayMs)
    handle.signal.addEventListener('abort', () => clearTimeout(timer))
    return true
  }

  async function loadRepos(attempt = 0) {
    if (!handle.props.githubInstalled || repoList) return
    repoError = null
    try {
      repoList = (await api<Repo[]>('/api/v1/github/repos', { signal: handle.signal })) ?? []
    } catch (caught) {
      if (handle.signal.aborted || retryWhileOpen(caught, attempt, loadRepos)) return
      repoError = failureMessage('Could not load your repositories', caught)
    }
    handle.update()
  }

  async function loadTemplates(attempt = 0) {
    try {
      templates = usableTemplates((await api<Template[]>('/api/v1/templates', { signal: handle.signal })) ?? [])
    } catch (caught) {
      if (handle.signal.aborted || retryWhileOpen(caught, attempt, loadTemplates)) return
      templates = []
    }
    let initial = handle.props.initialFrom
    if (initial && !from && templates.some((template) => template.name === initial)) return startFrom(initial)
    handle.update()
  }

  function chosenTemplate() {
    return from ? (templates ?? []).find((template) => template.name === from) : undefined
  }

  function startFrom(value: string) {
    from = value
    let template = chosenTemplate()
    if (template) {
      let choice = templateSizeChoice(template, handle.props.sizes, customAllowed())
      if ('size' in choice) size = choice.size
      else {
        size = 'custom'
        custom = choice.custom
      }
    } else {
      size = preferredSize(handle.props.sizes, targetWorkers(), handle.props.room, customAllowed())
      if (size === 'custom') custom = fittingCustom()
    }
    handle.update()
  }

  function toggleRepo(fullName: string) {
    repos = repos.includes(fullName) ? repos.filter((repo) => repo !== fullName) : [...repos, fullName]
    handle.update()
  }

  function addTypedRepo() {
    let value = repoQuery.trim().replace(/^https?:\/\/github\.com\//, '').replace(/\.git$/, '')
    if (!repoPattern.test(value)) return false
    if (!repos.includes(value)) repos = [...repos, value]
    repoQuery = ''
    handle.update()
    return true
  }

  function searchMatchesRepos() {
    let query = repoQuery.trim().toLowerCase()
    return (repoList ?? []).some((repo) => repo.fullName.toLowerCase().includes(query))
  }

  function cliCommand() {
    return newSandboxCommand({ name, size: chosenSize(), node: chosenNode(), group: chosenGroup(), repos, env, from: chosenTemplate()?.name, clean })
  }

  function customSize() {
    return { name: 'custom' as const, cpus: Number(custom.cpus), memoryMB: Math.round(Number(custom.memoryGB) * 1024), diskGB: Number(custom.diskGB) }
  }

  function chosenSize() {
    if (size === 'custom') return customSize()
    return handle.props.sizes.find((option) => option.name === size) ?? { name: size, cpus: 0, memoryMB: 0, diskGB: 0 }
  }

  function chosenGroup() {
    return placement.startsWith(groupPrefix) ? placement.slice(groupPrefix.length) : ''
  }

  function chosenNode() {
    return placement.startsWith(groupPrefix) ? '' : placement
  }

  function templateGroup(template: Template) {
    return handle.props.workers.find((worker) => worker.id === template.nodeId)?.group ?? defaultGroup
  }

  function targetWorkers() {
    let template = chosenTemplate()
    let schedulable = handle.props.workers.filter((worker) => worker.schedulable)
    if (template) return schedulable.filter((worker) => worker.group === templateGroup(template))
    let node = chosenNode()
    if (node) return schedulable.filter((worker) => worker.name === node)
    return schedulable.filter((worker) => worker.group === (chosenGroup() || defaultGroup))
  }

  function sizeProblem() {
    if (size === 'custom') {
      let invalid = customSizeProblem(customSize())
      if (invalid) return invalid
    }
    let chosen = chosenSize()
    let quota = quotaProblem(chosen, handle.props.room)
    if (quota) return quota
    let advice = fitAdvice(chosen.memoryMB, targetWorkers(), chosen.diskGB, chosenTemplate()?.diskGB)
    let { member } = handle.props
    if (!advice || !member) return advice
    let smallerFits = handle.props.sizes.some((option) => option.memoryMB < chosen.memoryMB && !unfitProblem(option))
    return memberNoRoom(smallerFits, member.running)
  }

  function unfitProblem(option: { cpus: number; memoryMB: number; diskGB: number }) {
    return quotaProblem(option, handle.props.room) ?? roomProblem(option, targetWorkers())
  }

  function roomProblem(option: { memoryMB: number; diskGB: number }, workers: Worker[]) {
    let problem = fitProblem(option.memoryMB, workers, option.diskGB)
    return problem && handle.props.member ? 'No room right now' : problem
  }

  function fittingCustom(wanted?: { cpus: number; memoryMB: number; diskGB: number }) {
    let suggestion = fittingCustomSize(targetWorkers(), handle.props.room, wanted)
    return { cpus: String(suggestion.cpus), memoryGB: String(suggestion.memoryMB / 1024), diskGB: String(suggestion.diskGB) }
  }

  function startCustom() {
    let base = chosenSize()
    if (size !== 'custom' && base.cpus) {
      custom = unfitProblem(base)
        ? fittingCustom(base)
        : { cpus: String(base.cpus), memoryGB: String(base.memoryMB / 1024), diskGB: String(base.diskGB) }
    }
    size = 'custom'
    handle.update()
  }

  async function submit() {
    if (pending) return
    let template = chosenTemplate()
    if (!template && repoQuery.trim() && !addTypedRepo()) {
      if (!searchMatchesRepos()) {
        error = 'Repositories must look like owner/name.'
        handle.update()
        return
      }
      repoQuery = ''
    }
    let problem = sizeProblem()
    if (problem) {
      error = problem
      handle.update()
      return
    }
    pending = true
    let slowTimer = setTimeout(() => {
      slow = true
      error = null
      errorHref = undefined
      handle.update()
    }, slowAfterMs)
    let chosen = chosenSize()
    let envVars: Record<string, string> = {}
    for (let row of env) if (row.key.trim()) envVars[row.key.trim()] = row.value
    let sizing = chosen.name === 'custom' ? { cpus: chosen.cpus, memoryMB: chosen.memoryMB, diskGB: chosen.diskGB } : { size }
    try {
      let created = await api<Sandbox>('/api/v1/sandboxes', {
        method: 'POST',
        body: template
          ? { name: name.trim() || undefined, from: template.name, ...sizing }
          : {
              name: name.trim() || undefined,
              ...sizing,
              node: chosenNode() || undefined,
              group: chosenGroup() || undefined,
              repos: repos.length ? repos : undefined,
              env: Object.keys(envVars).length ? envVars : undefined,
              clean: clean || undefined,
            },
        refusalShownInline: true,
      })
      toast.success(`Creating ${created.name}`, `Scheduled on ${created.nodeName || 'a worker'}. It boots in a few seconds.`)
      handle.props.onCreated(created)
      handle.props.onClose()
    } catch (caught) {
      error = failureMessage('Could not create the sandbox', caught)
      errorHref = errorLink(caught)
      if (caught instanceof ApiError && caught.fits) {
        let fits = caught.fits
        if (customAllowed()) {
          size = 'custom'
          custom = { cpus: String(fits.cpus), memoryGB: String(fits.memoryMB / 1024), diskGB: String(fits.diskGB) }
          error = `${error}. The custom size is now the largest that fits.`
        } else {
          let fitting = largestFixedSizeWithin(handle.props.sizes, fits)
          if (fitting && fitting.name !== size) {
            size = fitting.name
            error = `${error}. The size is now ${fitting.name}, the largest that fits.`
          }
        }
      }
      handle.queueTask(() => document.querySelector('#new-sandbox-form .error-text')?.scrollIntoView({ block: 'nearest' }))
    }
    clearTimeout(slowTimer)
    pending = false
    slow = false
    handle.update()
  }

  return () => {
    let { open, sizes, workers, githubInstalled } = handle.props
    if (open && !wasOpen) {
      reset()
      showAllReposAfterFirstPaint()
      handle.queueTask(() => loadRepos())
      handle.queueTask(() => loadTemplates())
    }
    wasOpen = open
    let query = repoQuery.trim().toLowerCase()
    let visibleRepos = (repoList ?? []).filter((repo) => !query || repo.fullName.toLowerCase().includes(query)).slice(0, repoBudget)
    if (activeRepo >= visibleRepos.length) activeRepo = visibleRepos.length - 1
    let activeRepoId = activeRepo >= 0 ? `${repoListId}-${activeRepo}` : undefined
    let schedulable = workers.filter((worker) => worker.schedulable)
    let groups = workerGroups(workers)
    let targets = targetWorkers()
    let problem = sizeProblem()
    let customUnfit = quotaProblem(minimumSize, handle.props.room) ?? roomProblem(minimumSize, targets)
    let template = chosenTemplate()
    let offersWorkerChoice = Boolean(template) || groups.length > 1 || schedulable.length > 1

    return (
      <Dialog
        open={open}
        onClose={handle.props.onClose}
        wide
        icon="sandbox"
        title="New sandbox"
        description="A persistent Linux sandbox with Claude Code, git and a desktop, ready in seconds."
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', () => handle.props.onClose())}>
              Cancel
            </button>
            {problem && (
              <span class="left hint warn-text" id={problemId}>
                {problem}
              </span>
            )}
            <button
              type="submit"
              form="new-sandbox-form"
              class="btn btn-primary"
              disabled={!slow && problem !== null}
              aria-disabled={slow ? 'true' : undefined}
              aria-describedby={problem ? problemId : undefined}
            >
              {slow ? <Spinner /> : <Icon name="plus" size={15} />}
              Create sandbox
            </button>
          </>
        }
      >
        <form
          id="new-sandbox-form"
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          <label class="field">
            <span class="label">Start from</span>
            {templates === null ? (
              <select class="select" disabled>
                <option value="">Loading templates…</option>
              </select>
            ) : (
              <select
                class="select"
                name="from"
                value={from}
                mix={on('change', (event) => startFrom(event.currentTarget.value))}
              >
                <option value="">Blank image</option>
                {templates.map((option) => (
                  <option key={option.id} value={option.name}>
                    Template {option.name} · {versionLabel(option.version)}
                    {option.clean ? ' · clean' : ''}
                  </option>
                ))}
              </select>
            )}
            <span class="hint">
              {template
                ? `A copy of ${template.name} ${versionLabel(template.version)}${template.setup ? ', then its setup command runs once after the first boot' : ''}.${template.clean ? ' It is clean: none of your credentials reach it.' : ''}`
                : templates && templates.length === 0
                  ? 'Save a prepared sandbox as a template to start new ones from it.'
                  : 'Ubuntu 24.04 with Claude Code. Pick a template to start from a prepared disk instead.'}
            </span>
          </label>

          <div class="grid-2">
            <label class="field">
              <span class="label">Name</span>
              <input
                class="input"
                name="name"
                value={name}
                placeholder="optional, like mossy-oak"
                pattern={namePattern} maxLength={40}
                title="Lowercase letters, digits and dashes"
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
                autofocus={prefersAutofocus()}
                mix={[
                  on('input', (event) => {
                    name = nameInPlace(event.currentTarget)
                    handle.update()
                  }),
                  invalidNameShownInline((message) => {
                    error = message
                    errorHref = undefined
                    handle.update()
                    handle.queueTask(() => document.querySelector('#new-sandbox-form .error-text')?.scrollIntoView({ block: 'nearest' }))
                  }),
                ]}
              />
            </label>
            {offersWorkerChoice && <label class="field">
              <span class="label">Worker</span>
              {template ? (
                <select class="select" disabled value="" aria-describedby={`template-worker-${handle.id}`}>
                  <option value="">{template.nodeName || 'The template’s worker'}</option>
                </select>
              ) : (
                <select
                  class="select"
                  value={placement}
                  mix={on('change', (event) => {
                    placement = event.currentTarget.value
                    handle.update()
                  })}
                >
                  {groups.length > 1 ? (
                    groups.map((group) => (
                      <option key={group} value={group === defaultGroup ? '' : groupPrefix + group}>
                        Automatic in {group}
                      </option>
                    ))
                  ) : (
                    <option value="">Automatic (best fit)</option>
                  )}
                  {schedulable.map((worker) => (
                    <option key={worker.id} value={worker.name}>
                      {worker.name} · {groups.length > 1 ? `${worker.group} · ` : ''}
                      {formatFreeMemory(freeMemoryMB(worker))} memory free
                    </option>
                  ))}
                </select>
              )}
              {template && (
                <span class="hint" id={`template-worker-${handle.id}`}>
                  Runs on {template.nodeName || 'the template’s worker'}, or on another worker in its {templateGroup(template)} group when that one is full.
                </span>
              )}
            </label>}
          </div>

          <div class="field">
            <span class="label">Size</span>
            <div
              class="size-options"
              role="radiogroup"
              aria-label="Size"
              mix={on('keydown', (event) => {
                let radio = moveRovingFocus(event, '[role="radio"]')
                if (!radio) return
                let value = radio.dataset.size ?? ''
                if (value === 'custom') startCustom()
                else {
                  size = value
                  handle.update()
                }
              })}
            >
              {sizes.map((option) => {
                let unfit = quotaProblem(option, handle.props.room) ?? roomProblem(option, targets)
                return (
                <button
                  key={option.name}
                  type="button"
                  role="radio"
                  class="size-option"
                  aria-checked={size === option.name ? 'true' : 'false'}
                  tabIndex={size === option.name ? 0 : -1}
                  data-size={option.name}
                  data-unfit={unfit ? '' : undefined}
                  mix={on('click', () => {
                    size = option.name
                    handle.update()
                  })}
                >
                  <span class="size-check">
                    <Icon name="circleCheck" size={16} />
                  </span>
                  <span class="size-name">{option.name}</span>
                  <span class="size-specs">
                    <span>
                      <Icon name="cpu" size={12} />
                      {option.cpus} vCPU
                    </span>
                    <span>
                      <Icon name="memory" size={12} />
                      {formatMemory(option.memoryMB)} memory
                    </span>
                    <span>
                      <Icon name="disk" size={12} />
                      {option.diskGB} GB disk
                    </span>
                  </span>
                  <span class={unfit ? 'hint warn-text' : 'hint'}>{unfit ?? sizeHint(option)}</span>
                </button>
                )
              })}
              {customAllowed() && (
                <button
                  type="button"
                  role="radio"
                  class="size-option"
                  aria-checked={size === 'custom' ? 'true' : 'false'}
                  tabIndex={size === 'custom' ? 0 : -1}
                  data-size="custom"
                  mix={on('click', startCustom)}
                >
                  <span class="size-check">
                    <Icon name="circleCheck" size={16} />
                  </span>
                  <span class="size-name">Custom</span>
                  <span class="size-specs">
                    <span>
                      <Icon name="settings" size={12} />
                      Pick vCPU, memory and disk
                    </span>
                  </span>
                  {customUnfit ? <span class="hint warn-text">{customUnfit}</span> : <span class="hint">From 1 vCPU, 1 GB memory and 20 GB disk</span>}
                </button>
              )}
            </div>
            {size === 'custom' && (
              <div class="custom-size">
                <label class="field">
                  <span class="label">vCPUs</span>
                  <input
                    class="input"
                    type="number"
                    min={minimumSize.cpus}
                    max={maximumCpus}
                    step={1}
                    required
                    value={custom.cpus}
                    mix={on('input', (event) => {
                      custom = { ...custom, cpus: event.currentTarget.value }
                      handle.update()
                    })}
                  />
                </label>
                <label class="field">
                  <span class="label">Memory (GB)</span>
                  <input
                    class="input"
                    type="number"
                    min={1}
                    step={0.5}
                    required
                    value={custom.memoryGB}
                    mix={on('input', (event) => {
                      custom = { ...custom, memoryGB: event.currentTarget.value }
                      handle.update()
                    })}
                  />
                </label>
                <label class="field">
                  <span class="label">Disk (GB)</span>
                  <input
                    class="input"
                    type="number"
                    min={minimumSize.diskGB}
                    step={1}
                    required
                    value={custom.diskGB}
                    mix={on('input', (event) => {
                      custom = { ...custom, diskGB: event.currentTarget.value }
                      handle.update()
                    })}
                  />
                </label>
              </div>
            )}
            {template && Boolean(template.diskGB) && (
              <p class="hint">Defaults to the template’s size. The disk is never smaller than the template’s {template.diskGB} GB.</p>
            )}
            {size === 'custom' && Number(custom.memoryGB) > 0 && Number(custom.memoryGB) < desktopMemoryGB && (
              <p class="hint">Claude Code and the desktop browser together need at least {desktopMemoryGB} GB of memory; with less they run out and hang.</p>
            )}
          </div>

          {template ? (
            <div class="callout">
              <Icon name="info" />
              <span>Repositories, files and environment overrides come from the template, so they are not set here.</span>
            </div>
          ) : (
              <>
              <div class="field">
                <div class="row">
                  <span class="label">Repositories</span>
                  <span class="spacer" />
                  {repos.length > 0 && <span class="hint">{repos.length} selected</span>}
                </div>
                {repos.length > 0 && (
                  <div class="row-wrap">
                    {repos.map((repo) => (
                      <button key={repo} type="button" class="chip" title="Remove" mix={on('click', () => toggleRepo(repo))}>
                        <Icon name="github" size={12} />
                        {repo}
                        <Icon name="x" size={12} />
                      </button>
                    ))}
                  </div>
                )}
                <div class="picker">
                  <div class="picker-search">
                    <Icon name="search" size={14} />
                    <input
                      value={repoQuery}
                      placeholder={githubInstalled ? 'Search repositories or type owner/name' : 'owner/name, then press Enter'}
                      aria-label="Repository"
                      autocomplete="off"
                      role={githubInstalled ? 'combobox' : undefined}
                      aria-autocomplete={githubInstalled ? 'list' : undefined}
                      aria-expanded={githubInstalled ? 'true' : undefined}
                      aria-controls={githubInstalled ? repoListId : undefined}
                      aria-activedescendant={activeRepoId}
                      mix={[
                        on('input', (event) => {
                          repoQuery = event.currentTarget.value
                          activeRepo = -1
                          handle.update()
                        }),
                        on('keydown', (event) => {
                          if (composingText(event)) return
                          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                            let from = activeRepo >= 0 ? activeRepo : event.key === 'ArrowDown' ? visibleRepos.length - 1 : 0
                            let next = rovingIndex(event.key, from, visibleRepos.length)
                            if (next === null) return
                            event.preventDefault()
                            activeRepo = next
                            handle.update()
                            handle.queueTask(() => document.getElementById(`${repoListId}-${next}`)?.scrollIntoView({ block: 'nearest' }))
                            return
                          }
                          if (event.key === 'Escape' && activeRepo >= 0) {
                            event.preventDefault()
                            event.stopPropagation()
                            activeRepo = -1
                            handle.update()
                            return
                          }
                          if (event.key !== 'Enter') return
                          event.preventDefault()
                          if (activeRepo >= 0 && visibleRepos[activeRepo]) {
                            toggleRepo(visibleRepos[activeRepo].fullName)
                            return
                          }
                          let exact = visibleRepos.length === 1 ? visibleRepos[0].fullName : null
                          if (exact) {
                            toggleRepo(exact)
                            repoQuery = ''
                            handle.update()
                          } else {
                            addTypedRepo()
                          }
                        }),
                      ]}
                    />
                  </div>
                  {githubInstalled && (
                    <div
                      class="picker-list"
                      id={repoListId}
                      role="listbox"
                      aria-multiselectable="true"
                      aria-label="Repositories"
                      tabIndex={-1}
                      aria-busy={repoList === null && !repoError ? 'true' : undefined}
                    >
                      {repoError ? (
                        <div class="picker-empty" role="option" aria-selected="false" aria-disabled="true">
                          {repoError}
                        </div>
                      ) : repoList === null ? (
                        <div class="stack-sm" style={{ padding: '8px' }}>
                          <span class="skeleton" style={{ height: '14px', width: '60%' }} />
                          <span class="skeleton" style={{ height: '14px', width: '45%' }} />
                          <span class="skeleton" style={{ height: '14px', width: '52%' }} />
                        </div>
                      ) : visibleRepos.length === 0 ? (
                        <div class="picker-empty" role="option" aria-selected="false" aria-disabled="true">
                          {query && repoPattern.test(repoQuery.trim()) ? `Press Enter to add ${repoQuery.trim()}` : 'No matching repositories'}
                        </div>
                      ) : (
                        visibleRepos.map((repo, index) => (
                          <div
                            key={repo.fullName}
                            id={`${repoListId}-${index}`}
                            role="option"
                            class="picker-item"
                            aria-selected={repos.includes(repo.fullName) ? 'true' : 'false'}
                            data-active={index === activeRepo ? '' : undefined}
                            mix={[
                              on('mousedown', (event) => event.preventDefault()),
                              on('click', () => {
                                activeRepo = index
                                toggleRepo(repo.fullName)
                              }),
                            ]}
                          >
                            <span class="box">
                              <Icon name="check" size={11} />
                            </span>
                            <span class="repo-name">{repo.fullName}</span>
                            {repo.private && (
                              <>
                                <Icon name="lock" size={12} class="faint" />
                                <span class="sr-only">private</span>
                              </>
                            )}
                            <span class="spacer" />
                            <span class="hint truncate" style={{ maxWidth: '240px' }}>
                              {repo.description}
                            </span>
                          </div>
                        ))
                      )}
                    </div>
                  )}
                </div>
                {!githubInstalled && (
                  <span class="hint">
                    Public repositories work without GitHub. <a class="link" href="/settings#github">Connect GitHub</a> to pick private ones and push.
                  </span>
                )}
              </div>

              <div class="field">
                <div class="row">
                  <span class="label">Environment overrides</span>
                  <span class="spacer" />
                  <button
                    type="button"
                    class="btn btn-ghost btn-sm"
                    mix={on('click', () => {
                      env = [...env, { id: nextEnvId++, key: '', value: '' }]
                      handle.update()
                    })}
                  >
                    <Icon name="plus" size={13} />
                    Add variable
                  </button>
                </div>
                {env.length === 0 ? (
                  <span class="hint">
                    {clean ? 'Only the values added here are set.' : <>Global variables from <a class="link" href="/settings#env">Settings</a> are always set. Add per-sandbox values here.</>}
                  </span>
                ) : (
                  <div class="env-rows">
                    {env.map((row) => (
                      <div key={row.id} class="env-row">
                        <input
                          class="input mono"
                          placeholder="KEY"
                          value={row.key}
                          aria-label="Variable name"
                          mix={on('input', (event) => {
                            row.key = event.currentTarget.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_')
                            handle.update()
                          })}
                        />
                        <input
                          class="input mono"
                          placeholder="value"
                          value={row.value}
                          aria-label="Variable value"
                          mix={on('input', (event) => {
                            row.value = event.currentTarget.value
                            handle.update()
                          })}
                        />
                        <button
                          type="button"
                          class="icon-btn danger"
                          aria-label="Remove variable"
                          style={{ height: '36px', width: '36px' }}
                          mix={on('click', () => {
                            env = env.filter((other) => other.id !== row.id)
                            handle.update()
                          })}
                        >
                          <Icon name="trash" size={14} />
                        </button>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              <div class="field">
                <label class="check">
                  <input
                    type="checkbox"
                    checked={clean}
                    mix={on('change', (event) => {
                      clean = event.currentTarget.checked
                      handle.update()
                    })}
                  />
                  Clean sandbox
                </label>
                <span class="hint">
                  None of your credentials: no Claude sign-in, GitHub access, Settings variables, apps or saved logins. For automated agents. Forks and templates of it stay clean.
                </span>
              </div>

              </>
          )}

          <ErrorText message={error} link={errorHref} />

          <div class="field">
            <span class="label faint">Or from your terminal</span>
            <CodeBlock code={cliCommand()} wrap />
          </div>
        </form>
      </Dialog>
    )
  }
}
