export type SwitcherOption<Session, Setting> = { kind: 'session'; session: Session; sessionIndex: number } | { kind: 'setting'; setting: Setting }

export function switcherOptions<Session, Setting>(sessions: Session[], suggestedFrom: number, settings: Setting[]) {
  let typedCount = suggestedFrom >= 0 ? suggestedFrom : sessions.length
  let asOption = (session: Session, sessionIndex: number): SwitcherOption<Session, Setting> => ({ kind: 'session', session, sessionIndex })
  let typed = sessions.slice(0, typedCount).map((session, index) => asOption(session, index))
  let suggested = sessions.slice(typedCount).map((session, index) => asOption(session, typedCount + index))
  let found: SwitcherOption<Session, Setting>[] = settings.map((setting) => ({ kind: 'setting', setting }))
  return {
    options: [...typed, ...found, ...suggested],
    settingsFrom: found.length > 0 ? typed.length : -1,
    suggestedFrom: suggested.length > 0 ? typed.length + found.length : -1,
  }
}
