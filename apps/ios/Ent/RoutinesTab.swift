import SwiftUI
import EntKit

struct RoutinesTab: View {
    let account: Account
    @State private var path: [Route] = []
    @State private var creating = false
    @State private var query = ""
    @State private var actionError: ShownError?
    @State private var deleting: Routine?
    @State private var showFinished = false

    var body: some View {
        NavigationStack(path: $path) {
            List {
                ForEach(sections) { section in
                    Section {
                        ForEach(section.folded && !showFinished && query.isEmpty ? [] : section.routines) { routine in
                            NavigationLink(value: Route.routine(routine.id)) {
                                RoutineRow(routine: routine, busy: account.busyRoutines.contains(routine.id))
                            }
                            .swipeActions(edge: .leading, allowsFullSwipe: false) {
                                Button("Run Now", systemImage: "play.fill") { act { try await account.runNow(routine) } }
                                    .tint(.accentColor)
                            }
                            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                Button("Delete", systemImage: "trash", role: .destructive) { deleting = routine }
                                if routine.status != .done && routine.status != .expired {
                                    Button(routine.isPaused ? "Resume" : "Pause", systemImage: routine.isPaused ? "play.circle" : "pause.circle") {
                                        act { try await account.setPaused(routine, !routine.isPaused) }
                                    }
                                    .tint(Color.entWarning)
                                }
                            }
                        }
                    } header: {
                        if section.folded {
                            Button {
                                withAnimation { showFinished.toggle() }
                            } label: {
                                Label(section.title, systemImage: showFinished ? "chevron.down" : "chevron.right")
                            }
                            .accessibilityValue(showFinished ? "Shown" : "Hidden")
                        } else {
                            Text(section.title)
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .entPageBackground()
            .navigationTitle("Routines")
            .searchable(text: $query, prompt: "Search routines")
            .refreshable { await account.reloadRoutines() }
            .overlay { emptyState }
            .confirmationDialog(
                "Delete \(deleting?.displayName ?? "this routine")?",
                isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
                titleVisibility: .visible,
                presenting: deleting
            ) { routine in
                Button("Delete Routine", role: .destructive) {
                    act { try await account.delete(routine) }
                }
            } message: { _ in
                Text("It stops running. Its past runs and sessions stay.")
            }
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        creating = true
                    } label: {
                        Label("New Routine", systemImage: "plus")
                    }
                    .accessibilityIdentifier("newRoutine")
                }
            }
            .navigationDestination(for: Route.self) { route in
                RouteView(account: account, route: route)
            }
            .sheet(isPresented: $creating) {
                NewRoutineView(account: account) { routine in
                    creating = false
                    path.append(.routine(routine.id))
                }
            }
            .failureAlert("Couldn’t Do That", failure: $actionError)
        }
    }

    private var sections: [RoutineGroup] {
        let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
        let visible = account.sortedRoutines.filter { routine in
            needle.isEmpty || [routine.displayName, routine.prompt, routine.describe, routine.whereText].contains { $0.lowercased().contains(needle) }
        }
        return RoutineGroups.group(visible)
    }

    @ViewBuilder
    private var emptyState: some View {
        if account.routines.isEmpty {
            if !account.routinesLoaded, let problem = account.routinesError {
                ContentUnavailableView {
                    Label("Couldn’t Load Routines", systemImage: "wifi.exclamationmark")
                } description: {
                    Text(problem)
                } actions: {
                    Button("Try Again") { Task { await account.reloadRoutines() } }
                        .buttonStyle(.bordered)
                }
            } else if !account.routinesLoaded {
                ProgressView("Loading routines…")
            } else {
                ContentUnavailableView {
                    Label("No Routines", systemImage: "clock.arrow.circlepath")
                } description: {
                    Text("Routines run Claude on a schedule. Make one here, or ask Claude in a session to do something later.")
                } actions: {
                    Button("New Routine") { creating = true }
                        .buttonStyle(.bordered)
                }
            }
        } else if sections.isEmpty {
            ContentUnavailableView.search(text: query)
        }
    }

    private func act(_ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
            } catch {
                actionError = ShownError(error)
            }
        }
    }
}

struct RoutineRow: View {
    let routine: Routine
    let busy: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline) {
                Text(routine.displayName)
                    .font(.body.weight(.medium))
                    .lineLimit(1)
                if routine.status != .active {
                    Text(routine.status.label)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: 8)
                if busy {
                    ProgressView().controlSize(.small)
                } else if let next = routine.nextFireAt, routine.status == .active {
                    Text(next, format: .relative(presentation: .numeric, unitsStyle: .abbreviated))
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
            if !routine.describe.isEmpty {
                Text(routine.describe)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            if let run = routine.lastRun {
                RunStatusLine(run: run)
            } else if !routine.whereText.isEmpty {
                Text(routine.whereText)
                    .font(.caption)
                    .foregroundStyle(.tertiary)
                    .lineLimit(1)
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
    }
}

struct RunStatusLine: View {
    let run: RoutineRun

    var body: some View {
        HStack(spacing: 5) {
            Circle()
                .fill(color)
                .frame(width: 6, height: 6)
            Text(text)
                .lineLimit(1)
        }
        .font(.caption)
        .foregroundStyle(.secondary)
    }

    private var color: Color {
        if run.status.active { return .accentColor }
        switch run.passed {
        case true?: return .entSuccess
        case false?: return .entDanger
        default: return .entNeutral
        }
    }

    private var text: String {
        var parts = [run.verdict]
        if let when = run.finishedAt ?? run.startedAt ?? run.createdAt {
            parts.append(RelativeTime.short(when))
        }
        let summary = ToolInput.oneLine(run.note, max: 80)
        if !summary.isEmpty { parts.append(summary) }
        return parts.joined(separator: " · ")
    }
}

struct RoutineDetailView: View {
    let account: Account
    let routineId: String
    @State private var runs: [RoutineRun] = []
    @State private var loadingRuns = true
    @State private var confirmDelete = false
    @State private var actionError: ShownError?
    @State private var started = 0
    @Environment(\.dismiss) private var dismiss
    @Environment(Router.self) private var router

    var body: some View {
        Group {
            if let routine = account.routine(routineId) {
                content(routine)
            } else {
                ContentUnavailableView("Routine Not Found", systemImage: "clock.arrow.circlepath", description: Text("It may have been deleted."))
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .task(id: account.routine(routineId)?.lastRun?.id) {
            await loadRuns()
        }
        .refreshable {
            await account.reloadRoutines()
            await loadRuns()
        }
        .sensoryFeedback(.success, trigger: started)
        .failureAlert("Couldn’t Do That", failure: $actionError)
    }

    private func content(_ routine: Routine) -> some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(routine.displayName).font(.title3.weight(.semibold))
                    HStack(spacing: 6) {
                        Circle().fill(routine.status == .active ? Color.entSuccess : Color.entNeutral).frame(width: 7, height: 7)
                        Text(routine.status.label)
                        if !routine.statusReason.isEmpty {
                            Text("· \(routine.statusReason)").lineLimit(2)
                        }
                    }
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                }
                .padding(.vertical, 4)
                HStack(spacing: 10) {
                    Button {
                        act {
                            try await account.runNow(routine)
                            started += 1
                        }
                    } label: {
                        Label("Run Now", systemImage: "play.fill").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.ink)
                    .disabled(account.busyRoutines.contains(routine.id))
                    Button {
                        act { try await account.setPaused(routine, !routine.isPaused) }
                    } label: {
                        Label(routine.isPaused ? "Resume" : "Pause", systemImage: routine.isPaused ? "play.circle" : "pause.circle").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)
                    .disabled(account.busyRoutines.contains(routine.id) || routine.status == .done || routine.status == .expired)
                }
                .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 12, trailing: 16))
            }
            Section("Schedule") {
                if routine.triggers.isEmpty {
                    Text(routine.describe.isEmpty ? "No schedule" : routine.describe).foregroundStyle(.secondary)
                }
                ForEach(routine.triggers) { trigger in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(trigger.describe.isEmpty ? trigger.kind.capitalized : trigger.describe)
                        if let next = trigger.nextFireAt {
                            Text("Next \(next.formatted(date: .abbreviated, time: .shortened))")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        if !trigger.url.isEmpty {
                            Text(trigger.url)
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                    }
                    .opacity(trigger.enabled ? 1 : 0.5)
                }
                if !routine.whereText.isEmpty {
                    LabeledContent("Where", value: routine.whereText)
                }
                if !routine.timezone.isEmpty {
                    LabeledContent("Time zone", value: routine.timezone)
                }
            }
            Section("Prompt") {
                Text(routine.prompt.isEmpty ? "—" : routine.prompt)
                    .textSelection(.enabled)
                    .font(.callout)
            }
            Section {
                if loadingRuns && runs.isEmpty {
                    HStack {
                        ProgressView()
                        Text("Loading runs…").foregroundStyle(.secondary)
                    }
                } else if runs.isEmpty {
                    Text("It hasn’t run yet.").foregroundStyle(.secondary)
                }
                ForEach(RoutineRun.foldSkipped(runs).prefix(20)) { entry in
                    RunRow(run: entry.run, alsoSkipped: entry.alsoSkipped) { key in router.show(key) }
                }
            } header: {
                Text("Runs")
            }
            Section {
                SignedInLink(account: account, url: account.client.dashboardURL("/routines/\(routine.id)")) {
                    Label("Edit in Dashboard", systemImage: "safari")
                }
                Button("Delete Routine", role: .destructive) { confirmDelete = true }
            }
        }
        .listStyle(.insetGrouped)
        .entPageBackground()
        .navigationTitle(routine.displayName)
        .confirmationDialog("Delete \(routine.displayName)?", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete Routine", role: .destructive) {
                act {
                    try await account.delete(routine)
                    dismiss()
                }
            }
        } message: {
            Text("It stops running. Its past runs and sessions stay.")
        }
    }

    private func loadRuns() async {
        loadingRuns = true
        defer { loadingRuns = false }
        if let fresh = try? await account.client.runs(routineId: routineId, limit: 50) {
            runs = fresh
        }
    }

    private func act(_ action: @escaping () async throws -> Void) {
        Task {
            do {
                try await action()
                await loadRuns()
            } catch {
                actionError = ShownError(error)
            }
        }
    }
}

struct RunRow: View {
    let run: RoutineRun
    var alsoSkipped = 0
    let open: (SessionKey) -> Void

    var body: some View {
        Button {
            if let key = run.session?.key { open(key) }
        } label: {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    HStack {
                        Text(run.verdict).font(.subheadline.weight(.medium)).foregroundStyle(.primary)
                        if alsoSkipped > 0 {
                            Text("\(alsoSkipped + 1) times").font(.caption2).foregroundStyle(.secondary)
                                .accessibilityLabel("Skipped \(alsoSkipped + 1) times in a row; the newest is shown")
                        }
                        if run.manual {
                            Text("Manual").font(.caption2).foregroundStyle(.secondary)
                        }
                        Spacer()
                        if let when = run.startedAt ?? run.createdAt {
                            Text(when.formatted(date: .abbreviated, time: .shortened))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    let detail = run.note
                    if !detail.isEmpty {
                        Text(detail).font(.footnote).foregroundStyle(.secondary).lineLimit(3)
                    }
                    if let session = run.session, !session.sandboxName.isEmpty {
                        Text(session.title.isEmpty ? session.sandboxName : "\(session.title) · \(session.sandboxName)")
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                            .lineLimit(1)
                    }
                }
                if run.session?.key != nil {
                    Image(systemName: "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.tertiary)
                        .padding(.top, 4)
                        .accessibilityHidden(true)
                }
            }
        }
        .buttonStyle(.plain)
        .disabled(run.session?.key == nil)
        .accessibilityElement(children: .combine)
        .accessibilityHint(run.session?.key == nil ? "" : "Opens the run’s session")
    }
}

struct NewRoutineView: View {
    let account: Account
    let onCreated: (Routine) -> Void
    @State private var draft = RoutineDraft()
    @State private var saving = false
    @State private var error: String?
    @State private var time = Calendar.current.date(bySettingHour: 9, minute: 0, second: 0, of: Date()) ?? Date()
    @Environment(\.dismiss) private var dismiss
    @FocusState private var promptFocused: Bool

    private var namePlaceholder: String {
        let suggested = RoutineDraft.titleFromPrompt(draft.prompt)
        return suggested.isEmpty ? "Named after what Claude should do" : suggested
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("What should Claude do?", text: $draft.prompt, axis: .vertical)
                        .lineLimit(3...10)
                        .focused($promptFocused)
                        .accessibilityIdentifier("routinePrompt")
                    TextField(namePlaceholder, text: $draft.title)
                }
                Section("When") {
                    Picker("Repeat", selection: $draft.repeatRule) {
                        ForEach(RoutineDraft.Repeat.allCases) { rule in
                            Text(rule.label).tag(rule)
                        }
                    }
                    switch draft.repeatRule {
                    case .once:
                        DatePicker("Run at", selection: $draft.onceAt, in: Date()...)
                    case .interval:
                        Stepper("Every \(draft.everyHours) hour\(draft.everyHours == 1 ? "" : "s")", value: $draft.everyHours, in: 1...168)
                    case .weekly:
                        Picker("Day", selection: $draft.weekday) {
                            ForEach(1...7, id: \.self) { day in
                                Text(Calendar.current.weekdaySymbols[day - 1]).tag(day)
                            }
                        }
                        DatePicker("Time", selection: $time, displayedComponents: .hourAndMinute)
                    default:
                        DatePicker("Time", selection: $time, displayedComponents: .hourAndMinute)
                    }
                }
                Section("Where") {
                    Picker("Runs", selection: $draft.target) {
                        ForEach(RoutineDraft.Target.allCases) { target in
                            Text(target.label).tag(target)
                        }
                    }
                    switch draft.target {
                    case .sandbox, .fork:
                        Picker("Sandbox", selection: $draft.sandboxId) {
                            Text("Choose…").tag("")
                            ForEach(account.sandboxes.sorted { $0.name < $1.name }) { sandbox in
                                Text(sandbox.name).tag(sandbox.id)
                            }
                        }
                    case .template:
                        Picker("Template", selection: $draft.templateName) {
                            Text("Choose…").tag("")
                            ForEach(account.templates.filter { $0.state == .ready }) { template in
                                Text(template.name).tag(template.name)
                            }
                        }
                    case .session:
                        let choices = Array(account.sessions.filter { !$0.archived }.sorted { $0.sortDate > $1.sortDate }.prefix(40))
                        let labels = ClaudeSession.choiceLabels(choices)
                        Picker("Session", selection: sessionBinding) {
                            Text("Choose…").tag("")
                            ForEach(choices) { session in
                                Text(labels[session.sandboxId + "/" + session.id] ?? session.displayTitle).tag(session.sandboxId + "/" + session.id)
                            }
                        }
                    }
                    if draft.target != .session {
                        Picker("Model", selection: $draft.model) {
                            ForEach(ModelChoice.settingsChoices(current: draft.model)) { choice in
                                Text(choice.label).tag(choice.value)
                            }
                        }
                    }
                }
                Section {
                    Toggle("Start active", isOn: $draft.active)
                } footer: {
                    if let error {
                        Text(error).foregroundStyle(Color.entDanger)
                    } else if let problem = draft.problem, !draft.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text(problem).foregroundStyle(Color.entWarning)
                    } else {
                        Text("Times use \(TimeZone.current.identifier). Advanced options such as webhooks, retries and several triggers are in the dashboard.")
                    }
                }
            }
            .navigationTitle("New Routine")
            .navigationBarTitleDisplayMode(.inline)
            .interactiveDismissDisabled(saving)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if saving {
                        ProgressView()
                    } else {
                        Button("Create", action: create)
                            .disabled(draft.problem != nil)
                            .accessibilityIdentifier("createRoutine")
                    }
                }
            }
            .onAppear {
                promptFocused = true
                if draft.sandboxId.isEmpty {
                    draft.sandboxId = account.sandboxes.first(where: { $0.state == .running })?.id ?? ""
                }
            }
            .onChange(of: time) { _, value in
                let parts = Calendar.current.dateComponents([.hour, .minute], from: value)
                draft.hour = parts.hour ?? 9
                draft.minute = parts.minute ?? 0
            }
        }
    }

    private var sessionBinding: Binding<String> {
        Binding {
            draft.session.map { $0.sandboxId + "/" + $0.claudeId } ?? ""
        } set: { value in
            guard let session = account.sessions.first(where: { $0.sandboxId + "/" + $0.id == value }) else {
                draft.session = nil
                return
            }
            draft.session = SessionRef(sandboxId: session.sandboxId, sandboxName: session.sandboxName, claudeId: session.id, title: session.displayTitle)
        }
    }

    private func create() {
        saving = true
        error = nil
        Task {
            defer { saving = false }
            do {
                let routine = try await account.create(draft)
                onCreated(routine)
            } catch {
                self.error = Account.failure("Could not create the routine", error)
            }
        }
    }
}
