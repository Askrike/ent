export const batApiUrl = (process.env.BAT_API_URL || 'http://127.0.0.1:8080').replace(/\/+$/, '')

export class BatApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export class BatApiUnreachable extends Error {}

export type BatApi = <T>(path: string) => Promise<T>

export function createBatApi(request: Request): BatApi {
  let headers = new Headers({ Accept: 'application/json' })
  let cookie = request.headers.get('Cookie')
  if (cookie) headers.set('Cookie', cookie)

  return async function get<T>(path: string): Promise<T> {
    let response: Response
    try {
      response = await fetch(batApiUrl + path, { headers, signal: AbortSignal.timeout(15_000) })
    } catch (error) {
      throw new BatApiUnreachable(error instanceof Error ? error.message : String(error))
    }
    if (!response.ok) {
      let message = response.statusText
      try {
        let body = (await response.json()) as { error?: string }
        if (body.error) message = body.error
      } catch {}
      throw new BatApiError(response.status, message)
    }
    return (await response.json()) as T
  }
}
