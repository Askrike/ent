import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { errorMessage } from './api.ts'
import { Icon, type IconName } from './icons.tsx'
import { ImageStrip, visibleResultText } from './session-images.tsx'
import { Markdown } from './session-markdown.tsx'
import { parseMarkdown } from './markdown.ts'
import {
  answerComplete,
  answerPlan,
  answerSummary,
  diffLines,
  groupSummary,
  reportedSummary,
  maxQuestionOptions,
  parseAnswers,
  parseEdits,
  parseQuestions,
  parseTodos,
  prettyToolInput,
  asksQuestion,
  promptSignature,
  signInLink,
  toolCommand,
  toolKind,
  toolPath,
  toolPhrase,
  toolStatus,
  declinedByUser,
  persistedOutput,
  toolSummary,
  type Question,
  type QuestionAnswer,
  type ToolKind,
  type ToolStatus,
} from './session-format.ts'
import { pollWhileVisible } from './poll.ts'
import { fetchPrompt, runSteps, sendKeys, sendText, type SessionTarget } from './session-input.ts'
import { toast } from './toast.ts'
import type { SessionEvent, SessionPrompt, SessionPromptOption } from './types.ts'
import { CopyButton, Spinner, focusComposerIfLost, prefersAutofocus, slowAfterMs } from './ui.tsx'

const maxRenderedOutput = 20_000
const maxDiffLines = 200

const kindIcons: Record<ToolKind, IconName> = {
  bash: 'terminal',
  screenshot: 'monitor',
  edit: 'filePen',
  write: 'filePen',
  read: 'fileText',
  search: 'search',
  todo: 'listChecks',
  question: 'help',
  login: 'key',
  connect: 'plug',
  secret: 'key',
  report: 'listChecks',
  agent: 'bot',
  web: 'globe',
  message: 'message',
  other: 'wrench',
}

function StatusMark(handle: Handle<{ status: ToolStatus }>) {
  return () => {
    let { status } = handle.props
    return (
      <span class="tool-status">
        {status === 'error' ? <Icon name="alert" size={13} /> : status === 'done' ? <Icon name="check" size={13} /> : status === 'running' ? <Spinner size={12} /> : null}
      </span>
    )
  }
}

function ToolOutput(handle: Handle<{ label: string; text: string; error?: boolean; truncated?: boolean }>) {
  return () => {
    let { label, text, error, truncated } = handle.props
    let clipped = text.length > maxRenderedOutput
    let shown = clipped ? `${text.slice(0, maxRenderedOutput)}\n…` : text
    return (
      <div class={error ? 'tool-output error' : 'tool-output'}>
        <div class="tool-output-label">
          {label}
          {(truncated || clipped) && <span class="faint"> · truncated</span>}
          <CopyButton value={text} name={`Copy ${label.toLowerCase()}`} class="tool-output-copy" />
        </div>
        <pre>{shown || ' '}</pre>
      </div>
    )
  }
}

function Diff(handle: Handle<{ before: string; after: string }>) {
  return () => {
    let lines = diffLines(handle.props.before, handle.props.after)
    let shown = lines.slice(0, maxDiffLines)
    return (
      <div class="diff">
        {shown.map((line, index) => (
          <div key={index} class={`diff-line ${line.kind}`}>
            <span class="diff-sign">{line.kind === 'add' ? '+' : line.kind === 'del' ? '−' : ' '}</span>
            <span class="diff-text">{line.text || ' '}</span>
          </div>
        ))}
        {lines.length > shown.length && <div class="diff-more">{lines.length - shown.length} more lines</div>}
      </div>
    )
  }
}

function editCounts(tool: string | undefined, input: string | undefined) {
  let edits = parseEdits(tool, input)
  if (!edits) return null
  let added = 0
  let removed = 0
  for (let edit of edits) {
    for (let line of diffLines(edit.before, edit.after)) {
      if (line.kind === 'add') added++
      if (line.kind === 'del') removed++
    }
  }
  return { added, removed }
}

function ToolBody(handle: Handle<{ event: SessionEvent; result?: SessionEvent; status: ToolStatus }>) {
  return () => {
    let { event, result, status } = handle.props
    let kind = toolKind(event.tool)
    let failed = result?.isError === true && !declinedByUser(result?.text)
    let edits = kind === 'edit' ? parseEdits(event.tool, event.input) : null
    let command = kind === 'bash' ? toolCommand(event.input) : ''
    let resultText = visibleResultText(result?.text, result?.images)
    let persisted = failed ? undefined : persistedOutput(resultText)
    let output = declinedByUser(result?.text) ? (
      <div class="tool-pending">Not run: you stopped Claude or declined this step.</div>
    ) : persisted ? (
      <>
        <ToolOutput label="Output" text={persisted.preview} truncated />
        <div class="tool-pending">
          {`The output was ${persisted.size}, so Claude Code saved it to ${persisted.path} and showed the first ${persisted.previewSize}.`}
        </div>
      </>
    ) : result ? (
      resultText || !result.images?.length ? (
        <ToolOutput label={failed ? 'Error' : 'Output'} text={resultText} error={failed} truncated={result.truncated} />
      ) : null
    ) : (
      <div class="tool-pending">{status === 'running' ? 'Waiting for output…' : 'No output recorded.'}</div>
    )
    if (command) {
      return (
        <div class="tool-body">
          <div class="tool-command">
            <span class="tool-prompt">$</span>
            <pre>{command}</pre>
            <CopyButton value={command} name={`Copy command ${command.split('\n')[0]}`} />
          </div>
          {output}
        </div>
      )
    }
    if (edits) {
      return (
        <div class="tool-body">
          {edits.map((edit, index) => (
            <Diff key={index} before={edit.before} after={edit.after} />
          ))}
          {failed && output}
        </div>
      )
    }
    if (kind === 'write') {
      let record = parseWriteContent(event.input)
      return (
        <div class="tool-body">
          {record !== undefined ? <Diff before="" after={record} /> : event.input && <ToolOutput label="Input" text={prettyToolInput(event.input)} />}
          {failed && output}
        </div>
      )
    }
    if (kind === 'agent') {
      return (
        <div class="tool-body">
          {event.input && <ToolOutput label="Task" text={agentPrompt(event.input)} />}
          {result ? (
            <div class="tool-result-md md">
              <Markdown blocks={parseMarkdown(result.text ?? '')} />
            </div>
          ) : (
            output
          )}
        </div>
      )
    }
    return (
      <div class="tool-body">
        {event.input && <ToolOutput label="Input" text={prettyToolInput(event.input)} />}
        {output}
      </div>
    )
  }
}

function parseWriteContent(input: string | undefined) {
  try {
    let record = JSON.parse(input ?? '') as { content?: unknown }
    return typeof record.content === 'string' ? record.content : undefined
  } catch {
    return undefined
  }
}

function agentPrompt(input: string) {
  try {
    let record = JSON.parse(input) as { prompt?: unknown }
    return typeof record.prompt === 'string' ? record.prompt : prettyToolInput(input)
  } catch {
    return input
  }
}

export function ToolCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; working: boolean; open: boolean; onToggle: () => void }>) {
  return () => {
    let { event, result, working, open, onToggle } = handle.props
    let kind = toolKind(event.tool)
    let results = new Map<string, SessionEvent>()
    if (result && event.toolUseId) results.set(event.toolUseId, result)
    let status = toolStatus(event, results, working)
    let counts = kind === 'edit' ? editCounts(event.tool, event.input) : null
    let detail = kind === 'bash' ? toolCommand(event.input).replace(/\s+/g, ' ') : kind === 'report' ? reportedSummary(event.input) : kind === 'edit' || kind === 'write' || kind === 'read' ? toolPath(event.input) : event.tool === 'ToolSearch' ? '' : toolSummary(event.input)
    let phrase = toolPhrase(event, status)
    if (detail && phrase.toLowerCase().includes(detail.toLowerCase())) detail = ''
    return (
      <div class="tool" data-status={status} data-open={open ? '' : undefined}>
        <button type="button" class="tool-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', onToggle)}>
          <Icon name="chevronRight" size={13} class="tool-chevron" />
          <Icon name={kindIcons[kind]} size={14} class="tool-kind" />
          <span class="tool-phrase">{phrase}</span>
          <span class="tool-summary">{detail}</span>
          {counts && (
            <span class="tool-counts">
              <span class="plus">+{counts.added}</span>
              <span class="minus">−{counts.removed}</span>
            </span>
          )}
          <StatusMark status={status} />
        </button>
        {result?.images?.length ? (
          <div class="tool-images">
            <ImageStrip images={result.images} />
          </div>
        ) : null}
        {open && <ToolBody event={event} result={result} status={status} />}
      </div>
    )
  }
}

export function ResultCard(handle: Handle<{ event: SessionEvent; open: boolean; onToggle: () => void }>) {
  return () => {
    let { event, open, onToggle } = handle.props
    let failed = event.isError === true
    return (
      <div class="tool" data-status={failed ? 'error' : 'done'} data-open={open ? '' : undefined}>
        <button type="button" class="tool-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', onToggle)}>
          <Icon name="chevronRight" size={13} class="tool-chevron" />
          <Icon name="wrench" size={14} class="tool-kind" />
          <span class="tool-phrase">{failed ? 'Error' : 'Result'}</span>
          <span class="tool-summary">{toolSummary(event.text)}</span>
          <StatusMark status={failed ? 'error' : 'done'} />
        </button>
        {open && (
          <div class="tool-body">
            <ToolOutput label={failed ? 'Error' : 'Output'} text={event.text ?? ''} error={failed} truncated={event.truncated} />
          </div>
        )}
      </div>
    )
  }
}

export function ToolGroup(
  handle: Handle<{
    id: string
    events: SessionEvent[]
    results: Map<string, SessionEvent>
    working: boolean
    open: Set<string>
    onToggle: (id: string) => void
  }>,
) {
  let readingAlone = false
  return () => {
    let { id, events, results, working, open, onToggle } = handle.props
    if (events.length === 1) readingAlone = open.has(events[0].id)
    else if (readingAlone) {
      readingAlone = false
      open.add(id)
    }
    let uses = events.filter((event) => event.kind === 'tool_use')
    let card = (event: SessionEvent) =>
      event.kind === 'tool_use' ? (
        <ToolCard
          key={event.id}
          event={event}
          result={event.toolUseId ? results.get(event.toolUseId) : undefined}
          working={working}
          open={open.has(event.id)}
          onToggle={() => onToggle(event.id)}
        />
      ) : (
        <ResultCard key={event.id} event={event} open={open.has(event.id)} onToggle={() => onToggle(event.id)} />
      )
    if (events.length === 1) return card(events[0])

    let statuses = uses.map((event) => toolStatus(event, results, working))
    let running = statuses.includes('running')
    let failures = statuses.filter((status) => status === 'error').length
    let expanded = open.has(id)
    let groupImages = uses.flatMap((event) => (event.toolUseId ? (results.get(event.toolUseId)?.images ?? []) : []))
    let active = running ? uses[statuses.lastIndexOf('running')] : undefined
    return (
      <div class="tool-group" data-open={expanded ? '' : undefined} data-running={running ? '' : undefined}>
        <button type="button" class="tool-group-head" aria-expanded={expanded ? 'true' : 'false'} mix={on('click', () => onToggle(id))}>
          <Icon name="chevronRight" size={13} class="tool-chevron" />
          <span class="tool-group-title">{groupSummary(events)}</span>
          {failures > 0 && <span class="tool-group-failures">{failures} failed</span>}
          {active && !expanded && <span class="tool-group-active">{toolPhrase(active, 'running')}</span>}
          <span class="spacer" />
          <StatusMark status={running ? 'running' : failures ? 'error' : 'done'} />
        </button>
        {!expanded && groupImages.length > 0 && (
          <div class="tool-images group">
            <ImageStrip images={groupImages} small limit={4} />
          </div>
        )}
        {expanded && <div class="tool-group-body">{events.map(card)}</div>}
      </div>
    )
  }
}

export function PlanCard(handle: Handle<{ event: SessionEvent; latest: boolean }>) {
  return () => {
    let { event, latest } = handle.props
    let todos = parseTodos(event.input)
    if (!todos) return null
    let done = todos.filter((todo) => todo.status === 'completed').length
    if (!latest) {
      return (
        <div class="plan-compact">
          <Icon name="listChecks" size={13} />
          Updated plan · {done}/{todos.length} done
        </div>
      )
    }
    return (
      <div class="plan">
        <div class="plan-head">
          <Icon name="listChecks" size={14} />
          <span class="plan-title">Plan</span>
          <span class="plan-count">
            {done}/{todos.length}
          </span>
          <span class="plan-bar" aria-hidden="true">
            <span style={{ width: `${todos.length ? (done / todos.length) * 100 : 0}%` }} />
          </span>
        </div>
        <ul class="plan-list">
          {todos.map((todo, index) => (
            <li key={index} data-status={todo.status}>
              <span class="plan-mark">
                {todo.status === 'completed' ? <Icon name="check" size={11} /> : todo.status === 'in_progress' ? <Spinner size={11} /> : null}
              </span>
              <span class="plan-text">{todo.text}</span>
            </li>
          ))}
        </ul>
      </div>
    )
  }
}

export function QuestionCard(handle: Handle<{ target: SessionTarget; questions: Question[] }>) {
  let answers: QuestionAnswer[] = handle.props.questions.map(() => ({ selected: [], other: '' }))
  let submitting = false
  let stalled = false
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  handle.signal.addEventListener('abort', () => clearTimeout(retryTimer))

  async function submit() {
    if (submitting) return
    submitting = true
    stalled = false
    handle.update()
    handle.queueTask(focusComposerIfLost)
    try {
      await runSteps(handle.props.target, answerPlan(handle.props.questions, answers))
      retryTimer = setTimeout(() => {
        submitting = false
        stalled = true
        handle.update()
      }, 8000)
    } catch (error) {
      toast.error('Could not send your answer', errorMessage(error))
      submitting = false
      handle.update()
    }
  }

  function choose(questionIndex: number, optionIndex: number) {
    let question = handle.props.questions[questionIndex]
    let answer = answers[questionIndex]
    if (question.multiSelect) {
      answer.selected = answer.selected.includes(optionIndex) ? answer.selected.filter((value) => value !== optionIndex) : [...answer.selected, optionIndex]
    } else {
      answer.selected = [optionIndex]
      answer.other = ''
    }
    handle.update()
    let lone = handle.props.questions.length === 1 && !question.multiSelect
    if (lone) submit()
  }

  return () => {
    let { questions } = handle.props
    if (submitting) return <SendingAnswers pairs={answerSummary(questions, answers)} />
    let ready = questions.every((question, index) => answerComplete(question, answers[index]))
    let lone = questions.length === 1 && !questions[0].multiSelect
    return (
      <div class="ask" role="group" aria-label="Claude has a question" data-busy={submitting ? '' : undefined}>
        <div class="ask-head">
          <Icon name="help" size={15} />
          <span>Claude needs your input</span>
        </div>
        {questions.map((question, questionIndex) => {
          let answer = answers[questionIndex]
          return (
            <fieldset key={questionIndex} class="ask-question" disabled={submitting}>
              <legend class="ask-legend">
                {question.header && <span class="ask-chip">{question.header}</span>}
                <span class="ask-text">{question.question}</span>
              </legend>
              {question.multiSelect && <div class="ask-hint">Select all that apply</div>}
              <div class="ask-options">
                {question.options.slice(0, maxQuestionOptions).map((option, optionIndex) => {
                  let selected = answer.selected.includes(optionIndex)
                  return (
                    <button
                      key={optionIndex}
                      type="button"
                      class="ask-option"
                      role={question.multiSelect ? 'checkbox' : 'radio'}
                      aria-checked={selected ? 'true' : 'false'}
                      data-selected={selected ? '' : undefined}
                      mix={on('click', () => choose(questionIndex, optionIndex))}
                    >
                      <span class={question.multiSelect ? 'ask-box' : 'ask-radio'} aria-hidden="true">
                        {selected && <Icon name="check" size={11} />}
                      </span>
                      <span class="ask-option-body">
                        <span class="ask-option-label">{option.label}</span>
                        {option.description && <span class="ask-option-description">{option.description}</span>}
                      </span>
                      <kbd class="ask-key">{optionIndex + 1}</kbd>
                    </button>
                  )
                })}
                {!question.multiSelect && (
                  <input
                    class={answer.other.trim() ? 'ask-other filled' : 'ask-other'}
                    type="text"
                    placeholder="Something else…"
                    aria-label={`Other answer for ${question.question}`}
                    enterkeyhint={lone ? 'send' : undefined}
                    value={answer.other}
                    mix={[
                      on('input', (event) => {
                        answer.other = event.currentTarget.value
                        if (answer.other.trim()) answer.selected = []
                        handle.update()
                      }),
                      on('keydown', (event) => {
                        if (event.key === 'Enter' && !event.isComposing && lone && answer.other.trim()) {
                          event.preventDefault()
                          submit()
                        }
                      }),
                    ]}
                  />
                )}
              </div>
            </fieldset>
          )
        })}
        {(!lone || questions[0].options.length > 0) && (
          <div class="ask-footer">
            <span class="ask-footnote">{submitting ? 'Sending to Claude…' : stalled ? 'No reply yet. Try again, or use the terminal.' : lone ? 'Pick one, or type your own answer' : 'Answer each question, then send'}</span>
            <button type="button" class="btn btn-primary btn-sm" disabled={!ready || submitting} mix={on('click', submit)}>
              {submitting ? <Spinner size={13} /> : <Icon name="cornerDownLeft" size={13} />}
              {lone ? 'Send' : 'Send answers'}
            </button>
          </div>
        )}
      </div>
    )
  }
}

export function AnsweredCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; pending: boolean; target: SessionTarget; readOnly?: boolean }>) {
  return () => {
    let { event, result, pending, target, readOnly } = handle.props
    let questions = parseQuestions(event.input) ?? []
    if (!result && pending && questions.length) return <QuestionCard target={target} questions={questions} />
    if (!result || result.isError) {
      return (
        <div class="ask-done muted-card">
          <Icon name="help" size={14} />
          <span>{result?.isError ? 'Question dismissed' : 'Question went unanswered'}</span>
          <span class="ask-done-detail">{questions.map((question) => question.question).join(' · ')}</span>
        </div>
      )
    }
    let answers = parseAnswers(result.text)
    return (
      <div class="ask-done">
        <div class="ask-done-head">
          <Icon name="check" size={14} />
          <span>{readOnly ? 'Answered' : 'You answered'}</span>
        </div>
        {answers.length > 0 ? (
          <dl class="ask-pairs">
            {answers.map((pair, index) => (
              <div key={index}>
                <dt>{pair.question}</dt>
                <dd>{pair.answer}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <div class="ask-done-detail">{result.text}</div>
        )}
      </div>
    )
  }
}

function SendingAnswers(handle: Handle<{ pairs: { question: string; answer: string }[] }>) {
  return () => (
    <div class="ask-done is-sending" role="status">
      <div class="ask-done-head">
        <Spinner size={12} />
        <span>Sending your answer…</span>
      </div>
      <dl class="ask-pairs">
        {handle.props.pairs.map((pair, index) => (
          <div key={index}>
            <dt>{pair.question}</dt>
            <dd>{pair.answer}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

const fallbackKeys: { label: string; keys: string[]; title: string }[] = [
  { label: '1', keys: ['1'], title: 'Choose option 1' },
  { label: '2', keys: ['2'], title: 'Choose option 2' },
  { label: 'Enter', keys: ['Enter'], title: 'Confirm the highlighted choice' },
]

const answerGraceMs = 5000

const screenKeys: { label: string; keys: string[]; title: string }[] = [
  { label: '↑', keys: ['Up'], title: 'Up' },
  { label: '↓', keys: ['Down'], title: 'Down' },
  { label: '←', keys: ['Left'], title: 'Left' },
  { label: '→', keys: ['Right'], title: 'Right' },
  { label: 'Enter', keys: ['Enter'], title: 'Enter' },
  { label: 'Space', keys: ['Space'], title: 'Space, to toggle a checkbox' },
  { label: 'Tab', keys: ['Tab'], title: 'Tab' },
]

function ScreenLines(handle: Handle<{ lines: string[] }>) {
  return () => (
    <pre class="prompt-screen" aria-label="What Claude Code shows">
      {handle.props.lines.map((line, index) => (
        <span key={index} class={/^\s*❯/.test(line) ? 'prompt-screen-line is-current' : 'prompt-screen-line'}>
          {line || ' '}
        </span>
      ))}
    </pre>
  )
}

function optionKeys(option: SessionPromptOption) {
  return option.keys ?? (option.key && option.key.length === 1 ? [option.key] : [])
}

function typedOptionKeys(prompt: SessionPrompt | undefined) {
  let option = prompt?.options.find(isTypedOption)
  return option ? optionKeys(option) : []
}

export function isTypedOption(option: SessionPromptOption) {
  return /^(type something|tell claude what to change)\b/i.test(option.label.trim())
}

function focusComposer() {
  if (document.activeElement !== document.body && document.activeElement !== null) return
  document.querySelector<HTMLTextAreaElement>('.transcript-dock textarea')?.focus({ preventScroll: true })
}

const emptyPromptRereads = 4
const emptyPromptRereadMs = 400

export function PromptBanner(
  handle: Handle<{ target: SessionTarget; detail?: string; tool?: SessionEvent; plan?: string; concealed?: boolean; onSettled?: () => void; onResize?: () => void; onAsking?: (asking: boolean) => void; onAnswered?: (answered: boolean) => void }>,
) {
  let sending = false
  let loaded = false
  let loadingSlowly = false
  let prompt: SessionPrompt | undefined
  let answered: { label: string; signature: string; at: number } | undefined
  let closed = false
  let closesAt = 0
  let typing = false
  let typed = ''
  let typedField: HTMLInputElement | null = null
  let closeTimer: ReturnType<typeof setTimeout> | undefined
  let countdown: ReturnType<typeof setInterval> | undefined
  let emptyReads = 0
  let rereadTimer: ReturnType<typeof setTimeout> | undefined
  let slowTimer =
    typeof window === 'undefined'
      ? undefined
      : setTimeout(() => {
          loadingSlowly = true
          if (!loaded) handle.update()
        }, slowAfterMs)
  handle.signal.addEventListener('abort', () => {
    clearTimeout(closeTimer)
    clearInterval(countdown)
    clearTimeout(slowTimer)
    clearTimeout(rereadTimer)
  })

  function trackCountdown(next: SessionPrompt) {
    clearTimeout(closeTimer)
    clearInterval(countdown)
    closesAt = next.closesIn ? Date.now() + next.closesIn * 1000 : 0
    if (!next.closesIn) return
    closeTimer = setTimeout(load, next.closesIn * 1000 + 600)
    countdown = setInterval(() => handle.update(), 1000)
  }

  async function load(signal?: AbortSignal) {
    try {
      let next = await fetchPrompt(handle.props.target, signal)
      if (handle.signal.aborted) return
      let signature = promptSignature(next)
      if (!signature && !prompt && !handle.props.tool && emptyReads < emptyPromptRereads) {
        emptyReads++
        clearTimeout(rereadTimer)
        rereadTimer = setTimeout(() => load(), emptyPromptRereadMs)
        return
      }
      if (!signature && promptSignature(prompt)) {
        closed = true
        handle.props.onSettled?.()
      }
      if (signature) closed = false
      if (answered && ((signature && signature !== answered.signature) || Date.now() - answered.at > answerGraceMs)) answered = undefined
      if (signature && !answered) handle.props.onAnswered?.(false)
      trackCountdown(next)
      if (promptSignature(next) !== promptSignature(prompt)) handle.queueTask(() => handle.props.onResize?.())
      prompt = next
      handle.props.onAsking?.(asksQuestion(next))
    } catch {}
    if (!loaded) handle.queueTask(() => handle.props.onResize?.())
    loaded = true
    handle.update()
  }

  handle.queueTask(() => pollWhileVisible(1500, load, handle.signal))

  function shownQuestion() {
    return prompt && prompt.options.length > 0 ? { title: prompt.title ?? '', question: prompt.question ?? '', options: prompt.options.map((option) => option.label) } : undefined
  }

  async function press(keys: string[], label: string) {
    let shown = shownQuestion()
    await answer(label, () => sendKeys(handle.props.target, keys, shown))
  }

  async function nudge(keys: string[]) {
    if (sending) return
    sending = true
    handle.update()
    try {
      await sendKeys(handle.props.target, keys)
      await new Promise((resolve) => setTimeout(resolve, 250))
      await load()
    } catch (error) {
      toast.error('Could not send the key', errorMessage(error))
    }
    sending = false
    handle.update()
  }

  function sendField(label: string) {
    let text = typed.trim()
    if (!text) return
    answer(label, () => sendText(handle.props.target, text))
  }

  async function answer(label: string, send: () => Promise<void>) {
    if (sending || answered) return
    let focusWasInBanner = document.activeElement instanceof HTMLElement && document.activeElement.closest('.prompt-banner') !== null
    sending = true
    answered = { label, signature: promptSignature(prompt), at: Date.now() }
    handle.props.onAnswered?.(true)
    handle.update()
    if (focusWasInBanner && prefersAutofocus()) handle.queueTask(focusComposer)
    try {
      await send()
      typing = false
      typed = ''
      handle.props.onSettled?.()
      await load()
    } catch (error) {
      answered = undefined
      handle.props.onAnswered?.(false)
      toast.error('Could not send your answer', errorMessage(error))
      await load().catch(() => {})
    }
    sending = false
    handle.update()
  }

  function startTyping() {
    typing = true
    handle.update()
    handle.queueTask(() => {
      typedField?.focus()
      handle.props.onResize?.()
    })
  }

  function sendTyped() {
    let text = typed.trim()
    if (!text) return
    let shown = shownQuestion()
    let keys = typedOptionKeys(prompt)
    answer(text, async () => {
      if (keys.length) await sendKeys(handle.props.target, keys, shown)
      await sendText(handle.props.target, text, keys.length ? undefined : shown)
    })
  }

  function renderInput(current: SessionPrompt) {
    let signIn = signInLink(current.links)
    let others = (current.links ?? []).filter((link) => link !== signIn)
    return (
      <div class="prompt-banner prompt-banner-input" role="status">
        <div class="prompt-banner-text">
          <Icon name={signIn ? 'key' : 'help'} size={15} />
          <div>
            <div class="prompt-banner-title">{current.title || current.question || 'Claude Code is asking for input'}</div>
            {signIn ? (
              <ol class="prompt-steps">
                <li>
                  <a class="btn btn-primary btn-sm" href={signIn} target="_blank" rel="noopener noreferrer">
                    <Icon name="external" size={13} />
                    Open the sign-in page
                  </a>
                </li>
                <li>Sign in and approve. Your browser then lands on a page that cannot load, because it points at the sandbox’s localhost. That is expected.</li>
                <li>Copy that page’s full address from the address bar and paste it here.</li>
              </ol>
            ) : (
              <>
                {[...(current.body ?? []), ...(current.title && current.question ? [current.question] : [])].map((text, index) => (
                  <p key={index} class="prompt-banner-body">
                    {text}
                  </p>
                ))}
              </>
            )}
            {current.problem && (
              <p class="prompt-problem" role="alert">
                {current.problem}
              </p>
            )}
            {others.map((link) => (
              <a key={link} class="prompt-link" href={link} target="_blank" rel="noopener noreferrer">
                {link}
              </a>
            ))}
          </div>
        </div>
        <form
          class="prompt-typed"
          mix={on('submit', (event) => {
            event.preventDefault()
            sendField(signIn ? 'Sent the sign-in address to Claude Code' : typed.trim())
          })}
        >
          <input
            class="prompt-typed-input"
            type="text"
            placeholder={signIn ? 'http://localhost:…/callback?code=…' : 'Type your answer…'}
            aria-label={signIn ? 'Address of the page you landed on' : 'Your answer'}
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            enterkeyhint="send"
            value={typed}
            disabled={sending}
            mix={on('input', (event) => {
              typed = event.currentTarget.value
              handle.update()
            })}
          />
          <button type="submit" class="btn btn-primary btn-sm" disabled={sending || !typed.trim()}>
            <Icon name="cornerDownLeft" size={13} />
            Send
          </button>
        </form>
        <div class="prompt-banner-keys">
          <button type="button" class="quick-key" disabled={sending} mix={on('click', () => press(['Escape'], 'Back'))}>
            Esc
          </button>
        </div>
      </div>
    )
  }

  function renderScreen(lines: string[]) {
    return (
      <div class="prompt-banner prompt-banner-screen" role="status">
        <div class="prompt-banner-text">
          <Icon name="terminal" size={15} />
          <div class="prompt-banner-title">Claude Code is showing a menu</div>
        </div>
        <ScreenLines lines={lines} />
        <div class="prompt-screen-keys" role="toolbar" aria-label="Keys">
          {screenKeys.map((key) => (
            <button key={key.label} type="button" class="quick-key" title={key.title} disabled={sending} mix={on('click', () => nudge(key.keys))}>
              {key.label}
            </button>
          ))}
          <button type="button" class="quick-key" title="Escape, to go back or close" disabled={sending} mix={on('click', () => nudge(['Escape']))}>
            Esc
          </button>
        </div>
        <form
          class="prompt-typed"
          mix={on('submit', (event) => {
            event.preventDefault()
            sendField(typed.trim())
          })}
        >
          <input
            class="prompt-typed-input"
            type="text"
            placeholder="Type into the menu and press Enter…"
            aria-label="Text to type into the menu"
            autocomplete="off"
            enterkeyhint="send"
            value={typed}
            disabled={sending}
            mix={on('input', (event) => {
              typed = event.currentTarget.value
              handle.update()
            })}
          />
          <button type="submit" class="btn btn-sm" disabled={sending || !typed.trim()}>
            Send
          </button>
        </form>
      </div>
    )
  }

  function renderAsk(current: SessionPrompt, options: SessionPromptOption[]) {
    let header = (current.title ?? '').replace(/^Ask · /, '')
    let choices = options.filter((option) => !isTypedOption(option) && !optionKeys(option).includes('Escape'))
    let typedChoice = options.some(isTypedOption)
    return (
      <div class="ask" role="group" aria-label="Claude has a question">
        <div class="ask-head">
          <Icon name="help" size={15} />
          <span>Claude needs your input</span>
        </div>
        <fieldset class="ask-question" disabled={sending}>
          <legend class="ask-legend">
            {header && <span class="ask-chip">{header}</span>}
            <span class="ask-text">{current.question}</span>
          </legend>
          <div class="ask-options">
            {choices.map((option, index) => (
              <button
                key={`${index}:${option.label}`}
                type="button"
                class="ask-option"
                role="radio"
                aria-checked="false"
                mix={on('click', () => press(optionKeys(option), option.label))}
              >
                <span class="ask-radio" aria-hidden="true" />
                <span class="ask-option-body">
                  <span class="ask-option-label">{option.label}</span>
                  {option.detail && <span class="ask-option-description">{option.detail}</span>}
                </span>
                {option.key && <kbd class="ask-key">{option.key}</kbd>}
              </button>
            ))}
            {typedChoice && (
              <input
                class={typed.trim() ? 'ask-other filled' : 'ask-other'}
                type="text"
                placeholder="Something else…"
                aria-label={`Other answer for ${current.question}`}
                enterkeyhint="send"
                value={typed}
                mix={[
                  on('input', (event) => {
                    typed = event.currentTarget.value
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (event.key !== 'Enter' || event.isComposing) return
                    event.preventDefault()
                    sendTyped()
                  }),
                ]}
              />
            )}
          </div>
        </fieldset>
        <div class="ask-footer">
          <span class="ask-footnote">Pick one, or type your own answer</span>
          <button type="button" class="btn btn-primary btn-sm" disabled={sending || !typed.trim()} mix={on('click', sendTyped)}>
            <Icon name="cornerDownLeft" size={13} />
            Send
          </button>
        </div>
      </div>
    )
  }

  function renderBanner() {
    let { tool, detail } = handle.props
    if (answered || closed) {
      return (
        <div class="prompt-banner is-settled" role="status">
          <div class="prompt-banner-text">
            <Icon name={answered ? 'check' : 'help'} size={15} />
            <div class="prompt-banner-detail">
              {answered ? (
                answered.label.startsWith('Sent ') ? (
                  answered.label
                ) : (
                  <>
                    You chose <strong>{answered.label}</strong>
                  </>
                )
              ) : (
                'The dialog closed'
              )}
            </div>
          </div>
          <Spinner size={13} />
        </div>
      )
    }
    if (!loaded) {
      if (!loadingSlowly) return null
      return (
        <div class="prompt-banner is-settled" role="status">
          <div class="prompt-banner-text">
            <Icon name="help" size={15} />
            <div class="prompt-banner-detail">Reading what Claude is asking…</div>
          </div>
          <Spinner size={13} />
        </div>
      )
    }
    if (!tool && prompt?.input) return renderInput(prompt)
    if (!tool && prompt && prompt.options.length === 0 && prompt.screen?.length) return renderScreen(prompt.screen)
    let options = (prompt?.options ?? []).filter((option) => optionKeys(option).length > 0)
    if (prompt && asksQuestion(prompt) && (!tool || toolKind(tool.tool) === 'question') && !options.some((option) => /^\[.?\]/.test(option.label))) return renderAsk(prompt, options)
    let plan = (tool?.tool === 'ExitPlanMode' ? handle.props.plan : '') || prompt?.plan || ''
    let planTool = tool?.tool === 'ExitPlanMode' || !!plan
    let permission = planTool ? undefined : tool
    let command = permission ? toolCommand(permission.input) : ''
    let heading = planTool ? 'Approve Claude’s plan?' : permission ? `Approve: ${toolPhrase(permission, 'running').toLowerCase()}?` : prompt?.title || prompt?.question || 'Claude is waiting for you'
    let paragraphs = permission || plan ? [] : [...(prompt?.body ?? []), ...(prompt?.title && prompt.question && !planTool ? [prompt.question] : [])]
    let secondsLeft = closesAt ? Math.max(0, Math.ceil((closesAt - Date.now()) / 1000)) : 0
    return (
      <div class={plan ? 'prompt-banner has-plan' : 'prompt-banner'} role="status">
        <div class="prompt-banner-text">
          <Icon name="help" size={15} />
          <div class="prompt-banner-main">
            <div class="prompt-banner-title">{heading}</div>
            {plan && (
              <div class="prompt-banner-plan md">
                <Markdown blocks={parseMarkdown(plan)} />
              </div>
            )}
            {command && <code class="prompt-banner-command">{command}</code>}
            {paragraphs.map((text, index) => (
              <p key={index} class="prompt-banner-body">
                {text}
              </p>
            ))}
            {!options.length && <div class="prompt-banner-detail">{`${detail || 'Input needed'}. Pick a key to answer it.`}</div>}
          </div>
        </div>
        {options.length > 0 ? (
          <div class="prompt-options">
            {options.map((option, index) =>
              isTypedOption(option) && typing ? (
                <form
                  key={`${index}:${option.label}`}
                  class="prompt-typed"
                  mix={on('submit', (event) => {
                    event.preventDefault()
                    sendTyped()
                  })}
                >
                  {option.key ? <kbd>{option.key}</kbd> : <span class="prompt-option-mark" aria-hidden="true" />}
                  <input
                    class="prompt-typed-input"
                    type="text"
                    placeholder="Type your answer…"
                    aria-label="Your answer"
                    enterkeyhint="send"
                    value={typed}
                    disabled={sending}
                    mix={[
                      ref((node) => {
                        typedField = node
                      }),
                      on('input', (event) => {
                        typed = event.currentTarget.value
                        handle.update()
                      }),
                      on('keydown', (event) => {
                        if (event.key !== 'Escape') return
                        typing = false
                        handle.update()
                      }),
                    ]}
                  />
                  <button type="submit" class="btn btn-primary btn-sm" disabled={sending || !typed.trim()}>
                    <Icon name="cornerDownLeft" size={13} />
                    Send
                  </button>
                </form>
              ) : (
                <button
                  key={`${index}:${option.label}`}
                  type="button"
                  class={option.selected ? 'prompt-option is-default' : 'prompt-option'}
                  disabled={sending}
                  mix={on('click', () => (isTypedOption(option) ? startTyping() : press(optionKeys(option), option.label)))}
                >
                  {option.key ? <kbd>{option.key}</kbd> : <span class="prompt-option-mark" aria-hidden="true" />}
                  <span class="prompt-option-text">
                    <span>{option.label === '(current)' ? 'Now' : option.label}</span>
                    {option.label === '(current)' && !option.detail && <span class="prompt-option-detail">Keep the conversation as it is</span>}
                    {option.detail && <span class="prompt-option-detail">{option.detail}</span>}
                  </span>
                </button>
              ),
            )}
            <button type="button" class="prompt-option prompt-option-cancel" disabled={sending} mix={on('click', () => press(['Escape'], 'Cancel'))}>
              <kbd>Esc</kbd>
              <span>Cancel</span>
            </button>
            {secondsLeft > 0 && <div class="prompt-banner-countdown">{`Closes on its own in ${secondsLeft}s`}</div>}
          </div>
        ) : (
          <div class="prompt-banner-keys">
            {fallbackKeys.map((key) => (
              <button key={key.label} type="button" class="quick-key" title={key.title} disabled={sending} mix={on('click', () => press(key.keys, key.label))}>
                {key.label}
              </button>
            ))}
            <button type="button" class="quick-key" title="Cancel" disabled={sending} mix={on('click', () => press(['Escape'], 'Esc'))}>
              Esc
            </button>
          </div>
        )}
      </div>
    )
  }

  return () => (handle.props.concealed ? <div hidden>{renderBanner()}</div> : renderBanner())
}
