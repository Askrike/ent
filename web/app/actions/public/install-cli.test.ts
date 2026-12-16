import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { cliPlatformOf, installCliCommand } from './install-cli.ts'

describe('ent CLI install command', () => {
  it('picks PowerShell for Windows and the shell script for everything else', () => {
    assert.equal(cliPlatformOf('Windows'), 'windows')
    assert.equal(cliPlatformOf('Win32'), 'windows')
    assert.equal(cliPlatformOf('macOS'), 'unix')
    assert.equal(cliPlatformOf('MacIntel'), 'unix')
    assert.equal(cliPlatformOf('Linux x86_64'), 'unix')
    assert.equal(cliPlatformOf('', 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)'), 'windows')
    assert.equal(cliPlatformOf('', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)'), 'unix')
  })

  it('points the command at this server', () => {
    assert.equal(installCliCommand('unix', 'https://ent.example.com'), 'curl -fsSL https://ent.example.com/install-cli.sh | sh')
    assert.equal(installCliCommand('windows', 'https://ent.example.com'), 'irm https://ent.example.com/install-cli.ps1 | iex')
  })
})
