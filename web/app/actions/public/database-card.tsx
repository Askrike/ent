import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { toast } from './toast.ts'
import type { DatabaseMigration, DatabaseSettings } from './types.ts'
import { ErrorText, Spinner } from './ui.tsx'

type Engine = DatabaseSettings['engine']

const engineNames: Record<Engine, string> = { sqlite: 'SQLite', postgres: 'Postgres' }

const farQueryMs = 10

export function databaseSummary(database: DatabaseSettings): string {
  if (database.engine === 'postgres') return `Postgres at ${database.location}.`
  return `SQLite on the server's disk, in ${database.location}.`
}

export function migrationSummary(migration: DatabaseMigration): string {
  let rows = migration.rows === 1 ? '1 row' : `${migration.rows.toLocaleString()} rows`
  let tables = migration.tables === 1 ? '1 table' : `${migration.tables} tables`
  let checked = `${rows} in ${tables} copied to ${engineNames[migration.to]} and checked value by value`
  if (migration.migrated) return `Migrated: ${checked}. The server now uses the new database; the old one is kept as it was.`
  return `Test passed: ${checked}, then undone. Nothing changed.`
}

export function DatabaseCard(handle: Handle<{ database: DatabaseSettings; onSaved: (database: DatabaseSettings) => void }>) {
  let busy: 'check' | 'migrate' | null = null
  let error: string | null = null
  let engine: Engine | null = null
  let url = ''
  let checkedFor: string | null = null
  let result: DatabaseMigration | null = null

  let target = () => `${engine ?? handle.props.database.engine}\n${url.trim()}`

  async function run(kind: 'check' | 'migrate') {
    let chosen = engine ?? handle.props.database.engine
    if (chosen === 'postgres' && !/^postgres(ql)?:\/\//.test(url.trim())) {
      error = 'Paste a connection string that starts with postgresql://'
      handle.update()
      return
    }
    busy = kind
    error = null
    handle.update()
    let body = { engine: chosen, url: url.trim() }
    try {
      if (kind === 'check') {
        let checked = await api<DatabaseSettings>('/api/v1/admin/database/check', { method: 'POST', body })
        result = checked.migration ?? null
        checkedFor = target()
      } else {
        let saved = await api<DatabaseSettings>('/api/v1/admin/database', { method: 'PUT', body })
        result = saved.migration ?? null
        toast.success('Database migrated', databaseSummary(saved))
        engine = null
        url = ''
        checkedFor = null
        handle.props.onSaved(saved)
      }
    } catch (err) {
      error = errorMessage(err)
      result = null
      checkedFor = null
    } finally {
      busy = null
      handle.update()
    }
  }

  function edited(next: { engine?: Engine; url?: string }) {
    if (next.engine) engine = next.engine
    if (next.url !== undefined) url = next.url
    if (checkedFor !== target()) {
      result = null
      error = null
    }
    handle.update()
  }

  return () => {
    let database = handle.props.database
    let chosen = engine ?? database.engine
    let movable = chosen !== database.engine || (chosen === 'postgres' && url.trim() !== '')
    let tested = checkedFor === target() && result !== null && !result.migrated
    return (
      <section class="card" aria-labelledby="database-title">
        <div class="card-header">
          <div>
            <h2 class="card-title" id="database-title">
              Database
            </h2>
            <p class="hint" style={{ marginTop: '4px' }}>
              {databaseSummary(database)}
            </p>
          </div>
        </div>
        {database.fromEnv ? (
          <div class="card-body">
            <p class="hint">Set by ENT_DATABASE_URL on the server. Change it there and restart the server.</p>
          </div>
        ) : (
          <form
            mix={on('submit', (event) => {
              event.preventDefault()
              run(tested ? 'migrate' : 'check')
            })}
          >
            <div class="card-body stack">
              <label class="field">
                <span class="label">Move ent's data to</span>
                <select class="select" name="engine" mix={on('change', (event) => edited({ engine: (event.currentTarget as HTMLSelectElement).value as Engine }))}>
                  <option value="sqlite" selected={chosen === 'sqlite'}>
                    SQLite on this server
                  </option>
                  <option value="postgres" selected={chosen === 'postgres'}>
                    Postgres (Supabase, Cloud SQL, Neon…)
                  </option>
                </select>
              </label>
              {chosen === 'postgres' && (
                <label class="field">
                  <span class="label">Connection string of an empty database</span>
                  <input
                    class="input"
                    name="url"
                    type="password"
                    autocomplete="off"
                    spellcheck={false}
                    value={url}
                    placeholder="postgresql://user:password@host:5432/postgres"
                    mix={on('input', (event) => edited({ url: (event.currentTarget as HTMLInputElement).value }))}
                  />
                </label>
              )}
              <p class="hint">
                Test first: ent copies everything into the new database, compares every row with the current one, then undoes the copy. Migrate does the same and then switches to the new database while the server runs. Requests wait the few seconds it takes, nothing is deleted, and if any check fails the server keeps its current database.
              </p>
              {result && (
                <div class={result.queryMs > farQueryMs && !result.migrated ? 'callout warn' : 'callout'} role="status">
                  <Icon name="check" />
                  <span>
                    <strong>{migrationSummary(result)}</strong>
                    {!result.migrated && result.to === 'postgres' && (
                      <>
                        {' '}
                        Each query takes about {result.queryMs.toFixed(1)} ms.
                        {result.queryMs > farQueryMs && ' That is far for ent, which runs many small queries per page: a database in the same region as this server keeps pages fast.'}
                      </>
                    )}
                  </span>
                </div>
              )}
              <ErrorText message={error} />
            </div>
            <div class="card-footer">
              <button type="button" class="btn btn-ghost" disabled={busy !== null || !movable} mix={on('click', () => run('check'))}>
                {busy === 'check' && <Spinner />}
                Test migration
              </button>
              <button type="button" class="btn btn-primary" disabled={busy !== null || !movable || !tested} title={tested ? undefined : 'Run Test migration first'} mix={on('click', () => run('migrate'))}>
                {busy === 'migrate' && <Spinner />}
                Migrate database
              </button>
            </div>
          </form>
        )}
      </section>
    )
  }
}
