import { createRouter, type MiddlewareContext, type RequestContext } from 'remix/router'
import { render } from 'remix/middleware/render'
import { staticFiles } from 'remix/middleware/static'

import controller, { pageNotFound } from './actions/controller.tsx'
import { assets } from './assets.ts'
import { routes } from './routes.ts'

const middleware = [staticFiles('./public', { index: false }), render({ assets })] as const

export type AppContext = MiddlewareContext<typeof middleware>

export const router = createRouter<RequestContext, typeof middleware>({ middleware, defaultHandler: pageNotFound })

declare module 'remix' {
  interface RouterTypes {
    context: AppContext
  }
}

router.map(routes, controller)
