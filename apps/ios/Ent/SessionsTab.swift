import SwiftUI
import EntKit

struct SessionsTab: View {
    let account: Account
    @Environment(Router.self) private var router
    @State private var path: [Route] = []
    @State private var query = ""
    @State private var composing = false
    @State private var showArchived = false
    @State private var actionError: ShownError?

    var body: some View {
        NavigationStack(path: $path) {
            SessionList(account: account, query: query, showArchived: showArchived, actionError: $actionError, onCompose: { composing = true })
                .navigationTitle("Sessions")
                .searchable(text: $query, prompt: "Search sessions")
                .refreshable { await account.reload() }
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Menu {
                            Toggle("Show Archived", systemImage: "archivebox", isOn: $showArchived)
                        } label: {
                            Label("Filter", systemImage: "line.3.horizontal.decrease.circle")
                        }
                    }
                    ToolbarItem(placement: .primaryAction) {
                        Button {
                            composing = true
                        } label: {
                            Label("New Session", systemImage: "square.and.pencil")
                        }
                        .accessibilityIdentifier("newSession")
                        .disabled(account.loadState != .loaded && account.sandboxes.isEmpty)
                    }
                }
                .navigationDestination(for: Route.self) { route in
                    destination(route)
                }
                .sheet(isPresented: $composing) {
                    NewSessionView(model: NewSessionModel(account: account)) { session in
                        composing = false
                        path.append(.session(session.key))
                    }
                }
                .failureAlert("Couldn’t Do That", failure: $actionError)
        }
        .onChange(of: router.target) { _, _ in followRouter() }
        .onChange(of: account.sandboxes.count) { _, _ in followRouter() }
        .onChange(of: account.loadState) { _, state in
            followRouter()
            guard state == .loaded, case .named(let sandbox, _)? = router.target else { return }
            router.target = nil
            actionError = ShownError(message: "That link is for a session in \(sandbox), which isn’t one of your sandboxes on this server.")
        }
        .onAppear(perform: followRouter)
    }

    private func destination(_ route: Route) -> some View {
        RouteView(account: account, route: route)
    }

    private func followRouter() {
        guard router.target != nil, let key = router.resolve(in: account) else { return }
        router.target = nil
        if path.last != .session(key) {
            path = [.session(key)]
        }
    }
}

struct SessionList: View {
    let account: Account
    @Environment(Router.self) private var router
    let query: String
    let showArchived: Bool
    @Binding var actionError: ShownError?
    let onCompose: () -> Void

    var body: some View {
        let sections = Inbox.sections(account.inboxSessions, query: query, includeArchived: showArchived)
        List {
            if !sections.isEmpty, let reason = staleReason {
                OfflineBanner(reason: reason)
                    .listRowSeparator(.hidden)
            }
            ForEach(sections) { section in
                Section {
                    ForEach(section.sessions) { session in
                        NavigationLink(value: Route.session(session.key)) {
                            SessionRow(session: session, children: query.isEmpty ? Inbox.children(of: session, in: account.sessions).count : 0)
                        }
                        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                            if session.archived {
                                Button("Restore", systemImage: "tray.and.arrow.up") { perform { try await account.restore(session) } }
                                    .tint(.blue)
                            } else {
                                Button("Archive", systemImage: "archivebox") { perform { try await account.archive(session) } }
                                    .tint(.indigo)
                            }
                        }
                        .contextMenu {
                            ShareLink(item: account.sessionURL(session)) {
                                Label("Share Link", systemImage: "square.and.arrow.up")
                            }
                            SignedInLink(account: account, url: account.sessionURL(session)) {
                                Label("Open in Browser", systemImage: "safari")
                            }
                            if !session.archived {
                                Button("Archive", systemImage: "archivebox") { perform { try await account.archive(session) } }
                            }
                        }
                    }
                } header: {
                    Text(section.title)
                }
            }
        }
        .listStyle(.plain)
        .overlay { emptyState(isEmpty: sections.isEmpty) }
        .animation(.default, value: sections.map(\.id))
    }

    private var staleReason: String? {
        if case .failed(let message) = account.loadState { return message }
        if case .offline(let reason) = account.connection, account.loadState == .loaded { return reason }
        return nil
    }

    @ViewBuilder
    private func emptyState(isEmpty: Bool) -> some View {
        if isEmpty {
            if !query.isEmpty {
                ContentUnavailableView.search(text: query)
            } else {
                switch account.loadState {
                case .idle, .loading:
                    ProgressView("Loading sessions…")
                case .failed(let message):
                    ContentUnavailableView {
                        Label("Can’t Load Sessions", systemImage: "wifi.exclamationmark")
                    } description: {
                        Text(message)
                    } actions: {
                        Button("Try Again") { account.refresh() }
                            .buttonStyle(.bordered)
                    }
                case .loaded:
                    ContentUnavailableView {
                        Label("No Sessions Yet", systemImage: "bubble.left.and.text.bubble.right")
                    } description: {
                        Text(emptyText)
                    } actions: {
                        Button("New Session", action: onCompose)
                            .buttonStyle(.ink)
                    }
                }
            }
        }
    }

    private var emptyText: String {
        if account.sandboxes.isEmpty { return "Tell Claude what to do. ent makes a small sandbox, your own computer in the cloud, for it to work in." }
        if account.sandboxes.contains(where: { $0.state == .running }) { return "Start a Claude session in one of your sandboxes." }
        return "Start a Claude session. Your sandboxes are stopped; ent starts the one you pick."
    }

    private func perform(_ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
            } catch {
                actionError = ShownError(error)
            }
        }
    }
}

struct SessionRow: View {
    let session: ClaudeSession
    let children: Int
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            ActivityGlyph(activity: session.activity, unread: session.unread)
                .frame(width: 18, height: 22)
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline) {
                    Text(session.displayTitle)
                        .font(.body.weight(session.unread || session.activity == .needsYou ? .semibold : .regular))
                        .lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                    Spacer(minLength: 8)
                    Text(RelativeTime.short(session.sortDate == .distantPast ? nil : session.sortDate))
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
                if !session.preview.isEmpty {
                    Text(session.preview)
                        .font(.subheadline)
                        .foregroundStyle(session.activity == .needsYou ? AnyShapeStyle(Color.entWarning) : AnyShapeStyle(.secondary))
                        .lineLimit(2)
                }
                HStack(spacing: 4) {
                    Text(session.sandboxName)
                    if !session.folderName.isEmpty {
                        Text("·")
                        Text(session.folderName).lineLimit(1).truncationMode(.head)
                    }
                    if children > 0 {
                        Text("· +\(children)")
                    }
                }
                .font(.caption)
                .foregroundStyle(.tertiary)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityText)
    }

    private var accessibilityText: String {
        var parts = [session.displayTitle, session.activity.label]
        if session.unread { parts.append("Unread") }
        if !session.preview.isEmpty { parts.append(session.preview) }
        parts.append("in \(session.sandboxName)")
        return parts.joined(separator: ", ")
    }
}

struct ActivityGlyph: View {
    let activity: SessionActivity
    let unread: Bool

    var body: some View {
        switch activity {
        case .needsYou:
            Image(systemName: "exclamationmark.bubble.fill")
                .foregroundStyle(Color.entWarning)
                .font(.subheadline)
        case .working, .starting:
            Image(systemName: "ellipsis")
                .font(.subheadline.weight(.bold))
                .foregroundStyle(.tint)
                .symbolEffect(.variableColor.iterative, options: .repeating)
        default:
            Circle()
                .fill(unread ? Color.accentColor : .clear)
                .frame(width: 9, height: 9)
                .padding(.top, 6)
        }
    }
}

struct OfflineBanner: View {
    let reason: String

    var body: some View {
        Label {
            VStack(alignment: .leading, spacing: 2) {
                Text("Reconnecting…").font(.subheadline.weight(.semibold))
                Text(reason).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            }
        } icon: {
            Image(systemName: "wifi.exclamationmark").foregroundStyle(Color.entWarning)
        }
        .padding(.vertical, 4)
    }
}
