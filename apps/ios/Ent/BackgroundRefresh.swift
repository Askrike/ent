import BackgroundTasks
import Foundation
import UserNotifications
import EntKit

enum BackgroundRefresh {
    static let identifier = "com.askrike.ent.refresh"
    static let enabledKey = "alerts.enabled"
    private static let watchKey = "alerts.watch"

    static var isEnabled: Bool {
        UserDefaults.standard.bool(forKey: enabledKey)
    }

    static func register() {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: identifier, using: nil) { task in
            guard let refresh = task as? BGAppRefreshTask else {
                task.setTaskCompleted(success: false)
                return
            }
            handle(refresh)
        }
    }

    static func schedule() {
        guard isEnabled, !Launch.isDemo else { return }
        let request = BGAppRefreshTaskRequest(identifier: identifier)
        request.earliestBeginDate = Date(timeIntervalSinceNow: 10 * 60)
        try? BGTaskScheduler.shared.submit(request)
    }

    static func remember(_ sessions: [ClaudeSession]) {
        guard let data = try? JSONEncoder().encode(SessionWatch(sessions)) else { return }
        UserDefaults.standard.set(data, forKey: watchKey)
    }

    static func forget() {
        UserDefaults.standard.removeObject(forKey: watchKey)
        let center = UNUserNotificationCenter.current()
        center.removeAllDeliveredNotifications()
        center.removeAllPendingNotificationRequests()
        center.setBadgeCount(0) { _ in }
    }

    private static func previous() -> SessionWatch {
        guard let data = UserDefaults.standard.data(forKey: watchKey), let watch = try? JSONDecoder().decode(SessionWatch.self, from: data) else { return SessionWatch() }
        return watch
    }

    private static func handle(_ task: BGAppRefreshTask) {
        schedule()
        let work = Task {
            await check()
            task.setTaskCompleted(success: true)
        }
        task.expirationHandler = {
            work.cancel()
        }
    }

    static func check() async {
        guard isEnabled, let credentials = KeychainCredentialStore().load() else { return }
        let client = APIClient(baseURL: credentials.server, token: credentials.token, transport: URLSessionTransport(requestTimeout: 15))
        guard let sessions = try? await client.allSessions() else { return }
        let alerts = previous().alerts(for: sessions)
        remember(sessions)
        for alert in alerts {
            await post(alert)
        }
    }

    private static func post(_ alert: SessionAlert) async {
        let content = UNMutableNotificationContent()
        content.title = alert.title
        content.body = alert.body
        content.sound = .default
        content.threadIdentifier = alert.threadIdentifier
        content.interruptionLevel = .active
        content.userInfo = ["sandboxId": alert.key.sandboxId, "sessionId": alert.key.sessionId]
        let request = UNNotificationRequest(identifier: alert.threadIdentifier + "/" + alert.reason.rawValue, content: content, trigger: nil)
        try? await UNUserNotificationCenter.current().add(request)
    }

    static func requestPermission() async -> Bool {
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) ?? false
        UserDefaults.standard.set(granted, forKey: enabledKey)
        if granted { schedule() }
        return granted
    }
}
