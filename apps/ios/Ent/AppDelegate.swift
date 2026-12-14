import UIKit
import UserNotifications
import EntKit

final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        if !Launch.isDemo {
            BackgroundRefresh.register()
        }
        return true
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .list, .sound]
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let info = response.notification.request.content.userInfo
        guard let sandboxId = info["sandboxId"] as? String, let sessionId = info["sessionId"] as? String else { return }
        await MainActor.run {
            Router.shared.show(SessionKey(sandboxId: sandboxId, sessionId: sessionId))
        }
    }
}
