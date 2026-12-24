import SwiftUI
import UIKit
import EntKit

extension PageTone {
    var color: Color? {
        switch self {
        case .none: nil
        case .info: .accentColor
        case .success: .entSuccess
        case .warning: .entWarning
        case .error: .entDanger
        }
    }
}

struct ExtensionPageView: View {
    let account: Account
    @State private var model: PageModel
    @State private var confirming: PendingAction?
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scenePhase

    init(account: Account, ref: PageRef) {
        self.account = account
        _model = State(initialValue: PageModel(account: account, ref: ref))
    }

    var body: some View {
        Group {
            if let page = model.page {
                content(page)
            } else if let problem = model.loadError {
                ContentUnavailableView {
                    Label("Couldn’t Load \(model.title)", systemImage: "wifi.exclamationmark")
                } description: {
                    Text(problem.message)
                } actions: {
                    Button("Try Again") { Task { await model.load() } }
                        .buttonStyle(.bordered)
                    if let link = problem.link, let url = link.url {
                        Link(link.title, destination: url)
                    }
                }
            } else {
                ProgressView()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .entPageBackground()
        .navigationTitle(model.title)
        .toolbar {
            if !model.ref.path.isEmpty {
                ToolbarItem(placement: .primaryAction) {
                    SignedInLink(account: account, url: account.client.dashboardURL(model.ref.path)) {
                        Label("Open in Browser", systemImage: "safari")
                    }
                }
            }
        }
        .task {
            if model.page == nil { await model.load() }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await model.returned() } }
        }
        .failureAlert("Couldn’t Do That", failure: $model.failure)
        .confirmationDialog(
            confirming?.action.confirm ?? "",
            isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
            titleVisibility: .visible,
            presenting: confirming
        ) { pending in
            Button(pending.action.title, role: pending.action.danger ? .destructive : nil) {
                perform(pending.action, section: pending.section)
            }
        }
    }

    private func content(_ page: Page) -> some View {
        Form {
            if let notice = model.notice {
                Section {
                    Text(notice.message)
                        .foregroundStyle(notice.tone.color ?? .primary)
                        .fixedSize(horizontal: false, vertical: true)
                        .listRowBackground(PageRowBackground(tone: notice.tone))
                }
            }
            ForEach(Array(page.sections.enumerated()), id: \.offset) { index, section in
                PageSectionView(model: model, section: section, index: index, tap: tap)
            }
            if page.sections.isEmpty {
                Section {
                    Text("Nothing here yet.")
                        .foregroundStyle(.secondary)
                }
            }
        }
        .refreshable { await model.load() }
    }

    private func tap(_ action: PageAction, section: Int) {
        if action.confirm.isEmpty {
            perform(action, section: section)
        } else {
            confirming = PendingAction(action: action, section: section)
        }
    }

    private func perform(_ action: PageAction, section: Int) {
        Task {
            if let url = await model.run(action, section: section) {
                openURL(url)
            }
        }
    }
}

struct PendingAction: Identifiable {
    let action: PageAction
    let section: Int
    var id: String { "\(section)/\(action.id)" }
}

struct PageRowBackground: View {
    let tone: PageTone

    var body: some View {
        if let color = tone.color {
            Color(.secondarySystemGroupedBackground)
                .overlay(color.opacity(0.12))
        } else {
            Color(.secondarySystemGroupedBackground)
        }
    }
}

struct PageSectionView: View {
    let model: PageModel
    let section: PageSection
    let index: Int
    let tap: (PageAction, Int) -> Void

    var body: some View {
        Section {
            Group {
                if !section.text.isEmpty {
                    PageMarkdown(source: section.text)
                        .padding(.vertical, 2)
                }
                ForEach(Array(section.stats.enumerated()), id: \.offset) { _, stat in
                    PageStatRow(stat: stat)
                }
                if let table = section.table {
                    PageTableRows(table: table)
                }
                ForEach(Array(section.choices.enumerated()), id: \.offset) { _, choice in
                    PageChoiceRow(choice: choice, isRunning: { model.isRunning($0, section: index) }, busy: model.running != nil) { action in
                        tap(action, index)
                    }
                }
                ForEach(Array(section.fields.enumerated()), id: \.offset) { _, field in
                    PageFieldRow(field: field, text: Binding(
                        get: { model.value(section: index, field: field.name) },
                        set: { model.setValue($0, section: index, field: field.name) }
                    ))
                }
                ForEach(section.actions) { action in
                    PageActionButton(action: action, running: model.isRunning(action, section: index), busy: model.running != nil, wide: true) {
                        tap(action, index)
                    }
                }
            }
            .listRowBackground(PageRowBackground(tone: section.tone))
        } header: {
            if !section.title.isEmpty || !section.note.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    if !section.title.isEmpty {
                        Text(section.title)
                    }
                    if !section.note.isEmpty {
                        Text(section.note)
                            .font(.footnote)
                            .textCase(nil)
                    }
                }
            }
        } footer: {
            if !section.footnote.isEmpty {
                PageMarkdown.inline(section.footnote)
            }
        }
    }
}

struct PageMarkdown: View {
    let source: String

    static func inline(_ text: String) -> Text {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        let parsed = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
        return Text(parsed)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(Markdown.blocks(source).enumerated()), id: \.offset) { _, block in
                view(block)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func view(_ block: MarkdownBlock) -> some View {
        switch block {
        case .heading(_, let text):
            PageMarkdown.inline(text).font(.headline)
        case .paragraph(let text):
            PageMarkdown.inline(text)
        case .bullet(let depth, let marker, let text):
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(marker).foregroundStyle(.secondary)
                PageMarkdown.inline(text)
            }
            .padding(.leading, CGFloat(depth) * 16)
        case .quote(let text):
            PageMarkdown.inline(text)
                .foregroundStyle(.secondary)
                .padding(.leading, 12)
        case .code(_, let text):
            Text(text).font(.callout.monospaced())
        case .rule:
            Divider()
        case .table(let rows):
            Text(rows.map { $0.joined(separator: "  │  ") }.joined(separator: "\n"))
                .font(.callout.monospaced())
        }
    }
}

struct PageStatRow: View {
    let stat: PageStat

    var body: some View {
        LabeledContent {
            VStack(alignment: .trailing, spacing: 2) {
                Text(stat.value)
                    .font(.body.monospacedDigit().weight(.semibold))
                    .foregroundStyle(stat.tone.color ?? .primary)
                if !stat.note.isEmpty {
                    Text(stat.note)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.trailing)
                }
            }
        } label: {
            Text(stat.label)
        }
        .accessibilityElement(children: .combine)
    }
}

struct PageTableRows: View {
    let table: PageTable

    private var numeric: [PageColumn] {
        table.columns.dropFirst().filter(\.numeric)
    }

    var body: some View {
        if table.rows.isEmpty {
            Text(table.empty.isEmpty ? "Nothing yet." : table.empty)
                .foregroundStyle(.secondary)
        } else {
            if numeric.count == 1, let first = table.columns.first {
                HStack {
                    Text(first.label)
                    Spacer()
                    Text(numeric[0].label)
                }
                .font(.caption)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            }
            ForEach(Array(table.rows.enumerated()), id: \.offset) { _, row in
                if let url = row.url {
                    Link(destination: url) {
                        PageTableRowView(table: table, row: row, labelled: numeric.count > 1)
                    }
                } else {
                    PageTableRowView(table: table, row: row, labelled: numeric.count > 1)
                }
            }
        }
    }
}

struct PageTableRowView: View {
    let table: PageTable
    let row: PageTableRow
    let labelled: Bool

    var body: some View {
        let details = table.details(row)
        let figures = table.figures(row)
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text(table.title(row))
                    .fontWeight(row.strong ? .semibold : .regular)
                if !details.isEmpty {
                    Text(details.map(\.value).joined(separator: " · "))
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 2) {
                ForEach(Array(figures.enumerated()), id: \.offset) { _, cell in
                    HStack(spacing: 4) {
                        if labelled, !cell.label.isEmpty {
                            Text(cell.label)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Text(cell.value)
                            .monospacedDigit()
                            .fontWeight(row.strong ? .semibold : .regular)
                            .foregroundStyle(.primary)
                    }
                }
            }
            .multilineTextAlignment(.trailing)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(table.spoken(row))
    }
}

struct PageChoiceRow: View {
    let choice: PageChoice
    let isRunning: (PageAction) -> Bool
    let busy: Bool
    let tap: (PageAction) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(choice.title)
                        .font(.headline)
                    if !choice.detail.isEmpty {
                        Text(choice.detail)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer()
                if choice.current {
                    Image(systemName: "checkmark")
                        .foregroundStyle(.tint)
                        .font(.body.weight(.semibold))
                        .accessibilityLabel("Current")
                }
            }
            if !choice.points.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(Array(choice.points.enumerated()), id: \.offset) { _, point in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text("•").foregroundStyle(.secondary)
                            Text(point)
                        }
                        .font(.subheadline)
                        .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            if let action = choice.action {
                PageActionButton(action: action, running: isRunning(action), busy: busy, wide: false) {
                    tap(action)
                }
                .accessibilityLabel("\(action.title): \(choice.title)")
            }
        }
        .padding(.vertical, 4)
    }
}

struct PageFieldRow: View {
    let field: PageField
    @Binding var text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(field.required ? "\(field.title) (required)" : field.title)
                .font(.caption)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            TextField(field.placeholder.isEmpty ? field.title : field.placeholder, text: $text)
                .keyboardType(keyboard)
                .textContentType(field.kind == .email ? .emailAddress : nil)
                .textInputAutocapitalization(field.kind == .text ? nil : .never)
                .autocorrectionDisabled(field.kind != .text)
                .accessibilityLabel(field.title)
        }
    }

    private var keyboard: UIKeyboardType {
        switch field.kind {
        case .email: .emailAddress
        case .number: .decimalPad
        case .text: .default
        }
    }
}

struct PageActionButton: View {
    let action: PageAction
    let running: Bool
    let busy: Bool
    let wide: Bool
    let tap: () -> Void

    var body: some View {
        if action.primary {
            Button(action: tap) {
                HStack(spacing: 8) {
                    if running {
                        ProgressView()
                            .controlSize(.small)
                            .tint(Color.inkText)
                    }
                    Text(action.title)
                }
                .frame(maxWidth: wide ? .infinity : nil)
            }
            .buttonStyle(.ink)
            .disabled(action.disabled || busy)
        } else if wide {
            Button(role: action.danger ? .destructive : nil, action: tap) {
                HStack {
                    Text(action.title)
                    if running {
                        Spacer()
                        ProgressView()
                    }
                }
            }
            .disabled(action.disabled || busy)
        } else {
            Button(role: action.danger ? .destructive : nil, action: tap) {
                HStack(spacing: 8) {
                    if running {
                        ProgressView().controlSize(.small)
                    }
                    Text(action.title)
                }
            }
            .buttonStyle(.bordered)
            .disabled(action.disabled || busy)
        }
    }
}

struct PageLinkHandling: ViewModifier {
    let account: Account
    @State private var shown: PageRef?

    func body(content: Content) -> some View {
        content
            .environment(\.openURL, OpenURLAction { url in
                if let ref = PageRef.link(url, on: account.client.baseURL) {
                    shown = ref
                    return .handled
                }
                guard account.isDashboardURL(url) else { return .systemAction }
                Task {
                    _ = await UIApplication.shared.open(await account.signedInURL(url))
                }
                return .handled
            })
            .sheet(item: $shown) { ref in
                NavigationStack {
                    ExtensionPageView(account: account, ref: ref)
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                Button("Done") { shown = nil }
                            }
                        }
                }
            }
    }
}

extension View {
    func opensPageLinksInApp(_ account: Account) -> some View {
        modifier(PageLinkHandling(account: account))
    }
}
