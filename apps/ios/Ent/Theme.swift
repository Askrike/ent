import SwiftUI
import UIKit
import EntKit

extension Color {
    static let entPage = Color(lightHex: 0xF5F5F3, darkHex: 0x111113)
    static let ink = Color(lightHex: 0x1C1C1A, darkHex: 0xE6E6E8)
    static let inkText = Color(lightHex: 0xFFFFFF, darkHex: 0x151517)
    static let entSuccess = Color(lightHex: 0x147D44, darkHex: 0x3FCA7F)
    static let entWarning = Color(lightHex: 0xB86E00, darkHex: 0xF0A92E)
    static let entDanger = Color(lightHex: 0xCC2A30, darkHex: 0xFF5C63)
    static let entNeutral = Color(lightHex: 0xA3A39E, darkHex: 0x6F6F75)

    init(lightHex light: UInt32, darkHex dark: UInt32) {
        self.init(uiColor: UIColor { traits in
            UIColor(hex: traits.userInterfaceStyle == .dark ? dark : light)
        })
    }
}

extension UIColor {
    convenience init(hex: UInt32) {
        self.init(
            red: CGFloat((hex >> 16) & 0xFF) / 255,
            green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255,
            alpha: 1
        )
    }
}

extension View {
    func entPageBackground() -> some View {
        scrollContentBackground(.hidden)
            .background(Color.entPage)
    }
}

struct InkButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.controlSize) private var controlSize

    private var small: Bool { controlSize == .small || controlSize == .mini }
    private var large: Bool { controlSize == .large || controlSize == .extraLarge }

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(small ? .subheadline.weight(.semibold) : .body.weight(.semibold))
            .foregroundStyle(Color.inkText)
            .padding(.horizontal, small ? 12 : large ? 20 : 16)
            .padding(.vertical, small ? 6 : large ? 13 : 8)
            .background(Color.ink, in: Capsule())
            .opacity(isEnabled ? (configuration.isPressed ? 0.75 : 1) : 0.4)
            .contentShape(Capsule())
    }
}

extension ButtonStyle where Self == InkButtonStyle {
    static var ink: InkButtonStyle { InkButtonStyle() }
}

struct FailureAlert: ViewModifier {
    let title: String
    @Binding var failure: ShownError?
    @Environment(\.openURL) private var openURL

    func body(content: Content) -> some View {
        content.alert(title, isPresented: Binding(get: { failure != nil }, set: { if !$0 { failure = nil } }), presenting: failure) { shown in
            if let link = shown.link, let url = link.url {
                Button(link.title) { openURL(url) }
                Button("Not Now", role: .cancel) {}
            } else {
                Button("OK", role: .cancel) {}
            }
        } message: { shown in
            Text(shown.message)
        }
    }
}

extension View {
    func failureAlert(_ title: String, failure: Binding<ShownError?>) -> some View {
        modifier(FailureAlert(title: title, failure: failure))
    }
}

struct FailureText: View {
    let failure: ShownError

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(failure.message)
                .foregroundStyle(Color.entDanger)
                .fixedSize(horizontal: false, vertical: true)
            if let link = failure.link, let url = link.url {
                Link(link.title, destination: url)
                    .font(.body.weight(.semibold))
            }
        }
    }
}

struct SignedInLink<Content: View>: View {
    let account: Account
    let url: URL
    @ViewBuilder let label: Content

    var body: some View {
        Button {
            Task {
                let target = await account.signedInURL(url)
                _ = await UIApplication.shared.open(target)
            }
        } label: {
            label
        }
    }
}
