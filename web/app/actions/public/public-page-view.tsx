import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import { pageHref } from './page-format.ts'
import { MarkdownText, Stats, Table } from './page-sections.tsx'
import type { ExtensionPage, PageRef, PageSection } from './types.ts'

export function sectionAnchor(title: string, index: number) {
  let slug = title
    .toLowerCase()
    .replace(/^\d+[.)]\s*/, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
  return slug || `section-${index + 1}`
}

function anchors(sections: PageSection[]) {
  let seen = new Set<string>()
  return sections.map((section, index) => {
    if (!section.title) return ''
    let anchor = sectionAnchor(section.title, index)
    while (seen.has(anchor)) anchor = `${anchor}-${index + 1}`
    seen.add(anchor)
    return anchor
  })
}

export function PublicPageLinks(handle: Handle<{ pages?: PageRef[]; current?: string; class?: string }>) {
  return () => {
    let { pages, current } = handle.props
    if (!pages || pages.length === 0) return null
    return (
      <nav class={handle.props.class ?? 'public-links'} aria-label="About this server">
        {pages.map((page) => (
          <a key={page.id} href={pageHref(page)} aria-current={page.id === current ? 'page' : undefined}>
            {page.title}
          </a>
        ))}
      </nav>
    )
  }
}

export function PublicPageView(handle: Handle<{ id: string; title: string; page: ExtensionPage | null; error?: string; pages: PageRef[] }>) {
  return () => {
    let { id, title, page, error, pages } = handle.props
    let sections = page?.sections ?? []
    let lead = sections[0] && !sections[0].title && !sections[0].table && !sections[0].stats?.length ? sections[0] : null
    let body = lead ? sections.slice(1) : sections
    let ids = anchors(body)
    let contents = body.map((section, index) => ({ title: section.title ?? '', anchor: ids[index] })).filter((entry) => entry.title)
    return (
      <div class="page doc-page">
        <article class="doc">
          <header class="doc-head">
            <h1 class="doc-title">{page?.title || title}</h1>
            {lead?.note && <p class="doc-updated">{lead.note}</p>}
            {lead?.text && <MarkdownText class="doc-lead" text={lead.text} />}
          </header>
          {!page && (
            <div class="callout danger" role="alert">
              <Icon name="alert" />
              <span>{error || `${title} is unavailable right now. Try again in a minute.`}</span>
            </div>
          )}
          {contents.length >= 4 && (
            <nav class="doc-contents" aria-label="On this page">
              <span class="doc-contents-label">On this page</span>
              <ol>
                {contents.map((entry) => (
                  <li key={entry.anchor}>
                    <a href={`#${entry.anchor}`}>{entry.title}</a>
                  </li>
                ))}
              </ol>
            </nav>
          )}
          {body.map((section, index) => (
            <section key={index} class={section.tone ? `doc-section tone-${section.tone}` : 'doc-section'} id={ids[index] || undefined}>
              {section.title && (
                <h2 class="doc-section-title">
                  <a class="doc-anchor" href={`#${ids[index]}`}>
                    {section.title}
                  </a>
                </h2>
              )}
              {section.note && <p class="doc-section-note">{section.note}</p>}
              {section.text && <MarkdownText class="doc-md" text={section.text} />}
              {section.stats && section.stats.length > 0 && <Stats stats={section.stats} />}
              {section.table && <Table table={section.table} />}
              {section.footnote && <MarkdownText class="doc-footnote" text={section.footnote} />}
            </section>
          ))}
          <PublicPageLinks pages={pages} current={id} class="public-links doc-foot" />
        </article>
      </div>
    )
  }
}
