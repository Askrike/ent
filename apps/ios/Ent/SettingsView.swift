import SwiftUI
import UserNotifications
import EntKit

struct SettingsView: View {
    let account: Account
    @Environment(AppModel.self) private var app
    @AppStorage(BackgroundRefresh.enabledKey) private var alerts = false
    @State private var confirmSignOut = false
    @State private var signingOut = false
    @State private var denied = false

    var body: some View {
        NavigationStack {
            Form {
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
                Section("Connection") {
                    LabeledContent("Live updates", value: connectionText)
                    if let refreshed = account.lastRefresh {
                        LabeledContent("Last refreshed", value: refreshed.formatted(date: .omitted, time: .shortened))
                    }
                }
                Section {
                    Link(destination: account.client.dashboardURL("/sessions")) {
                        Label("Open Dashboard", systemImage: "safari")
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
                    Text("Signing out revokes this iPhone's token on the server.")
                }
                Section {
                    LabeledContent("Version", value: version)
                }
            }
            .navigationTitle("Settings")
            .confirmationDialog("Sign out of \(account.credentials.server.host ?? "this server")?", isPresented: $confirmSignOut, titleVisibility: .visible) {
                Button("Sign Out", role: .destructive) {
                    signingOut = true
                    Task { await app.signOut() }
                }
            }
            .task {
                let settings = await UNUserNotificationCenter.current().notificationSettings()
                denied = settings.authorizationStatus == .denied
                if denied { alerts = false }
            }
        }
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
