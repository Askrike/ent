import SafariServices
import SwiftUI
import EntKit

struct SandboxesTab: View {
    let account: Account
    @State private var path: [Route] = []
    @State private var creating: NewSandboxRequest?
    @State private var actionError: String?

    var body: some View {
        NavigationStack(path: $path) {
            List {
                Section {
                    ForEach(sorted) { sandbox in
                        NavigationLink(value: Route.sandbox(sandbox.id)) {
                            SandboxRow(sandbox: sandbox, sessions: account.sessions.filter { $0.sandboxId == sandbox.id && !$0.archived }.count, busy: account.busySandboxes.contains(sandbox.id))
                        }
                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                            swipe(sandbox)
                        }
                    }
                }
                if !account.templates.isEmpty {
                    Section {
                        ForEach(account.templates.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }) { template in
                            TemplateRow(template: template) {
                                creating = NewSandboxRequest(template: template.name)
                            }
                            .swipeActions(edge: .trailing) {
                                Button("Delete", systemImage: "trash", role: .destructive) {
                                    act { try await account.deleteTemplate(template) }
                                }
                            }
                        }
                    } header: {
                        Text("Templates")
                    } footer: {
                        Text("Start a new sandbox from a saved template. Save one from a sandbox's menu.")
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("Sandboxes")
            .refreshable { await account.reload() }
            .overlay { emptyState }
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        creating = NewSandboxRequest(template: nil)
                    } label: {
                        Label("New Sandbox", systemImage: "plus")
                    }
                    .accessibilityIdentifier("newSandbox")
                }
            }
            .navigationDestination(for: Route.self) { route in
                RouteView(account: account, route: route)
            }
            .sheet(item: $creating) { request in
                NewSandboxView(account: account, template: request.template) { sandbox in
                    creating = nil
                    path.append(.sandbox(sandbox.id))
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
                    Text("A sandbox is a computer in the cloud where Claude works.")
                } actions: {
                    Button("New Sandbox") { creating = NewSandboxRequest(template: nil) }
                        .buttonStyle(.borderedProminent)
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

struct NewSandboxRequest: Identifiable {
    let template: String?
    let id = UUID()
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
        .accessibilityLabel("\(sandbox.name), \(detail)")
    }

    private var detail: String {
        var parts = [sandbox.state.label]
        if !sandbox.size.isEmpty { parts.append(sandbox.size.capitalized) }
        if sessions > 0 { parts.append(sessions == 1 ? "1 session" : "\(sessions) sessions") }
        if sandbox.workerOffline { parts.append("Worker offline") }
        return parts.joined(separator: " · ")
    }
}

struct TemplateRow: View {
    let template: SandboxTemplate
    let onStart: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 3) {
                Text(template.name).font(.body.weight(.medium))
                Text(detail).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer()
            switch template.state {
            case .ready:
                Button("New", action: onStart)
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .accessibilityLabel("New sandbox from \(template.name)")
            case .saving:
                ProgressView()
            default:
                EmptyView()
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var detail: String {
        var parts: [String] = []
        switch template.state {
        case .saving: parts.append("Saving")
        case .failed: parts.append(template.error.isEmpty ? "Failed" : "Failed: \(template.error)")
        default: parts.append("Version \(template.version)")
        }
        if !template.size.isEmpty, template.size != "custom" { parts.append(template.size.capitalized) }
        if !template.sourceName.isEmpty { parts.append("from \(template.sourceName)") }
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

struct NewSandboxView: View {
    let account: Account
    let onCreated: (Sandbox) -> Void
    @State private var name = ""
    @State private var size: String
    @State private var template: String
    @State private var creating = false
    @State private var error: String?
    @Environment(\.dismiss) private var dismiss

    init(account: Account, template: String?, onCreated: @escaping (Sandbox) -> Void) {
        self.account = account
        self.onCreated = onCreated
        _size = State(initialValue: account.sizes.contains { $0.name == "medium" } ? "medium" : (account.sizes.first?.name ?? "medium"))
        _template = State(initialValue: template ?? "")
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Name (optional)", text: $name)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .accessibilityIdentifier("sandboxName")
                } footer: {
                    Text("Leave it empty for a random name.")
                }
                if !account.templates.isEmpty {
                    Section("Start from") {
                        Picker("Template", selection: $template) {
                            Text("Clean Ubuntu").tag("")
                            ForEach(account.templates.filter { $0.state == .ready }) { item in
                                Text(item.name).tag(item.name)
                            }
                        }
                    }
                }
                if template.isEmpty {
                    Section("Size") {
                        ForEach(account.sizes) { option in
                            Button {
                                size = option.name
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(option.name.capitalized).foregroundStyle(.primary)
                                        Text(option.summary).font(.caption).foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    if size == option.name {
                                        Image(systemName: "checkmark").foregroundStyle(.tint)
                                    }
                                }
                            }
                            .accessibilityAddTraits(size == option.name ? [.isSelected] : [])
                        }
                    }
                }
                if let error {
                    Section {
                        Text(error).foregroundStyle(.red)
                    }
                }
            }
            .navigationTitle("New Sandbox")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if creating {
                        ProgressView()
                    } else {
                        Button("Create") {
                            creating = true
                            error = nil
                            Task {
                                defer { creating = false }
                                do {
                                    let sandbox = try await account.createSandbox(name: name, size: size, template: template.isEmpty ? nil : template)
                                    onCreated(sandbox)
                                } catch {
                                    self.error = Account.describe(error)
                                }
                            }
                        }
                        .accessibilityIdentifier("createSandbox")
                    }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }
}

enum SandboxPrompt: Identifiable {
    case rename, fork, template
    var id: Self { self }

    var title: String {
        switch self {
        case .rename: "Rename Sandbox"
        case .fork: "Fork Sandbox"
        case .template: "Save as Template"
        }
    }

    var message: String {
        switch self {
        case .rename: "Sessions and previews keep working under the new name."
        case .fork: "Copies this sandbox's disk into a new sandbox. Leave the name empty for a random one."
        case .template: "Saves this sandbox's disk so new sandboxes can start from it."
        }
    }

    var action: String {
        switch self {
        case .rename: "Rename"
        case .fork: "Fork"
        case .template: "Save"
        }
    }
}

struct SandboxDetailView: View {
    let account: Account
    let sandboxId: String
    @State private var stats: SandboxStatsModel
    @State private var listening: [ListeningPort] = []
    @State private var preview: PreviewLink?
    @State private var opening: Int?
    @State private var actionError: String?
    @State private var notice: String?
    @State private var composing = false
    @State private var prompt: SandboxPrompt?
    @State private var promptText = ""
    @State private var confirmDelete = false
    @Environment(Router.self) private var router
    @Environment(\.dismiss) private var dismiss

    init(account: Account, sandboxId: String) {
        self.account = account
        self.sandboxId = sandboxId
        _stats = State(initialValue: SandboxStatsModel(account: account, sandboxId: sandboxId))
    }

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
        .alert(notice ?? "", isPresented: Binding(get: { notice != nil }, set: { if !$0 { notice = nil } })) {
            Button("OK", role: .cancel) {}
        }
        .alert(prompt?.title ?? "", isPresented: Binding(get: { prompt != nil }, set: { if !$0 { prompt = nil } }), presenting: prompt) { kind in
            TextField("Name", text: $promptText)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button("Cancel", role: .cancel) {}
            Button(kind.action) { submit(kind) }
        } message: { kind in
            Text(kind.message)
        }
        .confirmationDialog("Delete \(account.sandbox(sandboxId)?.name ?? "this sandbox")?", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete Sandbox", role: .destructive) {
                guard let sandbox = account.sandbox(sandboxId) else { return }
                act {
                    try await account.delete(sandbox)
                    dismiss()
                }
            }
        } message: {
            Text("Its disk, sessions and previews are gone for good.")
        }
        .task(id: account.sandbox(sandboxId)?.state) {
            await loadPorts()
        }
        .onAppear { stats.start() }
        .onDisappear { stats.stop() }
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
                if sandbox.state == .running {
                    UsageGauges(stats: stats.stats, cpuHistory: stats.cpuHistory)
                }
                LabeledContent("Size", value: sizeText(sandbox))
                if !sandbox.repos.isEmpty {
                    LabeledContent("Repositories", value: sandbox.repos.joined(separator: ", "))
                }
                if !sandbox.template.isEmpty {
                    LabeledContent("Template", value: sandbox.template)
                }
                if let started = sandbox.startedAt, sandbox.state == .running {
                    LabeledContent("Running since", value: started.formatted(date: .abbreviated, time: .shortened))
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
                    PortRow(port: port, opening: opening == port.port, running: sandbox.state == .running) {
                        open(port: port.port)
                    } setPublic: { isPublic in
                        act { try await account.setPortPublic(sandbox: sandbox, port: port.port, isPublic: isPublic) }
                    } unhost: {
                        act { try await account.unhost(sandbox: sandbox, port: port.port) }
                    }
                }
            } header: {
                Text("Previews")
            } footer: {
                Text("A private link works for 7 days on any device. A public link works for anyone until you stop sharing it.")
            }
            Section {
                Link(destination: account.terminalURL(sandboxName: sandbox.name)) {
                    Label("Terminal", systemImage: "apple.terminal")
                }
                Link(destination: account.desktopURL(sandboxName: sandbox.name)) {
                    Label("Desktop", systemImage: "display")
                }
                Link(destination: account.client.dashboardURL("/sandboxes/\(sandbox.name)")) {
                    Label("Open in Dashboard", systemImage: "safari")
                }
            } footer: {
                Text("The terminal and desktop open in your browser.")
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle(sandbox.name)
        .refreshable {
            await account.reload()
            await loadPorts()
            await stats.poll()
        }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    if sandbox.state == .running {
                        Button("Restart", systemImage: "arrow.clockwise") { act { try await account.restart(sandbox) } }
                    }
                    Button("Rename", systemImage: "pencil") { ask(.rename, initial: sandbox.name) }
                    Button("Fork", systemImage: "square.on.square") { ask(.fork, initial: "") }
                    Button("Save as Template", systemImage: "square.stack.3d.up") { ask(.template, initial: sandbox.name) }
                    Divider()
                    Button("Delete", systemImage: "trash", role: .destructive) { confirmDelete = true }
                } label: {
                    Label("More", systemImage: "ellipsis.circle")
                }
                .disabled(account.busySandboxes.contains(sandbox.id))
                .accessibilityIdentifier("sandboxMenu")
            }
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

    private func ask(_ kind: SandboxPrompt, initial: String) {
        promptText = initial
        prompt = kind
    }

    private func submit(_ kind: SandboxPrompt) {
        guard let sandbox = account.sandbox(sandboxId) else { return }
        let text = promptText
        switch kind {
        case .rename:
            guard !text.trimmingCharacters(in: .whitespaces).isEmpty else { return }
            act { try await account.rename(sandbox, to: text) }
        case .fork:
            act {
                let created = try await account.fork(sandbox, name: text)
                try await Task.sleep(for: .milliseconds(400))
                notice = "Forking into \(created.name). It shows under Sandboxes while it copies."
            }
        case .template:
            guard !text.trimmingCharacters(in: .whitespaces).isEmpty else { return }
            act {
                let template = try await account.saveTemplate(from: sandbox, name: text)
                try await Task.sleep(for: .milliseconds(400))
                notice = "Saving template \(template.name). It shows under Templates when it's ready."
            }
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

    private func previewPorts(_ sandbox: Sandbox) -> [PreviewPort] {
        var byPort: [Int: PreviewPort] = [:]
        for port in listening where port.port >= 1024 {
            byPort[port.port] = PreviewPort(port: port.port, process: port.process, hosted: nil)
        }
        for port in sandbox.ports {
            var entry = byPort[port.port] ?? PreviewPort(port: port.port, process: "", hosted: nil)
            entry.hosted = port
            byPort[port.port] = entry
        }
        return byPort.values.sorted { $0.port < $1.port }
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

struct PreviewPort {
    var port: Int
    var process: String
    var hosted: Port?
}

struct PortRow: View {
    let port: PreviewPort
    let opening: Bool
    let running: Bool
    let open: () -> Void
    let setPublic: (Bool) -> Void
    let unhost: () -> Void

    var body: some View {
        HStack {
            Button(action: open) {
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(":\(port.port)").font(.body.monospacedDigit()).foregroundStyle(.primary)
                            if port.hosted?.isPublic == true {
                                Text("Public").font(.caption2.weight(.semibold)).foregroundStyle(.orange)
                            }
                        }
                        if !port.process.isEmpty {
                            Text(port.process).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    Spacer()
                    if opening {
                        ProgressView()
                    } else {
                        Image(systemName: "safari").foregroundStyle(.tint)
                    }
                }
            }
            .buttonStyle(.borderless)
            .disabled(!running || opening)
            .accessibilityLabel("Open preview of port \(port.port)")
            Menu {
                if let hosted = port.hosted, hosted.isPublic {
                    if let url = URL(string: hosted.url) {
                        ShareLink(item: url) { Label("Share Public Link", systemImage: "square.and.arrow.up") }
                        Button("Copy Public Link", systemImage: "doc.on.doc") { UIPasteboard.general.url = url }
                    }
                    Button("Make Private", systemImage: "lock") { setPublic(false) }
                } else {
                    Button("Make Public", systemImage: "globe") { setPublic(true) }
                }
                if port.hosted != nil {
                    Button("Stop Sharing", systemImage: "xmark.circle", role: .destructive, action: unhost)
                }
            } label: {
                Image(systemName: "ellipsis")
                    .frame(width: 32, height: 32)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
            .disabled(!running)
            .accessibilityLabel("Options for port \(port.port)")
        }
    }
}

struct UsageGauges: View {
    let stats: SandboxStats?
    let cpuHistory: [Double]

    var body: some View {
        VStack(spacing: 10) {
            gauge("CPU", fraction: stats?.cpuFraction, detail: stats?.cpu.map { String(format: "%.0f%%", $0) } ?? "—") {
                Sparkline(values: cpuHistory)
            }
            gauge("Memory", fraction: stats?.memoryFraction, detail: stats.map { "\(gigabytes($0.memUsedMB)) of \(gigabytes($0.memTotalMB))" } ?? "—") {
                EmptyView()
            }
            gauge("Disk", fraction: stats?.diskFraction, detail: stats.map { String(format: "%.1f of %.0f GB", $0.diskUsedGB, $0.diskTotalGB) } ?? "—") {
                EmptyView()
            }
        }
        .padding(.vertical, 4)
    }

    private func gigabytes(_ megabytes: Int) -> String {
        String(format: "%.1f GB", Double(megabytes) / 1024)
    }

    private func gauge<Extra: View>(_ title: String, fraction: Double?, detail: String, @ViewBuilder extra: () -> Extra) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(title).font(.subheadline)
                Spacer()
                extra()
                    .frame(width: 60, height: 16)
                Text(detail)
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
            ProgressView(value: fraction ?? 0)
                .tint((fraction ?? 0) > 0.85 ? .orange : .accentColor)
                .opacity(fraction == nil ? 0.3 : 1)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(title)
        .accessibilityValue(detail)
    }
}

struct Sparkline: View {
    let values: [Double]

    var body: some View {
        GeometryReader { geometry in
            if values.count > 1 {
                Path { path in
                    let step = geometry.size.width / CGFloat(max(values.count - 1, 1))
                    for (index, value) in values.enumerated() {
                        let point = CGPoint(x: CGFloat(index) * step, y: geometry.size.height * (1 - CGFloat(min(max(value, 0), 1))))
                        if index == 0 { path.move(to: point) } else { path.addLine(to: point) }
                    }
                }
                .stroke(Color.accentColor, style: StrokeStyle(lineWidth: 1.5, lineCap: .round, lineJoin: .round))
            }
        }
        .accessibilityHidden(true)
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
