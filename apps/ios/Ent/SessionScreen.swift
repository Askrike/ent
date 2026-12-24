import SwiftUI
import EntKit

struct SessionScreen: View {
    let account: Account
    @State private var model: SessionModel
    @State private var inspected: ToolCall?
    @State private var viewedImage: ViewedImage?
    @State private var stuck = true
    @State private var jumpRequest = 0
    @State private var confirmArchive = false
    @State private var confirmDelete = false
    @State private var sharedLink: SharedLink?
    @State private var deleteError: String?
    @Environment(\.dismiss) private var dismiss
    @State private var resumeWhenActive = false
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @Environment(Router.self) private var router

    init(account: Account, key: SessionKey) {
        self.account = account
        _model = State(initialValue: SessionModel(key: key, account: account))
    }

    var body: some View {
        TranscriptView(
            model: model,
            jumpRequest: jumpRequest,
            onStuckChange: { stuck = $0 },
            onInspect: { inspected = $0 },
            onImage: { viewedImage = ViewedImage(key: model.key, image: $0) },
            onOpenURL: open
        )
        .safeAreaInset(edge: .bottom, spacing: 0) {
            SessionDock(model: model, showsJump: !stuck, onJump: { jumpRequest += 1 })
        }
        .background(Color(.systemBackground))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                SessionTitle(session: model.session, feed: model.feed)
            }
            ToolbarItem(placement: .topBarTrailing) {
                menu
            }
        }
        .toolbarBackground(.visible, for: .navigationBar)
        .onAppear {
            model.isVisible = true
            model.start()
        }
        .onDisappear {
            model.isVisible = false
            model.stop()
        }
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .active:
                guard resumeWhenActive else { return }
                resumeWhenActive = false
                model.isVisible = true
                model.reconnect()
            case .background:
                guard model.isVisible else { return }
                resumeWhenActive = true
                model.isVisible = false
                model.stop()
            default:
                break
            }
        }
        .onChange(of: model.session) { _, _ in model.sessionDidChange() }
        .onChange(of: account.messages) { _, _ in model.messagesDidChange() }
        .onChange(of: account.networkReturns) { _, _ in model.networkReturned() }
        .sheet(item: $inspected) { call in
            ToolDetailView(call: call)
        }
        .sheet(item: $viewedImage) { image in
            ImageViewer(account: account, image: image)
        }
        .confirmationDialog("Archive this session?", isPresented: $confirmArchive, titleVisibility: .visible) {
            Button("Archive", role: .destructive) {
                guard let session = model.session else { return }
                let neverStarted = session.starting && session.lastPrompt.isEmpty && session.lastMessage.isEmpty && model.log.isEmpty
                Task {
                    do {
                        try await account.archive(session)
                        if neverStarted { dismiss() }
                    } catch {
                        deleteError = "Couldn’t archive it. " + Account.describe(error)
                    }
                }
            }
        } message: {
            Text("Claude stops working in it. You can restore it from the archive.")
        }
        .confirmationDialog("Delete this session?", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete Session", role: .destructive) {
                guard let session = model.session else { return }
                Task {
                    do {
                        try await account.delete(session)
                        dismiss()
                    } catch {
                        deleteError = "Couldn’t delete it. " + Account.describe(error)
                    }
                }
            }
        } message: {
            Text("Its transcript is removed from the sandbox for good.")
        }
        .sheet(item: $sharedLink) { link in
            ShareSheet(items: [link.url])
                .presentationDetents([.medium, .large])
        }
        .alert("Something Went Wrong", isPresented: Binding(get: { deleteError != nil }, set: { if !$0 { deleteError = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(deleteError ?? "")
        }
        .failureAlert("Something Went Wrong", failure: Binding(get: { model.lastFailure }, set: { if $0 == nil { model.clearError() } }))
    }

    private var menu: some View {
        Menu {
            if let session = model.session {
                let children = Inbox.children(of: session, in: account.sessions)
                if !children.isEmpty {
                    Section("Sub-sessions") {
                        ForEach(children) { child in
                            Button(child.displayTitle) { router.show(child.key) }
                        }
                    }
                }
                if !session.archived, session.running || model.working {
                    Picker(selection: Binding(get: { model.shownModel }, set: { value in Task { await model.setModel(value) } })) {
                        ForEach(ModelChoice.switchChoices(current: session.model)) { choice in
                            Text(choice.label).tag(choice.value)
                        }
                    } label: {
                        Label("Model", systemImage: "cpu")
                    }
                    .pickerStyle(.menu)
                }
                if !session.subagentModel.isEmpty {
                    Text(ModelChoice.subagentLabel(session.subagentModel))
                }
                Menu {
                    Button("Anyone with the Link", systemImage: "globe") { share(publicLink: true) }
                    Button("Signed-In Members", systemImage: "person.2") { share(publicLink: false) }
                    Button("Stop Sharing", systemImage: "xmark.circle", role: .destructive) {
                        Task { await model.stopSharing() }
                    }
                } label: {
                    Label("Share Read-Only", systemImage: "eye")
                }
                ShareLink(item: account.sessionURL(session)) {
                    Label("Send Link", systemImage: "square.and.arrow.up")
                }
                SignedInLink(account: account, url: account.sessionURL(session)) {
                    Label("Open in Browser", systemImage: "safari")
                }
                if model.turnShown {
                    Button("Interrupt Claude", systemImage: "stop.circle") {
                        Task { await model.interrupt() }
                    }
                }
                if session.archived {
                    Button("Restore", systemImage: "tray.and.arrow.up") {
                        Task {
                            do {
                                try await account.restore(session)
                            } catch {
                                deleteError = "Couldn’t restore it. " + Account.describe(error)
                            }
                        }
                    }
                } else {
                    Button("Archive", systemImage: "archivebox") { confirmArchive = true }
                }
                Button("Delete", systemImage: "trash", role: .destructive) { confirmDelete = true }
            }
            Button("Reconnect", systemImage: "arrow.clockwise") { model.reconnect() }
        } label: {
            Label("More", systemImage: "ellipsis.circle")
        }
        .accessibilityIdentifier("sessionMenu")
    }

    private func share(publicLink: Bool) {
        Task {
            if let url = await model.shareURL(publicLink: publicLink) {
                sharedLink = SharedLink(url: url)
            }
        }
    }

    private func open(_ url: URL) {
        if SessionLink.parse(url) != nil, url.host == account.client.baseURL.host || url.scheme == "ent" {
            router.open(url)
            return
        }
        openURL(url)
    }
}

struct ViewedImage: Identifiable {
    let key: SessionKey
    let image: SessionImage
    var id: String { image.ref }
}

struct SessionTitle: View {
    let session: ClaudeSession?
    let feed: FeedState

    var body: some View {
        VStack(spacing: 1) {
            Text(session?.displayTitle ?? "Session")
                .font(.headline)
                .lineLimit(1)
            HStack(spacing: 4) {
                Circle()
                    .fill(dotColor)
                    .frame(width: 6, height: 6)
                Text(subtitle)
                    .lineLimit(1)
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
        .accessibilityElement(children: .combine)
    }

    private var subtitle: String {
        let sandbox = session?.sandboxName ?? ""
        switch feed {
        case .connecting: return sandbox.isEmpty ? "Connecting…" : "\(sandbox) · Connecting…"
        case .retrying: return "Reconnecting…"
        case .unavailable: return "\(sandbox) · Offline"
        case .live:
            guard let session else { return sandbox }
            return "\(sandbox) · \(session.activity.label)"
        }
    }

    private var dotColor: Color {
        switch feed {
        case .live:
            switch session?.activity {
            case .needsYou: return Color.entWarning
            case .working, .starting: return .accentColor
            default: return Color.entSuccess
            }
        case .connecting, .retrying: return Color.entWarning
        case .unavailable: return Color.entDanger
        }
    }
}

struct ToolDetailView: View {
    let call: ToolCall
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    section("Input", ToolInput.pretty(call.input))
                    if call.declined {
                        Label("Not run: you stopped Claude or declined this step.", systemImage: "minus.circle")
                            .foregroundStyle(.secondary)
                    } else if let persisted = call.persisted {
                        section("Result", persisted.preview + "\n…")
                        Text(persisted.note)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    } else if let result = call.result {
                        section(call.status == .error ? "Error" : "Result", result + (call.resultTruncated ? "\n…" : ""))
                    } else {
                        Label(call.status == .running ? "Still running" : "No result", systemImage: call.status == .running ? "hourglass" : "minus.circle")
                            .foregroundStyle(.secondary)
                    }
                }
                .padding()
            }
            .navigationTitle(call.phrase)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private func section(_ title: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(title).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                Spacer()
                Button {
                    UIPasteboard.general.string = text
                } label: {
                    Label("Copy", systemImage: "doc.on.doc").labelStyle(.iconOnly)
                }
                .accessibilityLabel("Copy \(title)")
            }
            Text(text.isEmpty ? "—" : text)
                .font(.system(.footnote, design: .monospaced))
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        }
    }
}

struct ImageViewer: View {
    let account: Account
    let image: ViewedImage
    @State private var loaded: UIImage?
    @State private var failed = false
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Group {
                if let loaded {
                    ScrollView([.horizontal, .vertical]) {
                        Image(uiImage: loaded)
                            .resizable()
                            .scaledToFit()
                            .containerRelativeFrame([.horizontal])
                    }
                } else if failed {
                    ContentUnavailableView("Can’t Load Image", systemImage: "photo.badge.exclamationmark")
                } else {
                    ProgressView()
                }
            }
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        .task {
            do {
                let data = try await account.client.image(image.key, ref: image.image.ref)
                loaded = UIImage(data: data)
                failed = loaded == nil
            } catch {
                failed = true
            }
        }
    }
}

struct SharedLink: Identifiable {
    let url: URL
    var id: String { url.absoluteString }
}

struct ShareSheet: UIViewControllerRepresentable {
    let items: [Any]

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: items, applicationActivities: nil)
    }

    func updateUIViewController(_ controller: UIActivityViewController, context: Context) {}
}
