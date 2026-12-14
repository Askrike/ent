import SwiftUI
import EntKit

enum Appearance: String, CaseIterable, Identifiable {
    case system, light, dark
    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: "System"
        case .light: "Light"
        case .dark: "Dark"
        }
    }

    var scheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

struct RootView: View {
    @Environment(AppModel.self) private var app
    @AppStorage("appearance") private var appearance = Appearance.system.rawValue

    var body: some View {
        ZStack {
            if let account = app.account {
                MainView(account: account)
                    .id(ObjectIdentifier(account))
                    .transition(.opacity)
            } else if let signIn = app.signIn {
                SignInView(model: signIn, notice: app.notice)
                    .transition(.opacity)
            }
        }
        .animation(.smooth(duration: 0.25), value: app.account.map { ObjectIdentifier($0) })
        .preferredColorScheme(Appearance(rawValue: appearance)?.scheme)
    }
}

struct MainView: View {
    let account: Account
    @Environment(Router.self) private var router

    var body: some View {
        @Bindable var router = router
        TabView(selection: $router.tab) {
            Tab("Sessions", systemImage: "bubble.left.and.text.bubble.right", value: AppTab.sessions) {
                SessionsTab(account: account)
            }
            .badge(account.sessionsNeedingYou)
            Tab("Sandboxes", systemImage: "shippingbox", value: AppTab.sandboxes) {
                SandboxesTab(account: account)
            }
            Tab("Routines", systemImage: "clock.arrow.circlepath", value: AppTab.routines) {
                RoutinesTab(account: account)
            }
            Tab("Settings", systemImage: "gearshape", value: AppTab.settings) {
                SettingsView(account: account)
            }
        }
        .task {
            await account.restoreCache()
            account.activate()
        }
    }
}
