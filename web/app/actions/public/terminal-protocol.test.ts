import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import {
  clampFontSize,
  clipboardText,
  controlCharacter,
  extraKeyData,
  isTerminalReport,
  linkAt,
  openableUrl,
  plainPunctuation,
  showsScrollPosition,
  silentReconnectDelay,
  terminalPath,
  textLinks,
} from './terminal-protocol.ts'

describe('terminalPath', () => {
  it('reattaches to the same shell at the browser terminal size', () => {
    assert.equal(terminalPath('sb 1', 30, 100, false), '/api/v1/sandboxes/sb%201/terminal?rows=30&cols=100')
  })

  it('asks for a fresh shell only when the user starts one', () => {
    assert.equal(terminalPath('sb1', 24, 80, true), '/api/v1/sandboxes/sb1/terminal?rows=24&cols=80&fresh=1')
  })
})

describe('clipboardText', () => {
  it('decodes what tmux copies into the clipboard', () => {
    assert.equal(clipboardText(`c;${Buffer.from('héllo wörld\n').toString('base64')}`), 'héllo wörld\n')
    assert.equal(clipboardText(`;${Buffer.from('plain').toString('base64')}`), 'plain')
  })

  it('ignores clipboard queries and broken payloads', () => {
    assert.equal(clipboardText('c;?'), null)
    assert.equal(clipboardText('c;'), null)
    assert.equal(clipboardText('c;not base64!'), null)
  })
})

describe('controlCharacter', () => {
  it('turns a letter typed after Ctrl into its control code', () => {
    assert.equal(controlCharacter('c'), '\x03')
    assert.equal(controlCharacter('D'), '\x04')
    assert.equal(controlCharacter('['), '\x1b')
    assert.equal(controlCharacter(' '), '\x00')
  })

  it('leaves anything else alone', () => {
    assert.equal(controlCharacter('1'), '1')
    assert.equal(controlCharacter('ab'), 'ab')
  })
})

describe('extraKeyData', () => {
  it('follows the application cursor mode for arrows', () => {
    assert.equal(extraKeyData('up', false), '\x1b[A')
    assert.equal(extraKeyData('up', true), '\x1bOA')
    assert.equal(extraKeyData('tab', true), '\t')
  })
})

describe('textLinks', () => {
  it('finds every http and https link with its position', () => {
    let text = 'Local: http://localhost:3000/ and docs at https://example.com/a?b=1#c'
    assert.deepEqual(textLinks(text), [
      { start: 7, end: 29, url: 'http://localhost:3000/' },
      { start: 42, end: 69, url: 'https://example.com/a?b=1#c' },
    ])
  })

  it('leaves out punctuation and brackets that end the sentence around a link', () => {
    assert.deepEqual(
      textLinks('see (https://example.com/x), then https://example.com/y. Or "https://example.com/z"').map((link) => link.url),
      ['https://example.com/x', 'https://example.com/y', 'https://example.com/z'],
    )
  })

  it('keeps brackets that belong to the link', () => {
    assert.deepEqual(
      textLinks('https://en.wikipedia.org/wiki/Boat_(disambiguation)').map((link) => link.url),
      ['https://en.wikipedia.org/wiki/Boat_(disambiguation)'],
    )
  })

  it('ignores a scheme with nothing after it', () => {
    assert.deepEqual(textLinks('use http:// or https://.'), [])
  })
})

describe('linkAt', () => {
  it('returns the link under a character and nothing beside it', () => {
    let text = 'open https://example.com/x now'
    assert.equal(linkAt(text, 5), 'https://example.com/x')
    assert.equal(linkAt(text, 25), 'https://example.com/x')
    assert.equal(linkAt(text, 26), null)
    assert.equal(linkAt(text, 4), null)
  })
})

describe('openableUrl', () => {
  it('only lets web links through', () => {
    assert.equal(openableUrl('https://example.com'), 'https://example.com/')
    assert.equal(openableUrl('javascript:alert(1)'), null)
    assert.equal(openableUrl('file:///etc/passwd'), null)
    assert.equal(openableUrl('not a url'), null)
  })
})

describe('plainPunctuation', () => {
  it('turns the quotes and dashes a phone keyboard swaps in back into what a shell expects', () => {
    assert.equal(plainPunctuation('\u201c'), '"')
    assert.equal(plainPunctuation('\u201d'), '"')
    assert.equal(plainPunctuation('\u2019'), "'")
    assert.equal(plainPunctuation('\u2014'), '-')
  })

  it('leaves everything else, and pasted text, alone', () => {
    assert.equal(plainPunctuation('a'), 'a')
    assert.equal(plainPunctuation('å'), 'å')
    assert.equal(plainPunctuation('\u201chi\u201d'), '\u201chi\u201d')
  })
})

describe('isTerminalReport', () => {
  it('recognises mouse and focus reports, which are not typing', () => {
    assert.equal(isTerminalReport('\x1b[<64;10;5M'), true)
    assert.equal(isTerminalReport('\x1b[M`!!'), true)
    assert.equal(isTerminalReport('\x1b[I'), true)
    assert.equal(isTerminalReport('ls'), false)
    assert.equal(isTerminalReport('\x1b[A'), false)
  })
})

describe('showsScrollPosition', () => {
  it('sees the highlighted position tmux draws while scrolled back', () => {
    assert.equal(showsScrollPosition('285                       16:34:12 [5/284]   ', true), true)
    assert.equal(showsScrollPosition('85                                   [0/84]', true), true)
  })

  it('ignores the same text when tmux did not draw it', () => {
    assert.equal(showsScrollPosition('building [3/10]', false), false)
    assert.equal(showsScrollPosition('user@box:~$', true), false)
  })
})

describe('extra phone keys', () => {
  it('sends Ctrl-C, a backtick and a backslash', () => {
    assert.equal(extraKeyData('interrupt', false), '\x03')
    assert.equal(extraKeyData('backtick', false), '`')
    assert.equal(extraKeyData('backslash', false), '\\')
  })
})

describe('clampFontSize', () => {
  it('keeps pinch zoom within readable sizes', () => {
    assert.equal(clampFontSize(3), 9)
    assert.equal(clampFontSize(13.4), 13)
    assert.equal(clampFontSize(80), 24)
  })
})

describe('silentReconnectDelay', () => {
  it('retries quickly at first and gives up after about fifteen seconds', () => {
    let delays: number[] = []
    for (let attempt = 0; ; attempt++) {
      let delay = silentReconnectDelay(attempt)
      if (delay === null) break
      delays.push(delay)
    }
    assert.equal(delays[0], 250)
    assert.ok(delays.every((delay, i) => i === 0 || delay >= delays[i - 1]))
    let total = delays.reduce((sum, delay) => sum + delay, 0)
    assert.ok(total >= 10_000 && total <= 20_000)
  })
})
