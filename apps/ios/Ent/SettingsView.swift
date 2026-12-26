import SwiftUI
import UserNotifications
import EntKit

struct SettingsView: View {
    let account: Account
    @Environment(AppModel.self) private var app
    @AppStorage(BackgroundRefresh.enabledKey) private var alerts = false
    @AppStorage("appearance") private var appearance = Appearance.system.rawValue
    @Environment(\.scenePhase) private var scenePhase
    @State private var settings: SettingsModel
    @State private var confirmSignOut = false
    @State private var signingOut = false
    @State private var denied = false
    @State private var query = ""

    init(account: Account) {
        self.account = account
        _settings = State(initialValue: SettingsModel(account: account))
    }

    var body: some View {
        NavigationStack {
            Form {
                if let found, found.isEmpty {
                    Section {
                        Text(SettingsSearch.noMatch(query))
                            .foregroundStyle(.secondary)
                    }
                }
                if shows(SettingsSearch.account) {
                    Section {
                        HStack(spacing: 14) {
                            Avatar(login: account.user?.login ?? account.credentials.login, url: account.user?.avatarUrl)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(account.user?.displayName ?? account.credentials.login)
                                    .font(.headline)
                                Text(account.credentials.server.host ?? account.credentials.server.absoluteString)
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .padding(.vertical, 4)
                        .accessibilityElement(children: .combine)
                    }
                }
                if !shownPages.isEmpty || (found == nil && !settings.links.isEmpty) {
                    Section {
                        ForEach(shownPages) { page in
                            NavigationLink {
                                ExtensionPageView(account: account, ref: page)
                            } label: {
                                Text(page.displayTitle)
                            }
                        }
                        ForEach(found == nil ? settings.links : [], id: \.href) { link in
                            if let url = link.url {
                                Link(destination: url) {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(link.title)
                                        if !link.detail.isEmpty {
                                            Text(link.detail)
                                                .font(.footnote)
                                                .foregroundStyle(.secondary)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
                if shows(SettingsSearch.claude) {
                    ClaudeAccountsSection(settings: settings)
                }
                if shows(SettingsSearch.sessionModel) || shows(SettingsSearch.environment) || shows(SettingsSearch.git) || (shows(SettingsSearch.github) && settings.integrations?.github != nil) {
                    Section {
                        if shows(SettingsSearch.sessionModel) {
                            Picker("Default model", selection: Binding(get: { settings.defaultModel }, set: { value in Task { await settings.saveDefaultModel(value) } })) {
                                ForEach(ModelChoice.settingsChoices(current: settings.defaultModel)) { choice in
                                    Text(choice.label).tag(choice.value)
                                }
                            }
                        }
                        if shows(SettingsSearch.environment) {
                            NavigationLink {
                                EnvironmentView(settings: settings)
                            } label: {
                                LabeledContent("Environment variables", value: settings.environmentFailed ? "Couldn’t load" : settings.environment.isEmpty ? "None" : "\(settings.environment.count)")
                            }
                        }
                        if shows(SettingsSearch.git) {
                            NavigationLink {
                                GitIdentityView(settings: settings)
                            } label: {
                                LabeledContent("Git identity", value: settings.gitName.isEmpty ? (settings.gitEmail.isEmpty ? "Not set" : settings.gitEmail) : settings.gitName)
                            }
                        }
                        if shows(SettingsSearch.github), let github = settings.integrations?.github {
                            LabeledContent("GitHub", value: githubText(github))
                            if let url = URL(string: github.installURL), !github.installURL.isEmpty {
                                Link("Manage GitHub Repositories", destination: url)
                            }
                        }
                    } header: {
                        Text("Sandboxes")
                    } footer: {
                        Text("New sessions start with the default model. You can pick another when starting a session, and change the session’s model from inside it. Environment variables reach every sandbox you own within seconds.")
                    }
                }
                if shows(SettingsSearch.autoStop), settings.integrations?.autoStop != nil {
                    Section {
                        Picker("Auto-stop", selection: Binding(get: { settings.autoStop.selection }, set: { value in Task { await settings.setDefaultAutoStop(value) } })) {
                            ForEach(settings.autoStop.choices) { choice in
                                Text(choice.label).tag(choice.value)
                            }
                        }
                        .disabled(settings.savingAutoStop)
                    } footer: {
                        Text(settings.autoStop.footer)
                    }
                }
                if shows(SettingsSearch.notifications) {
                    Section {
                        Toggle("Alert Me When Claude Needs Me", isOn: Binding(get: { alerts }, set: setAlerts))
                        if denied {
                            Button("Allow Notifications in Settings") {
                                if let url = URL(string: UIApplication.openNotificationSettingsURLString) {
                                    UIApplication.shared.open(url)
                                }
                            }
                        }
                    } header: {
                        Text("Notifications")
                    } footer: {
                        Text("The app checks your sessions in the background a few times an hour and tells you when one needs you or finishes. Instant alerts need push support on the server, which is coming.")
                    }
                }
                if shows(SettingsSearch.appearance) {
                    Section("Appearance") {
                        Picker("Appearance", selection: $appearance) {
                            ForEach(Appearance.allCases) { option in
                                Text(option.label).tag(option.rawValue)
                            }
                        }
                        .pickerStyle(.segmented)
                        .labelsHidden()
                    }
                }
                if shows(SettingsSearch.apps) || shows(SettingsSearch.logins) {
                    Section {
                        if shows(SettingsSearch.apps) {
                            NavigationLink {
                                AppsSettingsView(account: account)
                            } label: {
                                Text("Apps")
                            }
                        }
                        if shows(SettingsSearch.logins) {
                            NavigationLink {
                                PasswordManagerView(account: account)
                            } label: {
                                Text("Password Manager")
                            }
                        }
                    } footer: {
                        Text("Apps give Claude tools in your sandboxes. Saved logins let Claude sign in to websites for you.")
                    }
                }
                if found == nil {
                    Section("Connection") {
                        LabeledContent("Live updates", value: connectionText)
                        if let refreshed = account.lastRefresh {
                            LabeledContent("Last refreshed", value: refreshed.formatted(date: .omitted, time: .shortened))
                        }
                    }
                }
                if shows(SettingsSearch.account) {
                    Section {
                        SignedInLink(account: account, url: account.client.dashboardURL("/settings")) {
                            Label("Open Dashboard Settings", systemImage: "safari")
                        }
                        Button(role: .destructive) {
                            confirmSignOut = true
                        } label: {
                            HStack {
                                Text("Sign Out")
                                if signingOut {
                                    Spacer()
                                    ProgressView()
                                }
                            }
                        }
                        .disabled(signingOut)
                    } footer: {
                        Text("Signing out revokes this iPhone’s sign-in on the server. API tokens and server administration are in the web dashboard.")
                    }
                }
                if found == nil {
                    Section {
                        LabeledContent("Version", value: version)
                    }
                }
            }
            .searchable(text: $query, prompt: "Search settings")
            .entPageBackground()
            .navigationTitle("Settings")
            .refreshable { await settings.load() }
            .confirmationDialog("Sign out of \(account.credentials.server.host ?? "this server")?", isPresented: $confirmSignOut, titleVisibility: .visible) {
                Button("Sign Out", role: .destructive) {
                    signingOut = true
                    BackgroundRefresh.forget()
                    Task { await app.signOut() }
                }
            }
            .task {
                await settings.load()
                let status = await UNUserNotificationCenter.current().notificationSettings()
                denied = status.authorizationStatus == .denied
                if denied { alerts = false }
            }
            .onChange(of: scenePhase) { _, phase in
                if phase == .active { Task { await settings.reloadEnvironment() } }
            }
            .onChange(of: account.settingsChanges) { _, _ in
                Task { await settings.reloadEnvironment() }
            }
        }
        .alert("Something Went Wrong", isPresented: Binding(get: { settings.error != nil }, set: { if !$0 { settings.clearError() } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(settings.error ?? "")
        }
    }

    private var found: [SettingsSearchEntry]? {
        SettingsSearch.matches(query, pages: settings.pages)
    }

    private func shows(_ id: String) -> Bool {
        found.map { $0.contains { $0.id == id } } ?? true
    }

    private var shownPages: [PageRef] {
        settings.pages.filter { shows($0.id) }
    }

    private func githubText(_ github: Integrations.GitHub) -> String {
        if !github.configured { return "Not set up" }
        if !github.installed { return "Not installed" }
        let accounts = github.accounts.isEmpty ? [github.account].filter { !$0.isEmpty } : github.accounts
        return accounts.isEmpty ? "Connected" : accounts.joined(separator: ", ")
    }

    private var connectionText: String {
        switch account.connection {
        case .live: "Connected"
        case .connecting: "Connecting…"
        case .offline: "Offline, retrying"
        }
    }

    private var version: String {
        let info = Bundle.main.infoDictionary
        let short = info?["CFBundleShortVersionString"] as? String ?? "?"
        let build = info?["CFBundleVersion"] as? String ?? "?"
        return "\(short) (\(build))"
    }

    private func setAlerts(_ on: Bool) {
        guard on else {
            alerts = false
            return
        }
        Task {
            let granted = await BackgroundRefresh.requestPermission()
            alerts = granted
            denied = !granted
            if granted { BackgroundRefresh.remember(account.sessions) }
        }
    }
}

struct ClaudeAccountsSection: View {
    let settings: SettingsModel

    var body: some View {
        Section {
            if settings.claudeAccounts.isEmpty {
                Text(settings.loading ? "Loading…" : "No Claude account is connected. Add one in the dashboard.")
                    .foregroundStyle(.secondary)
            }
            ForEach(settings.claudeAccounts) { claude in
                Button {
                    guard !claude.active else { return }
                    Task { await settings.activate(claude) }
                } label: {
                    ClaudeAccountRow(claude: claude)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(claude.active ? [.isSelected] : [])
                .accessibilityHint(claude.active ? "In use" : "Use this account for new sessions")
            }
            .onMove { source, destination in
                Task { await settings.moveClaudeAccounts(from: source, to: destination) }
            }
            if !settings.claudeAccounts.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Toggle("Switch accounts automatically", isOn: Binding(get: { settings.autoSwitch.enabled }, set: { value in Task { await settings.setAutoSwitch(value) } }))
                        .disabled(settings.savingAutoSwitch)
                    Text(settings.autoSwitchHint)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    if let last = settings.lastSwitchText() {
                        Text(last)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        } header: {
            HStack {
                Text("Claude")
                if settings.claudeSignedOut {
                    Text("· Sign in again").foregroundStyle(Color.entWarning)
                }
                Spacer()
                if settings.refreshingUsage {
                    ProgressView().controlSize(.mini)
                } else if !settings.claudeAccounts.isEmpty {
                    Button("Refresh") { Task { await settings.refreshUsage() } }
                        .font(.caption)
                        .textCase(nil)
                }
            }
        } footer: {
            VStack(alignment: .leading, spacing: 6) {
                if settings.claudeAccounts.contains(where: \.signedOut) {
                    SignedInLink(account: settings.account, url: settings.account.claudeSettingsURL) {
                        Text("Sign In Again in the Dashboard")
                    }
                    .font(.footnote.weight(.medium))
                }
                if settings.claudeAccounts.count > 1 {
                    Text("Tap an account to use it in your sandboxes.")
                }
            }
        }
    }
}

struct ClaudeAccountRow: View {
    let claude: ClaudeAccount

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(claude.displayName).foregroundStyle(.primary)
                    if !claude.account.isEmpty, claude.account != claude.displayName {
                        Text(claude.account).font(.caption).foregroundStyle(.secondary)
                    }
                }
                Spacer()
                if claude.signedOut {
                    Text("Signed out").font(.caption.weight(.medium)).foregroundStyle(Color.entWarning)
                }
                if claude.active {
                    Image(systemName: "checkmark").foregroundStyle(.tint).font(.body.weight(.semibold))
                }
            }
            if let usage = claude.usage {
                ForEach(usage.windows.filter(\.known)) { window in
                    VStack(alignment: .leading, spacing: 3) {
                        HStack {
                            Text(window.label.isEmpty ? window.name : window.label).font(.caption)
                            Spacer()
                            Text(usageText(window))
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                        ProgressView(value: window.fraction)
                            .tint(window.fraction >= 1 ? Color.entDanger : window.fraction >= 0.8 ? Color.entWarning : .accentColor)
                    }
                    .accessibilityElement(children: .combine)
                }
                if !usage.error.isEmpty {
                    Text(usage.error).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .padding(.vertical, 4)
        .contentShape(Rectangle())
    }

    private func usageText(_ window: ClaudeUsageWindow) -> String {
        let percent = "\(Int(window.utilization.rounded()))%"
        guard let resets = window.resetsAt else { return percent }
        return "\(percent) · resets \(resets.formatted(.relative(presentation: .named)))"
    }
}

struct EnvironmentView: View {
    let settings: SettingsModel
    @State private var adding = false
    @State private var key = ""
    @State private var value = ""
    @State private var formError: String?
    @State private var deleting: EnvVar?

    var body: some View {
        List {
            Section {
                if settings.environmentFailed {
                    HStack {
                        Label("Couldn’t load your environment variables.", systemImage: "exclamationmark.triangle")
                            .foregroundStyle(.secondary)
                        Spacer(minLength: 8)
                        Button("Try Again") { Task { await settings.reloadEnvironment() } }
                            .buttonStyle(.borderless)
                    }
                } else if settings.environment.isEmpty {
                    Text("No variables yet.").foregroundStyle(.secondary)
                }
                ForEach(settings.environment) { variable in
                    HStack {
                        Text(variable.key).font(.body.monospaced())
                        Spacer()
                        Text(variable.secret || variable.value.isEmpty ? "••••••" : variable.value)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    .swipeActions(allowsFullSwipe: false) {
                        Button("Delete", systemImage: "trash", role: .destructive) {
                            deleting = variable
                        }
                    }
                    .contextMenu {
                        Button("Replace Value", systemImage: "pencil") {
                            key = variable.key
                            value = ""
                            adding = true
                        }
                    }
                }
            } footer: {
                Text("API keys and other secrets for your apps. They appear in the environment of every sandbox you own within seconds; restart a program to pick up a change. Values are never shown again.")
            }
        }
        .entPageBackground()
        .navigationTitle("Environment")
        .confirmationDialog(
            "Delete \(deleting?.key ?? "this variable")?",
            isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
            titleVisibility: .visible,
            presenting: deleting
        ) { variable in
            Button("Delete Variable", role: .destructive) {
                Task { await settings.deleteVariable(variable) }
            }
        } message: { _ in
            Text("Its value can’t be shown again. Programs already running keep it until they restart.")
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    key = ""
                    value = ""
                    adding = true
                } label: {
                    Label("Add Variable", systemImage: "plus")
                }
            }
        }
        .onChange(of: adding) { _, open in
            if open { formError = nil }
        }
        .sheet(isPresented: $adding) {
            NavigationStack {
                Form {
                    TextField("NAME", text: $key)
                        .font(.body.monospaced())
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                    SecureField("Value", text: $value)
                    if let formError {
                        Text(formError).foregroundStyle(Color.entDanger)
                    }
                }
                .navigationTitle("Variable")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Cancel") { adding = false }
                    }
                    ToolbarItem(placement: .confirmationAction) {
                        Button(settings.environment.contains { $0.key == key.trimmingCharacters(in: .whitespaces) } ? "Replace" : "Save") {
                            Task {
                                formError = await settings.setVariable(key: key, value: value)
                                if formError == nil { adding = false }
                            }
                        }
                        .disabled(key.isEmpty || value.isEmpty)
                    }
                }
            }
            .presentationDetents([.medium])
        }
    }
}

struct GitIdentityView: View {
    @Bindable var settings: SettingsModel
    @Environment(\.dismiss) private var dismiss
    @State private var saving = false

    var body: some View {
        Form {
            Section {
                TextField("Name", text: $settings.gitName)
                    .textContentType(.name)
                TextField("Email", text: $settings.gitEmail)
                    .textContentType(.emailAddress)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } footer: {
                Text("Commits made in your sandboxes use this name and email.")
            }
        }
        .entPageBackground()
        .navigationTitle("Git Identity")
        .onDisappear {
            if !saving, settings.gitChanged { settings.revertGit() }
        }
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                if saving {
                    ProgressView()
                } else {
                    Button("Save") {
                        saving = true
                        Task {
                            await settings.saveGit()
                            saving = false
                            if settings.error == nil { dismiss() }
                        }
                    }
                    .disabled(!settings.gitChanged)
                }
            }
        }
    }
}

struct AppsSettingsView: View {
    let account: Account
    @State private var model: AppsModel
    @State private var asking: ConnectedApp?
    @State private var signingIn: String?

    init(account: Account) {
        self.account = account
        _model = State(initialValue: AppsModel(account: account))
    }

    var body: some View {
        List {
            Section {
                if !model.loaded {
                    ProgressView()
                } else if model.connected.isEmpty {
                    Text("No apps connected yet.").foregroundStyle(.secondary)
                }
                ForEach(model.connected) { row in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(row.title)
                        Text(row.status)
                            .font(.caption)
                            .foregroundStyle(row.connection.needsSignIn ? Color.entWarning : .secondary)
                        if row.signsInAgainHere {
                            Button {
                                guard signingIn == nil else { return }
                                signingIn = row.id
                                Task {
                                    let target = await account.signedInURL(model.signInAgainURL(row))
                                    _ = await UIApplication.shared.open(target)
                                    signingIn = nil
                                }
                            } label: {
                                HStack(spacing: 6) {
                                    if signingIn == row.id { ProgressView().controlSize(.small) }
                                    Text("Sign In Again")
                                }
                            }
                            .font(.footnote)
                            .buttonStyle(.borderless)
                            .disabled(signingIn != nil && signingIn != row.id)
                        }
                    }
                    .opacity(model.disconnecting.contains(row.id) ? 0.5 : 1)
                    .swipeActions(allowsFullSwipe: false) {
                        if row.canDisconnect {
                            Button("Disconnect", systemImage: "xmark", role: .destructive) {
                                asking = row
                            }
                        }
                    }
                }
            } header: {
                Text("Connected")
            } footer: {
                Text("Claude can use these apps’ tools in your sandboxes, also in sessions that are already running. Swipe to disconnect one.")
            }
            Section {
                SignedInLink(account: account, url: model.moreURL) {
                    Label("Connect More Apps", systemImage: "safari")
                }
            } footer: {
                Text("Connecting an app signs you in to it in Safari.")
            }
        }
        .entPageBackground()
        .navigationTitle("Apps")
        .task { await model.load() }
        .refreshable { await model.load() }
        .confirmationDialog(
            asking.map(AppsModel.disconnectQuestion) ?? "",
            isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
            titleVisibility: .visible,
            presenting: asking
        ) { row in
            Button("Disconnect", role: .destructive) {
                Task { await model.disconnect(row) }
            }
        } message: { _ in
            Text(AppsModel.disconnectNote)
        }
        .alert("Something Went Wrong", isPresented: Binding(get: { model.error != nil }, set: { if !$0 { model.error = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.error ?? "")
        }
    }
}

struct PasswordManagerView: View {
    let account: Account
    @State private var model: LoginsModel
    @State private var asking: SavedLogin?

    init(account: Account) {
        self.account = account
        _model = State(initialValue: LoginsModel(account: account))
    }

    var body: some View {
        List {
            Section {
                if !model.loaded {
                    ProgressView()
                } else if model.logins.isEmpty {
                    Text("No saved logins yet.").foregroundStyle(.secondary)
                }
                ForEach(model.logins) { login in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(login.siteName)
                        Text(login.detail)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Text(model.usedBy(login))
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    .opacity(model.deleting.contains(login.id) ? 0.5 : 1)
                    .swipeActions(allowsFullSwipe: false) {
                        Button("Delete", systemImage: "trash", role: .destructive) {
                            asking = login
                        }
                    }
                }
            } header: {
                Text("Saved Logins")
            } footer: {
                Text("Claude signs in with these in a sandbox’s browser. They’re stored encrypted on your server and never shown to Claude. Swipe to delete one.")
            }
            Section {
                SignedInLink(account: account, url: model.dashboardURL) {
                    Label("Add or Edit Logins", systemImage: "safari")
                }
            } footer: {
                Text("Adding a login, editing one and choosing which sandboxes may use it happen in the dashboard.")
            }
        }
        .entPageBackground()
        .navigationTitle("Password Manager")
        .task { await model.load() }
        .refreshable { await model.load() }
        .confirmationDialog(
            asking?.deleteQuestion ?? "",
            isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
            titleVisibility: .visible,
            presenting: asking
        ) { login in
            Button("Delete Login", role: .destructive) {
                Task { await model.delete(login) }
            }
        } message: { login in
            Text(login.deleteNote)
        }
        .alert("Something Went Wrong", isPresented: Binding(get: { model.error != nil }, set: { if !$0 { model.error = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.error ?? "")
        }
    }
}

struct Avatar: View {
    let login: String
    let url: String?

    var body: some View {
        AsyncImage(url: url.flatMap { URL(string: $0) }) { phase in
            if let image = phase.image {
                image.resizable().scaledToFill()
            } else {
                ZStack {
                    Color.accentColor.opacity(0.2)
                    Text(login.prefix(1).uppercased())
                        .font(.title2.weight(.semibold))
                        .foregroundStyle(.tint)
                }
            }
        }
        .frame(width: 48, height: 48)
        .clipShape(Circle())
        .accessibilityHidden(true)
    }
}
