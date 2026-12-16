import type { Handle, RemixNode } from 'remix/component'

import { FileLinkCard } from './file-link-card.tsx'
import { fileLinkTarget } from './file-links.ts'
import { linkWithoutPreviewToken, localPortLink } from './local-links.ts'
import { parseInline, type Block, type Inline } from './markdown.ts'
import { currentSessionSandbox } from './session-images.tsx'
import { ThreadLink } from './thread-link.tsx'
import { threadLink } from './thread-links.ts'
import { CopyButton } from './ui.tsx'

function isBareLink(node: Extract<Inline, { kind: 'link' }>) {
  let [only] = node.children
  return node.children.length === 1 && only.kind === 'text' && only.text === node.href
}

function isSitePath(href: string) {
  return href.startsWith('/') && !href.startsWith('//') && !href.includes('\\')
}

function renderInline(nodes: Inline[]): RemixNode[] {
  return nodes.map((node, index) => {
    if (node.kind === 'text') return node.text
    if (node.kind === 'code') return <code key={index}>{node.text}</code>
    if (node.kind === 'strong') return <strong key={index}>{renderInline(node.children)}</strong>
    if (node.kind === 'em') return <em key={index}>{renderInline(node.children)}</em>
    let thread = typeof location === 'undefined' ? null : threadLink(node.href, location.origin)
    if (thread) return <ThreadLink key={index} target={thread} label={isBareLink(node) ? null : renderInline(node.children)} />
    let file = typeof location === 'undefined' ? null : fileLinkTarget(node.href, location.origin)
    if (file) return <FileLinkCard key={index} target={file} />
    let sandboxLink = localPortLink(node.href, currentSessionSandbox())
    if (sandboxLink) {
      return (
        <a key={index} class="link" href={sandboxLink} target="_blank" rel="noopener" title="Opens this port of the sandbox through a private preview link">
          {renderInline(node.children)}
        </a>
      )
    }
    if (isSitePath(node.href)) {
      return (
        <a key={index} class="link" href={node.href}>
          {renderInline(node.children)}
        </a>
      )
    }
    let privatePreview = isBareLink(node) ? linkWithoutPreviewToken(node.href) : null
    return (
      <a
        key={index}
        class="link"
        href={node.href}
        target="_blank"
        rel="noopener noreferrer"
        title={privatePreview ? 'Private preview link: it carries a signed token, so anyone you give the full link can open it' : undefined}
      >
        {privatePreview ?? renderInline(node.children)}
      </a>
    )
  })
}

export function inline(text: string) {
  return renderInline(parseInline(text))
}

export function Markdown(handle: Handle<{ blocks: Block[] }>) {
  return () => (
    <>
      {handle.props.blocks.map((block, index) => {
        if (block.kind === 'paragraph') return <p key={index}>{inline(block.text)}</p>
        if (block.kind === 'heading') return block.level <= 2 ? <h3 key={index}>{inline(block.text)}</h3> : <h4 key={index}>{inline(block.text)}</h4>
        if (block.kind === 'rule') return <hr key={index} />
        if (block.kind === 'quote') return <blockquote key={index}>{inline(block.text)}</blockquote>
        if (block.kind === 'pre') {
          return (
            <pre key={index} class="md-table">
              {block.text}
            </pre>
          )
        }
        if (block.kind === 'table') {
          return (
            <div key={index} class="md-table-wrap">
              <table class="md-grid">
                <thead>
                  <tr>
                    {block.header.map((cell, cellIndex) => (
                      <th key={cellIndex} style={{ textAlign: block.align[cellIndex] }}>
                        {inline(cell)}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {block.rows.map((row, rowIndex) => (
                    <tr key={rowIndex}>
                      {row.map((cell, cellIndex) => (
                        <td key={cellIndex} style={{ textAlign: block.align[cellIndex] }}>
                          {inline(cell)}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        }
        if (block.kind === 'code') {
          return (
            <div key={index} class="md-code">
              {block.lang && <span class="md-code-lang">{block.lang}</span>}
              <pre>
                <code>{block.code}</code>
              </pre>
              <CopyButton value={block.code} name={block.lang ? `Copy ${block.lang} code` : 'Copy code'} />
            </div>
          )
        }
        let items = block.items.map((item, itemIndex) => (
          <li key={itemIndex} style={item.depth ? { marginLeft: `${item.depth * 18}px` } : undefined}>
            {inline(item.text)}
          </li>
        ))
        return block.ordered ? (
          <ol key={index} start={block.start}>
            {items}
          </ol>
        ) : (
          <ul key={index}>{items}</ul>
        )
      })}
    </>
  )
}
