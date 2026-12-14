import SwiftUI
import EntKit

struct RouteView: View {
    let account: Account
    let route: Route

    var body: some View {
        switch route {
        case .session(let key):
            SessionScreen(account: account, key: key)
                .id(key)
        case .sandbox(let id):
            SandboxDetailView(account: account, sandboxId: id)
                .id(id)
        case .routine(let id):
            RoutineDetailView(account: account, routineId: id)
                .id(id)
        }
    }
}
