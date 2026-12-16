import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { toast } from './toast.ts'
import type { DatabaseSettings } from './types.ts'
import { ErrorText, Spinner } from './ui.tsx'

export function databaseSummary(database: DatabaseSettings): string {
  if (database.engine === 'postgres') return `Postgres at ${database.location}.`
  return `SQLite on the server's disk, in ${database.location}.`
}

export function DatabaseCard(handle: Handle<{ database: DatabaseSettings; onSaved: (database: DatabaseSettings) => void }>) {
  let busy = false
  let error: string | null = null
  let engine: DatabaseSettings['engine'] | null = null

  async function save(form: HTMLFormElement) {
    let data = new FormData(form)
    let target = String(data.get('engine') ?? 'sqlite') as DatabaseSettings['engine']
    let url = String(data.get('url') ?? '').trim()
    if (target === 'postgres' && !/^postgres(ql)?:\/\//.test(url)) {
      error = 'Paste a connection string that starts with postgresql://'
      handle.update()
      return
    }
    busy = true
    error = null
    handle.update()
    try {
      let saved = await api<DatabaseSettings>('/api/v1/admin/database', { method: 'PUT', body: { engine: target, url } })
      toast.success('Database switched', `${databaseSummary(saved)} ${saved.copied ?? 0} rows copied.`)
      engine = null
      let urlField = form.elements.namedItem('url')
      if (urlField instanceof HTMLInputElement) urlField.value = ''
      let select = form.elements.namedItem('engine')
      if (select instanceof HTMLSelectElement) select.value = saved.engine
      handle.props.onSaved(saved)
    } catch (err) {
      error = errorMessage(err)
    } finally {
      busy = false
      handle.update()
    }
  }

  return () => {
    let database = handle.props.database
    let chosen = engine ?? database.engine
    let switching = chosen !== database.engine || chosen === 'postgres'
    return (
      <section class="card" aria-labelledby="database-title">
        <form
          mix={on('submit', (event) => {
            event.preventDefault()
            save(event.currentTarget)
          })}
        >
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
            <>
              <div class="card-body stack">
                <label class="field">
                  <span class="label">Where ent keeps its data</span>
                  <select
                    class="select"
                    name="engine"
                    mix={on('change', (event) => {
                      engine = (event.currentTarget as HTMLSelectElement).value as DatabaseSettings['engine']
                      handle.update()
                    })}
                  >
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
                    <input class="input" name="url" type="password" autocomplete="off" spellcheck={false} placeholder="postgresql://user:password@host:5432/postgres" />
                  </label>
                )}
                <p class="hint">
                  Switching copies everything into the new database, then uses it. The server pauses for the few seconds the copy takes, and nothing is deleted: the old database stays as it is. The connection string is kept on the server next to the secret key.
                </p>
                <ErrorText message={error} />
              </div>
              <div class="card-footer">
                <button type="submit" class="btn btn-primary" disabled={busy || !switching}>
                  {busy && <Spinner />}
                  Copy and switch
                </button>
              </div>
            </>
          )}
        </form>
      </section>
    )
  }
}
