import { createAssetServer } from 'remix/assets'
import { componentHmr } from 'remix/component-hmr/assets'

const rootDir = process.cwd()
const nodeEnv = process.env.NODE_ENV ?? 'development'
const isDevelopment = nodeEnv === 'development'
const isProduction = nodeEnv === 'production'
const isHmr = Boolean(isDevelopment && process.env.REMIX_NODE_HMR)

export const assets = createAssetServer({
  basePath: '/assets',
  rootDir,
  allowFiles: ['app/routes.ts', 'app/**/public/**'],
  allowPackages: ['remix', '@xterm/xterm', '@xterm/addon-fit', '@novnc/novnc'],
  denyFiles: ['app/**/*.test.*'],
  files: { extensions: ['.svg'] },
  sourceMaps: isDevelopment ? 'external' : undefined,
  minify: !isDevelopment,
  fingerprint: isProduction,
  watch: isDevelopment,
  hmr: isHmr
    ? {
        channel: async () => (await import('remix/node-hmr/runtime')).createBrowserHmrChannel(),
        moduleImporter: 'remix/multiple-import-maps-polyfill',
      }
    : undefined,
  scripts: { loaders: isHmr ? [componentHmr()] : undefined },
})

export async function documentAssets() {
  let [scriptEntry, stylesheetHref, xtermStylesheetHref] = await Promise.all([
    assets.getScriptEntry('app/actions/public/entry.ts'),
    assets.getHref('app/actions/public/app.css'),
    assets.getHref('node_modules/@xterm/xterm/css/xterm.css'),
  ])
  return { scriptEntry, stylesheetHref, xtermStylesheetHref, serviceWorker: isProduction }
}
