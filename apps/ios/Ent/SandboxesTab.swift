import SafariServices
import SwiftUI
import EntKit

struct SandboxesTab: View {
    let account: Account
    @State private var fleet: FleetStatsModel
    @State private var path: [Route] = []
    @State private var creating: NewSandboxRequest?
    @State private var actionError: ShownError?
    @State private var deletingTemplate: SandboxTemplate?

    init(account: Account) {
        self.account = account
        _fleet = State(initialValue: FleetStatsModel(account: account))
    }

    var body: some View {
        NavigationStack(path: $path) {
            List {
                Section {
                    ForEach(sorted.filter { !$0.isShared }, content: row)
                } header: {
                    if let summary = Usage.summary(of: account.sandboxes.filter { !$0.isShared }) {
                        Text(summary)
                            .textCase(nil)
                            .monospacedDigit()
                            .accessibilityIdentifier("sandboxSummary")
                    }
                }
                let shared = sorted.filter(\.isShared)
                if !shared.isEmpty {
                    Section("Shared with you") {
                        ForEach(shared, content: row)
                    }
                }
                if !account.templates.isEmpty {
                    Section {
                        ForEach(account.templates.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }) { template in
                            TemplateRow(template: template) {
                                creating = NewSandboxRequest(template: template.name)
                            }
                            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                Button("Delete", systemImage: "trash", role: .destructive) {
                                    deletingTemplate = template
                                }
                            }
                        }
                    } header: {
                        Text("Templates")
                    } footer: {
                        Text("Start a new sandbox from a saved template. Save one from a sandbox’s menu.")
                    }
                }
            }
            .listStyle(.insetGrouped)
            .entPageBackground()
            .onAppear { fleet.start() }
            .onDisappear { fleet.stop() }
            .navigationTitle("Sandboxes")
            .refreshable {
                await account.reload()
                await fleet.poll()
            }
            .overlay { emptyState }
            .confirmationDialog(
                "Delete the template \(deletingTemplate?.name ?? "")?",
                isPresented: Binding(get: { deletingTemplate != nil }, set: { if !$0 { deletingTemplate = nil } }),
                titleVisibility: .visible,
                presenting: deletingTemplate
            ) { template in
                Button("Delete Template", role: .destructive) {
                    act { try await account.deleteTemplate(template) }
                }
            } message: { _ in
                Text("Sandboxes already made from it keep working. New sandboxes can’t start from it any more.")
            }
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
            .failureAlert("Couldn’t Do That", failure: $actionError)
        }
    }

    private func row(_ sandbox: Sandbox) -> some View {
        NavigationLink(value: Route.sandbox(sandbox.id)) {
            SandboxRow(
                sandbox: sandbox,
                sessions: account.sessions.filter { $0.sandboxId == sandbox.id && !$0.archived }.count,
                busy: account.busySandboxes.contains(sandbox.id),
                live: fleet.live(for: sandbox)
            ) {
                act { try await account.start(sandbox) }
            }
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            swipe(sandbox)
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
        if !sandbox.canUse {
            EmptyView()
        } else if sandbox.state == .running, !sandbox.workerOffline {
            Button("Stop", systemImage: "stop.fill") { act { try await account.stop(sandbox) } }
                .tint(Color.entWarning)
        } else if sandbox.state == .stopped || sandbox.state == .error, !sandbox.workerOffline {
            Button("Start", systemImage: "play.fill") { act { try await account.start(sandbox) } }
                .tint(Color.entSuccess)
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
                    Label("Can’t Load Sandboxes", systemImage: "wifi.exclamationmark")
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
                        .buttonStyle(.ink)
                }
            }
        }
    }

    private func act(_ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
            } catch {
                actionError = ShownError.sentence(error)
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
    var live: FleetStatsModel.Live?
    var start: (() -> Void)?
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        HStack(spacing: 12) {
            HStack(spacing: 12) {
                StateDot(state: sandbox.state, offline: sandbox.workerOffline)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(sandbox.name)
                            .font(.body.weight(.medium))
                            .lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                        if sandbox.state != .running || sandbox.workerOffline {
                            Text(sandbox.statusLabel)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    }
                    if let badge = sandbox.sharedBadge {
                        Label(badge, systemImage: "person.2")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Text(detail)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(typeSize.isAccessibilitySize ? 4 : 1)
                    if let notice = sandbox.deletionNotice() {
                        Text(notice)
                            .font(.caption)
                            .foregroundStyle(Color.entWarning)
                            .lineLimit(1)
                    }
                    if typeSize.isAccessibilitySize, !busy, !sandbox.state.isTransitioning, let live, sandbox.state == .running {
                        Text(live.summary(plannedMB: sandbox.memoryMB))
                            .font(.subheadline.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: 8)
                if busy || sandbox.state.isTransitioning {
                    ProgressView()
                } else if let live, sandbox.state == .running, !typeSize.isAccessibilitySize {
                    LiveUsage(live: live, plannedMB: sandbox.memoryMB)
                }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilityText)
            if let start, !busy, sandbox.canUse, !sandbox.workerOffline, sandbox.state == .stopped || sandbox.state == .error {
                Button("Start", action: start)
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .accessibilityLabel("Start \(sandbox.name)")
            }
        }
        .padding(.vertical, 2)
    }

    private var detail: String {
        var parts = [sandbox.sizeLabel]
        if sandbox.cpus > 0 { parts.append("\(sandbox.cpus) vCPU") }
        if sandbox.memoryMB > 0, live == nil { parts.append(Usage.memory(megabytes: sandbox.memoryMB)) }
        if sessions > 0 { parts.append(sessions == 1 ? "1 session" : "\(sessions) sessions") }
        return parts.joined(separator: " · ")
    }

    private var accessibilityText: String {
        var parts = [sandbox.name, sandbox.statusLabel]
        if let badge = sandbox.sharedBadge { parts.append(badge) }
        parts.append(detail)
        if let notice = sandbox.deletionNotice() { parts.append(notice) }
        if let live, sandbox.state == .running { parts.append(live.summary(plannedMB: sandbox.memoryMB)) }
        return parts.joined(separator: ", ")
    }
}

struct LiveUsage: View {
    let live: FleetStatsModel.Live
    let plannedMB: Int

    var body: some View {
        VStack(alignment: .trailing, spacing: 3) {
            HStack(spacing: 6) {
                UsageGraph(points: live.usage.map { UsagePoint(t: $0.t, v: $0.cpu / 100) })
                    .frame(width: 36, height: 14)
                Text(live.cpuText)
                    .font(.caption.monospacedDigit())
            }
            Text(live.memoryText(plannedMB: plannedMB))
                .font(.caption2.monospacedDigit())
                .foregroundStyle(.secondary)
        }
        .lineLimit(1)
        .fixedSize()
    }
}

extension FleetStatsModel.Live {
    var cpuText: String {
        latest.cpu.map { String(format: "CPU %.0f%%", $0) } ?? "CPU —"
    }

    func memoryText(plannedMB: Int) -> String {
        String(format: "%.1f/%.0f GB", Double(latest.memUsedMB) / 1024, Double(Usage.planned(plannedMB, or: latest.memTotalMB)) / 1024)
    }

    func summary(plannedMB: Int) -> String {
        "\(cpuText), memory \(memoryText(plannedMB: plannedMB))"
    }
}

struct UsagePoint {
    var t: Double
    var v: Double
}

struct UsageGraph: View {
    let points: [UsagePoint]
    var window: Double = Usage.window
    var color: Color = .accentColor

    var body: some View {
        GeometryReader { geometry in
            let plotted = plot(in: geometry.size)
            if plotted.count > 1 {
                ZStack {
                    Path { path in
                        path.move(to: CGPoint(x: plotted[0].x, y: geometry.size.height))
                        for point in plotted { path.addLine(to: point) }
                        path.addLine(to: CGPoint(x: plotted[plotted.count - 1].x, y: geometry.size.height))
                        path.closeSubpath()
                    }
                    .fill(color.opacity(0.14))
                    Path { path in
                        path.move(to: plotted[0])
                        for point in plotted.dropFirst() { path.addLine(to: point) }
                    }
                    .stroke(color, style: StrokeStyle(lineWidth: 1.25, lineCap: .round, lineJoin: .round))
                }
            }
        }
        .accessibilityHidden(true)
    }

    private func plot(in size: CGSize) -> [CGPoint] {
        guard let end = points.last?.t, window > 0 else { return [] }
        let start = end - window
        return points.filter { $0.t >= start }.map { point in
            CGPoint(
                x: size.width * CGFloat((point.t - start) / window),
                y: size.height * (1 - CGFloat(min(max(point.v, 0), 1)))
            )
        }
    }
}

struct TemplateRow: View {
    let template: SandboxTemplate
    let onStart: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            HStack(spacing: 12) {
                Image(systemName: "square.stack.3d.up")
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text(template.name).font(.body.weight(.medium)).lineLimit(1)
                    Text(detail).font(.subheadline).foregroundStyle(template.state == .failed ? Color.entDanger : .secondary).lineLimit(2)
                }
                Spacer(minLength: 8)
            }
            .accessibilityElement(children: .combine)
            switch template.state {
            case .ready:
                Button("New Sandbox", action: onStart)
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .accessibilityLabel("New sandbox from \(template.name)")
            case .saving:
                ProgressView()
            default:
                EmptyView()
            }
        }
    }

    private var detail: String {
        switch template.state {
        case .saving: "Saving · \(template.summary)"
        case .failed: template.error.isEmpty ? "Failed" : "Failed: \(template.error)"
        default: template.summary
        }
    }
}

struct StateDot: View {
    let state: SandboxState
    var offline = false

    var body: some View {
        Circle()
            .fill(color)
            .frame(width: 8, height: 8)
            .accessibilityHidden(true)
    }

    private var color: Color {
        if offline, state == .running { return .entWarning }
        return switch state {
        case .running: .entSuccess
        case .stopped: .entNeutral
        case .error: .entDanger
        default: .entWarning
        }
    }
}

struct NewSandboxView: View {
    let account: Account
    let onCreated: (Sandbox) -> Void
    @State private var name = ""
    @State private var size: String
    @State private var template: String
    @State private var clean = false
    @State private var creating = false
    @State private var error: ShownError?
    @Environment(\.dismiss) private var dismiss

    init(account: Account, template: String?, onCreated: @escaping (Sandbox) -> Void) {
        self.account = account
        self.onCreated = onCreated
        _size = State(initialValue: SandboxSize.preferred(in: account.sizes))
        _template = State(initialValue: template ?? "")
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Name (optional)", text: $name)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onChange(of: name) { _, typed in
                            let dashed = SandboxName.typed(typed)
                            if dashed != typed { name = dashed }
                        }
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
                                        if !option.hint.isEmpty {
                                            Text(option.hint).font(.caption).foregroundStyle(.secondary)
                                        }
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
                Section {
                    Toggle("Clean sandbox", isOn: $clean)
                } footer: {
                    Text("None of your credentials: no Claude sign-in, GitHub access, Settings variables, apps or saved logins. For automated agents. Forks and templates of it stay clean.")
                }
                if let error {
                    Section {
                        FailureText(failure: error)
                    }
                }
            }
            .navigationTitle("New Sandbox")
            .navigationBarTitleDisplayMode(.inline)
            .interactiveDismissDisabled(creating)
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
                                    let sandbox = try await account.createSandbox(name: name, size: size, template: template.isEmpty ? nil : template, clean: clean)
                                    onCreated(sandbox)
                                } catch {
                                    self.error = ShownError("Could not create the sandbox", error)
                                }
                            }
                        }
                        .accessibilityIdentifier("createSandbox")
                    }
                }
            }
        }
        .opensPageLinksInApp(account)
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
        case .fork: "Copies this sandbox’s disk into a new sandbox. The name is optional: lowercase letters, digits and dashes, up to 40 characters."
        case .template: "Saves this sandbox’s disk so new sandboxes can start from it."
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
    @State private var actionError: ShownError?
    @State private var notice: String?
    @State private var noticeDetail: String?
    @State private var tcpHost = ""
    @State private var composing = false
    @State private var prompt: SandboxPrompt?
    @State private var promptText = ""
    @State private var confirmDelete = false
    @State private var confirmLeave = false
    @State private var showAllSessions = false
    @State private var savingAutoStop: String?
    @State private var savingTools: [String: Bool] = [:]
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
        .failureAlert("Couldn’t Do That", failure: $actionError)
        .alert(notice ?? "", isPresented: Binding(get: { notice != nil }, set: { if !$0 { notice = nil; noticeDetail = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            if let noticeDetail { Text(noticeDetail) }
        }
        .alert(prompt?.title ?? "", isPresented: Binding(get: { prompt != nil }, set: { if !$0 { prompt = nil } }), presenting: prompt) { kind in
            TextField(kind == .fork ? SandboxName.fork(of: account.sandbox(sandboxId)?.name ?? "") : "Name", text: $promptText)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .onChange(of: promptText) { _, typed in
                    let dashed = SandboxName.typed(typed)
                    if dashed != typed { promptText = dashed }
                }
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
        .confirmationDialog(account.sandbox(sandboxId)?.leaveQuestion ?? "Leave this sandbox?", isPresented: $confirmLeave, titleVisibility: .visible) {
            Button("Leave Sandbox", role: .destructive) {
                guard let sandbox = account.sandbox(sandboxId) else { return }
                act {
                    try await account.leave(sandbox)
                    dismiss()
                }
            }
        } message: {
            Text(account.sandbox(sandboxId)?.leaveNote ?? "")
        }
        .task(id: sandboxId) {
            if account.sandbox(sandboxId)?.isShared == true { await account.reloadSessions(sandboxId: sandboxId) }
        }
        .task(id: account.sandbox(sandboxId)?.state) {
            await loadPorts()
        }
        .onAppear { stats.start() }
        .onDisappear { stats.stop() }
    }

    private func content(_ sandbox: Sandbox) -> some View {
        List {
            if let title = sandbox.sharedTitle, let note = sandbox.sharedNote {
                Section {
                    VStack(alignment: .leading, spacing: 4) {
                        Label(title, systemImage: sandbox.canUse ? "person.2" : "eye")
                            .font(.subheadline.weight(.semibold))
                        Text(note)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            Section {
                HStack(spacing: 12) {
                    StateDot(state: sandbox.state, offline: sandbox.workerOffline)
                    Text(sandbox.statusLabel).font(.headline)
                    Spacer()
                    stateButton(sandbox)
                }
                if !sandbox.error.isEmpty {
                    Text(sandbox.error).font(.footnote).foregroundStyle(Color.entDanger)
                }
                if let note = sandbox.offlineNote {
                    Text(note)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let notice = sandbox.deletionNotice() {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(notice).font(.footnote.weight(.semibold))
                        Text(Sandbox.deletionExplanation).font(.footnote)
                    }
                    .foregroundStyle(Color.entWarning)
                    .fixedSize(horizontal: false, vertical: true)
                }
                if let note = sandbox.stopNote {
                    Text(note)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if sandbox.state == .running {
                Section {
                    UsageMeter(
                        title: "CPU",
                        value: stats.stats?.cpu.map { String(format: "%.0f%%", $0) } ?? "—",
                        points: stats.usage.map { UsagePoint(t: $0.t, v: $0.cpu / 100) },
                        fraction: nil
                    )
                    UsageMeter(
                        title: "Memory",
                        value: stats.stats.map { "\(Usage.memory(megabytes: $0.memUsedMB)) of \(Usage.memory(megabytes: Usage.planned(sandbox.memoryMB, or: $0.memTotalMB)))" } ?? "—",
                        points: memoryPoints,
                        fraction: memoryPoints.isEmpty ? stats.stats?.memoryFraction : nil
                    )
                    UsageMeter(
                        title: "Disk",
                        value: stats.stats.map { String(format: "%.1f of ", $0.diskUsedGB) + Usage.disk(gigabytes: sandbox.diskGB > 0 ? Double(sandbox.diskGB) : $0.diskTotalGB) } ?? "—",
                        points: [],
                        fraction: stats.stats?.diskFraction ?? 0
                    )
                } header: {
                    Text("Usage")
                } footer: {
                    Text("The last hour, updated every few seconds.")
                }
            }
            Section("Details") {
                LabeledContent("Size", value: sizeText(sandbox))
                if let started = sandbox.startedAt, sandbox.state == .running {
                    LabeledContent("Started", value: "\(started.formatted(date: .abbreviated, time: .shortened)) · up \(Usage.uptime(since: started))")
                }
                if let load = stats.stats?.load1, sandbox.state == .running {
                    LabeledContent("Load", value: String(format: "%.2f", load))
                }
                if !sandbox.repos.isEmpty {
                    LabeledContent("Repositories", value: sandbox.repos.joined(separator: ", "))
                }
                if !sandbox.template.isEmpty {
                    LabeledContent("Template", value: sandbox.template)
                }
                if sandbox.clean {
                    LabeledContent("Credentials") {
                        VStack(alignment: .trailing, spacing: 2) {
                            Text("None of yours")
                            Text("Clean sandbox: no Claude sign-in, GitHub access, Settings variables, apps or saved logins")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.trailing)
                        }
                    }
                }
            }
            if !sandbox.isShared {
                Section {
                    ForEach(SandboxTool.all) { tool in
                        Toggle(isOn: Binding(get: { savingTools[tool.key] ?? tool.isOn(in: sandbox) }, set: { on in
                            savingTools[tool.key] = on
                            act("Could not turn \(tool.name) \(on ? "on" : "off")") {
                                defer { savingTools[tool.key] = nil }
                                try await account.setTool(tool, on: on, in: sandbox)
                            }
                        })) {
                            VStack(alignment: .leading, spacing: 2) {
                                Label(tool.name, systemImage: tool.symbol)
                                Text(tool.description)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                        .disabled(savingTools[tool.key] != nil)
                    }
                } header: {
                    Text("Tools")
                } footer: {
                    Text(SandboxTool.footer)
                }
            }
            if !sandbox.isShared {
                Section {
                    Picker("Auto-stop", selection: Binding(get: { savingAutoStop ?? AutoStop.selection(of: sandbox) }, set: { value in
                        guard value != AutoStop.selection(of: sandbox) else { return }
                        savingAutoStop = value
                        act("Could not save auto-stop") {
                            defer { savingAutoStop = nil }
                            try await account.setAutoStop(sandbox, to: value)
                        }
                    })) {
                        ForEach(AutoStop.choices(for: sandbox)) { choice in
                            Text(choice.label).tag(choice.value)
                        }
                    }
                    .pickerStyle(.menu)
                    .disabled(savingAutoStop != nil)
                } footer: {
                    Text(AutoStop.footer(sandbox))
                }
            }
            Section {
                let sessions = account.sessions.filter { $0.sandboxId == sandbox.id && !$0.archived }.sorted { $0.sortDate > $1.sortDate }
                ForEach(showAllSessions ? sessions : Array(sessions.prefix(Self.sessionsShown))) { session in
                    NavigationLink(value: Route.session(session.key)) {
                        SessionRow(session: session, children: 0)
                    }
                }
                if sessions.count > Self.sessionsShown {
                    Button(showAllSessions ? "Show Fewer" : "Show All \(sessions.count)") {
                        withAnimation { showAllSessions.toggle() }
                    }
                }
                if sandbox.canUse {
                    Button {
                        composing = true
                    } label: {
                        Label("New Session", systemImage: "square.and.pencil")
                    }
                    .disabled(sandbox.state == .deleting)
                }
            } header: {
                Text("Sessions")
            }
            if sandbox.canUse {
                Section {
                    let ports = previewPorts(sandbox)
                    if ports.isEmpty {
                        Text(sandbox.state == .running ? "Nothing is listening on a port yet." : "Start the sandbox to see its ports.")
                            .foregroundStyle(.secondary)
                    }
                    ForEach(ports, id: \.port) { port in
                        PortRow(port: port, opening: opening == port.port, running: sandbox.state == .running, offersTCP: !tcpHost.isEmpty) {
                            open(port: port.port)
                        } setPublic: { isPublic in
                            act { try await account.setPortPublic(sandbox: sandbox, port: port.port, isPublic: isPublic) }
                        } addTCP: {
                            addTCP(sandbox: sandbox, port: port)
                        } unhost: {
                            act { try await account.unhost(sandbox: sandbox, port: port.port) }
                        }
                    }
                } header: {
                    Text("Previews")
                } footer: {
                    Text("A private link works for 7 days on any device. A public link works for anyone until you stop sharing it." + (tcpHost.isEmpty ? "" : " A TCP address gives game servers, databases and other non-HTTP services a host:port that anyone who has it can connect to."))
                }
            }
            Section {
                if sandbox.canUse {
                    SignedInLink(account: account, url: account.terminalURL(sandboxName: sandbox.name)) {
                        Label("Terminal", systemImage: "apple.terminal")
                    }
                }
                SignedInLink(account: account, url: account.desktopURL(sandboxName: sandbox.name)) {
                    Label("Desktop", systemImage: "display")
                }
                SignedInLink(account: account, url: account.client.dashboardURL("/sandboxes/\(APIClient.segment(sandbox.name))")) {
                    Label("Open in Dashboard", systemImage: "safari")
                }
            } footer: {
                Text(sandbox.canUse ? "The terminal and desktop open in Safari, already signed in." : "The desktop opens in Safari, already signed in.")
            }
        }
        .listStyle(.insetGrouped)
        .entPageBackground()
        .navigationTitle(sandbox.name)
        .refreshable {
            await account.reload()
            await loadPorts()
            await stats.poll()
        }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    if sandbox.state == .running, sandbox.canUse, !sandbox.workerOffline {
                        Button("Restart", systemImage: "arrow.clockwise") { act { try await account.restart(sandbox) } }
                    }
                    if sandbox.isShared {
                        Button("Leave", systemImage: "rectangle.portrait.and.arrow.right", role: .destructive) { confirmLeave = true }
                    } else {
                        Button("Rename", systemImage: "pencil") { ask(.rename, initial: sandbox.name) }
                        Button("Fork", systemImage: "square.on.square") { ask(.fork, initial: "") }
                        Button("Save as Template", systemImage: "square.stack.3d.up") { ask(.template, initial: sandbox.name) }
                        Divider()
                        Button("Delete", systemImage: "trash", role: .destructive) { confirmDelete = true }
                    }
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
        } else if !sandbox.canUse {
            EmptyView()
        } else if sandbox.state == .running {
            Button("Stop") { act { try await account.stop(sandbox) } }
                .buttonStyle(.bordered)
                .disabled(sandbox.workerOffline)
        } else if sandbox.state == .stopped || sandbox.state == .error {
            Button("Start") { act { try await account.start(sandbox) } }
                .buttonStyle(.ink)
                .disabled(sandbox.workerOffline)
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
            let name = text.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty, name != sandbox.name else { return }
            act { try await account.rename(sandbox, to: text) }
        case .fork:
            act("Could not fork the sandbox") {
                let created = try await account.fork(sandbox, name: text)
                try await Task.sleep(for: .milliseconds(400))
                notice = "Forking into \(created.name). It shows under Sandboxes while it copies."
            }
        case .template:
            guard !text.trimmingCharacters(in: .whitespaces).isEmpty else { return }
            act {
                let template = try await account.saveTemplate(from: sandbox, name: text)
                try await Task.sleep(for: .milliseconds(400))
                notice = "Saving template \(template.name). It shows under Templates when it’s ready."
            }
        }
    }

    private static let sessionsShown = 8

    private var memoryPoints: [UsagePoint] {
        guard let total = stats.stats?.memTotalMB, total > 0 else { return [] }
        return stats.usage.map { UsagePoint(t: $0.t, v: $0.memUsedMB / Double(total)) }
    }

    private func sizeText(_ sandbox: Sandbox) -> String {
        let specs = sandbox.specs
        return specs.isEmpty ? sandbox.sizeLabel : "\(sandbox.sizeLabel) · \(specs)"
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
        if tcpHost.isEmpty, let status = try? await account.client.status() {
            tcpHost = status.tcpHost
        }
        guard account.sandbox(sandboxId)?.state == .running else {
            listening = []
            return
        }
        if let ports = try? await account.client.listeningPorts(sandboxId) {
            listening = ports
        }
    }

    private func addTCP(sandbox: Sandbox, port: PreviewPort) {
        Task {
            do {
                let hosted = try await account.addTCPAddress(sandbox: sandbox, port: port.port, isPublic: port.hosted?.isPublic ?? false)
                noticeDetail = "Anyone with this address can connect, so protect the service itself, for example with a whitelist."
                notice = "Port \(port.port) is at \(hosted.tcpAddress)"
            } catch {
                actionError = ShownError(message: "Could not give port \(port.port) a TCP address. " + Account.describe(error), link: Account.link(for: error))
            }
        }
    }

    private func open(port: Int) {
        opening = port
        Task {
            defer { opening = nil }
            do {
                preview = PreviewLink(url: try await account.previewURL(sandboxId: sandboxId, port: port))
            } catch {
                actionError = ShownError(error)
            }
        }
    }

    private func act(_ failed: String? = nil, _ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
            } catch {
                actionError = failed.map { ShownError($0, error) } ?? ShownError.sentence(error)
            }
        }
    }
}

struct PreviewPort {
    var port: Int
    var process: String
    var hosted: EntKit.Port?
}

struct PortRow: View {
    let port: PreviewPort
    let opening: Bool
    let running: Bool
    let offersTCP: Bool
    let open: () -> Void
    let setPublic: (Bool) -> Void
    let addTCP: () -> Void
    let unhost: () -> Void
    @State private var confirmPublic = false

    var body: some View {
        HStack {
            Button(action: open) {
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(":\(port.port)").font(.body.monospacedDigit()).foregroundStyle(.primary)
                            if port.hosted?.isPublic == true {
                                Text("Public").font(.caption2.weight(.semibold)).foregroundStyle(Color.entWarning)
                            }
                        }
                        if !port.process.isEmpty {
                            Text(port.process).font(.caption).foregroundStyle(.secondary)
                        }
                        if let address = port.hosted?.tcpAddress, !address.isEmpty {
                            HStack(spacing: 6) {
                                Text("Public TCP").font(.caption2.weight(.semibold)).foregroundStyle(Color.entWarning)
                                Text(address).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                            }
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
                    Button("Make Public", systemImage: "globe") { confirmPublic = true }
                }
                if let address = port.hosted?.tcpAddress, !address.isEmpty {
                    Button("Copy TCP Address", systemImage: "doc.on.doc") { UIPasteboard.general.string = address }
                } else if offersTCP, port.hosted != nil {
                    Button("Add TCP Address", systemImage: "network", action: addTCP)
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
            .confirmationDialog("Make port \(port.port) public?", isPresented: $confirmPublic, titleVisibility: .visible) {
                Button("Make Public") { setPublic(true) }
            } message: {
                Text("Anyone with the link can open it, without signing in.")
            }
            .disabled(!running)
            .accessibilityLabel("Options for port \(port.port)")
        }
    }
}

struct UsageMeter: View {
    let title: String
    let value: String
    let points: [UsagePoint]
    let fraction: Double?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                Text(title).font(.subheadline.weight(.medium))
                Spacer()
                Text(value)
                    .font(.subheadline.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
            if points.count > 1 {
                UsageGraph(points: points)
                    .frame(height: 44)
            } else if let fraction {
                ProgressView(value: fraction)
                    .tint(fraction > 0.85 ? Color.entWarning : .accentColor)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(title)
        .accessibilityValue(value)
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
