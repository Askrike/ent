import SafariServices
import SwiftUI
import EntKit

struct SandboxesTab: View {
    let account: Account
    @State private var path: [Route] = []
    @State private var actionError: String?

    var body: some View {
        NavigationStack(path: $path) {
            List {
                ForEach(sorted) { sandbox in
                    NavigationLink(value: Route.sandbox(sandbox.id)) {
                        SandboxRow(sandbox: sandbox, sessions: account.sessions.filter { $0.sandboxId == sandbox.id && !$0.archived }.count, busy: account.busySandboxes.contains(sandbox.id))
                    }
                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                        swipe(sandbox)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("Sandboxes")
            .refreshable { await account.reload() }
            .overlay { emptyState }
            .navigationDestination(for: Route.self) { route in
                switch route {
                case .sandbox(let id):
                    SandboxDetailView(account: account, sandboxId: id)
                case .session(let key):
                    SessionScreen(account: account, key: key)
                        .id(key)
                }
            }
            .alert("Couldn't Do That", isPresented: Binding(get: { actionError != nil }, set: { if !$0 { actionError = nil } })) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(actionError ?? "")
            }
        }
    }

    private var sorted: [Sandbox] {
        account.sandboxes.sorted { lhs, rhs in
            if (lhs.state == .running) != (rhs.state == .running) { return lhs.state == .running }
            return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
        }
    }

    @ViewBuilder
    private func swipe(_ sandbox: Sandbox) -> some View {
        if sandbox.state == .running {
            Button("Stop", systemImage: "stop.fill") { act { try await account.stop(sandbox) } }
                .tint(.orange)
        } else if sandbox.state == .stopped || sandbox.state == .error {
            Button("Start", systemImage: "play.fill") { act { try await account.start(sandbox) } }
                .tint(.green)
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        if account.sandboxes.isEmpty {
            switch account.loadState {
            case .idle, .loading:
                ProgressView("Loading sandboxes…")
            case .failed(let message):
                ContentUnavailableView {
                    Label("Can't Load Sandboxes", systemImage: "wifi.exclamationmark")
                } description: {
                    Text(message)
                } actions: {
                    Button("Try Again") { account.refresh() }.buttonStyle(.bordered)
                }
            case .loaded:
                ContentUnavailableView {
                    Label("No Sandboxes", systemImage: "shippingbox")
                } description: {
                    Text("Create a sandbox from the dashboard or with ent create on your computer.")
                } actions: {
                    Link("Open Dashboard", destination: account.client.dashboardURL("/sandboxes"))
                }
            }
        }
    }

    private func act(_ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
            } catch {
                actionError = Account.describe(error)
            }
        }
    }
}

struct SandboxRow: View {
    let sandbox: Sandbox
    let sessions: Int
    let busy: Bool

    var body: some View {
        HStack(spacing: 12) {
            StateDot(state: sandbox.state)
            VStack(alignment: .leading, spacing: 3) {
                Text(sandbox.name).font(.body.weight(.medium))
                Text(detail).font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer()
            if busy || sandbox.state.isTransitioning {
                ProgressView()
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(sandbox.name), \(sandbox.state.label), \(detail)")
    }

    private var detail: String {
        var parts = [sandbox.state.label]
        if !sandbox.size.isEmpty { parts.append(sandbox.size.capitalized) }
        if sessions > 0 { parts.append(sessions == 1 ? "1 session" : "\(sessions) sessions") }
        if sandbox.workerOffline { parts.append("Worker offline") }
        return parts.joined(separator: " · ")
    }
}

struct StateDot: View {
    let state: SandboxState

    var body: some View {
        Circle()
            .fill(color)
            .frame(width: 10, height: 10)
            .accessibilityHidden(true)
    }

    private var color: Color {
        switch state {
        case .running: .green
        case .stopped: Color(.tertiaryLabel)
        case .error: .red
        default: .yellow
        }
    }
}

struct SandboxDetailView: View {
    let account: Account
    let sandboxId: String
    @State private var listening: [ListeningPort] = []
    @State private var preview: PreviewLink?
    @State private var opening: Int?
    @State private var actionError: String?
    @State private var composing = false
    @Environment(Router.self) private var router

    var body: some View {
        Group {
            if let sandbox = account.sandbox(sandboxId) {
                content(sandbox)
            } else {
                ContentUnavailableView("Sandbox Not Found", systemImage: "shippingbox", description: Text("It may have been deleted."))
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: $preview) { link in
            SafariView(url: link.url).ignoresSafeArea()
        }
        .sheet(isPresented: $composing) {
            NewSessionView(model: NewSessionModel(account: account, sandboxId: sandboxId)) { session in
                composing = false
                router.show(session.key)
            }
        }
        .alert("Couldn't Do That", isPresented: Binding(get: { actionError != nil }, set: { if !$0 { actionError = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(actionError ?? "")
        }
        .task(id: account.sandbox(sandboxId)?.state) {
            await loadPorts()
        }
    }

    private func content(_ sandbox: Sandbox) -> some View {
        List {
            Section {
                HStack(spacing: 12) {
                    StateDot(state: sandbox.state)
                    Text(sandbox.state.label).font(.headline)
                    Spacer()
                    stateButton(sandbox)
                }
                if !sandbox.error.isEmpty {
                    Text(sandbox.error).font(.footnote).foregroundStyle(.red)
                }
                LabeledContent("Size", value: sizeText(sandbox))
                if !sandbox.repos.isEmpty {
                    LabeledContent("Repositories", value: sandbox.repos.joined(separator: ", "))
                }
            }
            Section {
                let sessions = account.sessions.filter { $0.sandboxId == sandbox.id && !$0.archived }.sorted { $0.sortDate > $1.sortDate }
                ForEach(sessions) { session in
                    NavigationLink(value: Route.session(session.key)) {
                        SessionRow(session: session, children: 0)
                    }
                }
                Button {
                    composing = true
                } label: {
                    Label("New Session", systemImage: "square.and.pencil")
                }
                .disabled(sandbox.state != .running)
            } header: {
                Text("Sessions")
            }
            Section {
                let ports = previewPorts(sandbox)
                if ports.isEmpty {
                    Text(sandbox.state == .running ? "Nothing is listening on a port yet." : "Start the sandbox to see its ports.")
                        .foregroundStyle(.secondary)
                }
                ForEach(ports, id: \.port) { port in
                    Button {
                        open(port: port.port)
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(":\(port.port)").font(.body.monospacedDigit()).foregroundStyle(.primary)
                                if !port.process.isEmpty {
                                    Text(port.process).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            Spacer()
                            if opening == port.port {
                                ProgressView()
                            } else {
                                Image(systemName: "safari").foregroundStyle(.tint)
                            }
                        }
                    }
                    .disabled(sandbox.state != .running || opening != nil)
                    .accessibilityLabel("Open preview of port \(port.port)")
                }
            } header: {
                Text("Previews")
            } footer: {
                Text("Opens a private link to the port that works for 7 days on any device.")
            }
            Section {
                Link(destination: account.desktopURL(sandboxName: sandbox.name)) {
                    Label("Open Desktop in Browser", systemImage: "display")
                }
                Link(destination: account.client.dashboardURL("/sandboxes/\(sandbox.name)")) {
                    Label("Open in Dashboard", systemImage: "safari")
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle(sandbox.name)
        .refreshable {
            await account.reload()
            await loadPorts()
        }
    }

    @ViewBuilder
    private func stateButton(_ sandbox: Sandbox) -> some View {
        if account.busySandboxes.contains(sandbox.id) || sandbox.state.isTransitioning {
            ProgressView()
        } else if sandbox.state == .running {
            Button("Stop") { act { try await account.stop(sandbox) } }
                .buttonStyle(.bordered)
        } else if sandbox.state == .stopped || sandbox.state == .error {
            Button("Start") { act { try await account.start(sandbox) } }
                .buttonStyle(.borderedProminent)
        }
    }

    private func sizeText(_ sandbox: Sandbox) -> String {
        var parts: [String] = []
        if !sandbox.size.isEmpty { parts.append(sandbox.size.capitalized) }
        if sandbox.cpus > 0 { parts.append("\(sandbox.cpus) CPU") }
        if sandbox.memoryMB > 0 { parts.append("\(sandbox.memoryMB / 1024) GB") }
        if sandbox.diskGB > 0 { parts.append("\(sandbox.diskGB) GB disk") }
        return parts.joined(separator: " · ")
    }

    private struct PreviewPort {
        var port: Int
        var process: String
    }

    private func previewPorts(_ sandbox: Sandbox) -> [PreviewPort] {
        var seen = Set<Int>()
        var result: [PreviewPort] = []
        for port in listening where port.port >= 1024 && seen.insert(port.port).inserted {
            result.append(PreviewPort(port: port.port, process: port.process))
        }
        for port in sandbox.ports where seen.insert(port.port).inserted {
            result.append(PreviewPort(port: port.port, process: ""))
        }
        return result.sorted { $0.port < $1.port }
    }

    private func loadPorts() async {
        guard account.sandbox(sandboxId)?.state == .running else {
            listening = []
            return
        }
        if let ports = try? await account.client.listeningPorts(sandboxId) {
            listening = ports
        }
    }

    private func open(port: Int) {
        opening = port
        Task {
            defer { opening = nil }
            do {
                preview = PreviewLink(url: try await account.previewURL(sandboxId: sandboxId, port: port))
            } catch {
                actionError = Account.describe(error)
            }
        }
    }

    private func act(_ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
            } catch {
                actionError = Account.describe(error)
            }
        }
    }
}

struct PreviewLink: Identifiable {
    let url: URL
    var id: String { url.absoluteString }
}

struct SafariView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController {
        let controller = SFSafariViewController(url: url)
        controller.dismissButtonStyle = .close
        return controller
    }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}
