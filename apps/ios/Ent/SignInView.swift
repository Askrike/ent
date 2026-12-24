import AuthenticationServices
import SwiftUI
import EntKit

struct SignInView: View {
    @Bindable var model: SignInModel
    let notice: String?
    @State private var web = WebAuthenticator()
    @State private var showToken = false
    @State private var showOwnServer = false
    @FocusState private var serverFocused: Bool
    @AppStorage("lastServer") private var lastServer = ""

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) {
                header
                if let notice {
                    Label(notice, systemImage: "exclamationmark.circle")
                        .font(.subheadline)
                        .foregroundStyle(Color.entWarning)
                }
                if let code = model.userCode {
                    approval(code)
                } else if showOwnServer {
                    serverForm
                } else {
                    hostedChoice
                }
                if case .failed(let message) = model.phase {
                    Label(message, systemImage: "xmark.octagon")
                        .font(.subheadline)
                        .foregroundStyle(Color.entDanger)
                        .accessibilityIdentifier("signInError")
                }
            }
            .padding(.horizontal, 24)
            .padding(.top, 64)
            .padding(.bottom, 32)
            .frame(maxWidth: 520)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(Color.entPage)
        .onAppear {
            guard SignInModel.prefersOwnServer(lastServer) else { return }
            showOwnServer = true
            if model.serverText.isEmpty { model.serverText = lastServer }
        }
        .onChange(of: model.phase) { _, phase in
            if case .approving = phase { return }
            web.cancel()
        }
        .sensoryFeedback(.error, trigger: model.phase) { _, phase in
            if case .failed = phase { return true }
            return false
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 12) {
            Image("Mark")
                .resizable()
                .frame(width: 64, height: 64)
                .accessibilityHidden(true)
            Text("Sign in to ent")
                .font(.largeTitle.bold())
            Text("Follow your Claude sessions, answer what they need and steer them from your phone.")
                .font(.body)
                .foregroundStyle(.secondary)
        }
    }

    private var hostedChoice: some View {
        VStack(alignment: .leading, spacing: 16) {
            Button(action: beginHosted) {
                HStack {
                    if model.isBusy { ProgressView().tint(Color.inkText) }
                    Text("Continue with \(SignInModel.hostedServer)")
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 4)
            }
            .buttonStyle(.ink)
            .controlSize(.large)
            .disabled(model.isBusy)
            .accessibilityIdentifier("hostedButton")
            Text("You’ll sign in on \(SignInModel.hostedServer), the hosted ent, then approve this iPhone.")
                .font(.footnote)
                .foregroundStyle(.secondary)
            Button {
                if !SignInModel.prefersOwnServer(model.serverText) { model.serverText = "" }
                model.dismissFailure()
                showOwnServer = true
                serverFocused = true
            } label: {
                HStack {
                    Text("Use your own server")
                    Spacer()
                    Image(systemName: "chevron.right")
                        .foregroundStyle(Color.primary)
                        .accessibilityHidden(true)
                }
            }
            .font(.subheadline)
            .disabled(model.isBusy)
            .accessibilityIdentifier("ownServerButton")
        }
    }

    private var serverForm: some View {
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Server")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.secondary)
                TextField("ent.example.com", text: $model.serverText)
                    .textContentType(.URL)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.go)
                    .focused($serverFocused)
                    .onSubmit(begin)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .accessibilityIdentifier("serverField")
            }
            Button(action: begin) {
                HStack {
                    if model.isBusy { ProgressView().tint(Color.inkText) }
                    Text("Continue")
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 4)
            }
            .buttonStyle(.ink)
            .controlSize(.large)
            .disabled(model.serverText.trimmingCharacters(in: .whitespaces).isEmpty || model.isBusy)
            .accessibilityIdentifier("continueButton")
            Text("You’ll sign in on your server’s page, then approve this iPhone. The app keeps its token in the Keychain.")
                .font(.footnote)
                .foregroundStyle(.secondary)
            DisclosureGroup("Use an API token instead", isExpanded: $showToken) {
                VStack(alignment: .leading, spacing: 12) {
                    SecureField("ent_…", text: $model.tokenText)
                        .textContentType(.password)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .padding(.horizontal, 14)
                        .padding(.vertical, 12)
                        .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    Button("Sign In with Token") {
                        lastServer = model.serverText
                        Task { await model.signIn(withToken: model.tokenText) }
                    }
                    .disabled(model.tokenText.isEmpty || model.serverText.isEmpty || model.isBusy)
                }
                .padding(.top, 12)
            }
            .font(.subheadline)
            Button("Use \(SignInModel.hostedServer) instead") {
                model.dismissFailure()
                showOwnServer = false
                showToken = false
                serverFocused = false
            }
            .font(.subheadline)
            .disabled(model.isBusy)
            .accessibilityIdentifier("hostedInsteadButton")
        }
    }

    private func approval(_ code: String) -> some View {
        VStack(alignment: .leading, spacing: 18) {
            Text("Approve this iPhone")
                .font(.title2.bold())
            Text("Tap the button to copy this code and open the sign-in page on \(model.signInPageHost ?? "your server"). Sign in there, paste the code and approve.")
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Text(code)
                .font(.system(.title, design: .monospaced).weight(.semibold))
                .kerning(1)
                .minimumScaleFactor(0.5)
                .lineLimit(1)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 18)
                .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .accessibilityLabel("Code \(code.map(String.init).joined(separator: " "))")
            HStack(spacing: 10) {
                ProgressView()
                Text(model.phase == .finishing ? "Signing in…" : "Waiting for approval…")
                    .foregroundStyle(.secondary)
            }
            Button {
                openPage(code)
            } label: {
                Text("Copy Code and Open Sign-In Page")
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 4)
            }
            .buttonStyle(.ink)
            .controlSize(.large)
            .disabled(model.phase == .finishing)
            .accessibilityIdentifier("openSignInPage")
            Button("Cancel", role: .cancel) {
                web.cancel()
                model.reset()
            }
            .frame(maxWidth: .infinity)
        }
    }

    private var currentURL: URL? {
        if case .approving(let code) = model.phase { return URL(string: code.verifyURL) }
        return nil
    }

    private func openPage(_ code: String) {
        UIPasteboard.general.string = code
        if let url = currentURL, !Launch.isDemo { web.start(url) }
    }

    private func beginHosted() {
        lastServer = SignInModel.hostedServer
        Task { _ = await model.beginHosted() }
    }

    private func begin() {
        serverFocused = false
        lastServer = model.serverText
        Task { _ = await model.begin() }
    }
}

@MainActor
final class WebAuthenticator: NSObject, ASWebAuthenticationPresentationContextProviding {
    private var session: ASWebAuthenticationSession?

    func start(_ url: URL) {
        cancel()
        let session = ASWebAuthenticationSession(url: url, callbackURLScheme: "ent") { _, _ in }
        session.presentationContextProvider = self
        session.prefersEphemeralWebBrowserSession = false
        self.session = session
        session.start()
    }

    func cancel() {
        session?.cancel()
        session = nil
    }

    nonisolated func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            return scenes.flatMap(\.windows).first(where: \.isKeyWindow) ?? ASPresentationAnchor()
        }
    }
}
