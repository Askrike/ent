import PhotosUI
import SwiftUI
import EntKit

struct SessionDock: View {
    let model: SessionModel
    let showsJump: Bool
    let onJump: () -> Void

    var body: some View {
        VStack(spacing: 10) {
            if showsJump {
                Button(action: onJump) {
                    Label(model.newEventsWhileAway > 0 ? "\(model.newEventsWhileAway) new" : "Latest", systemImage: "arrow.down")
                        .font(.footnote.weight(.semibold))
                        .padding(.horizontal, 12)
                        .padding(.vertical, 7)
                        .background(.regularMaterial, in: Capsule())
                        .overlay(Capsule().strokeBorder(Color(.separator), lineWidth: 0.5))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Jump to latest")
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
            VStack(spacing: 10) {
                attention
                QueueStrip(model: model)
                StatusLine(model: model)
                if let sandbox = model.sandbox, sandbox.state != .running {
                    StoppedSandboxBar(model: model, sandbox: sandbox)
                } else {
                    Composer(model: model)
                }
            }
            .padding(.horizontal, 12)
            .padding(.top, 10)
            .padding(.bottom, 8)
            .background(.bar)
            .overlay(alignment: .top) { Divider() }
        }
        .animation(.snappy(duration: 0.25), value: showsJump)
        .animation(.snappy(duration: 0.25), value: model.shownPrompt?.signature)
        .animation(.snappy(duration: 0.25), value: model.pendingQuestion?.event.id)
        .animation(.snappy(duration: 0.25), value: model.appRequest?.id)
        .task(id: model.pendingAppEvent?.id) {
            await model.loadAppRequests()
        }
        .task(id: "\(model.pendingSecretEvent?.id ?? "")/\(model.session?.secret ?? "")") {
            await model.loadSecretRequests()
        }
        .animation(.snappy(duration: 0.25), value: model.secretRequest?.id)
    }

    @ViewBuilder
    private var attention: some View {
        if let pending = model.pendingQuestion {
            QuestionCard(model: model, questions: pending.questions)
                .id(pending.event.id)
                .transition(.move(edge: .bottom).combined(with: .opacity))
        } else if let prompt = model.shownPrompt {
            PromptCard(model: model, prompt: prompt)
                .id(prompt.signature)
                .transition(.move(edge: .bottom).combined(with: .opacity))
        } else if let note = model.confirmingModelNote, model.session?.running == true {
            CardContainer(title: "Claude may ask you to confirm", systemImage: "cpu") {
                Text(note)
                    .font(.subheadline)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 8) {
                    ProgressView()
                    Text("Waiting for the question…").font(.footnote).foregroundStyle(.secondary)
                }
            }
        } else if model.pendingLoginEvent != nil || model.loginRequest != nil {
            LoginCard(model: model)
                .transition(.move(edge: .bottom).combined(with: .opacity))
        } else if let request = model.secretRequest {
            SecretCard(model: model, request: request)
                .id(request.id)
                .transition(.move(edge: .bottom).combined(with: .opacity))
        } else if let event = model.pendingSecretEvent {
            CardContainer(title: "Claude needs a secret", systemImage: "key.fill") {
                HStack(spacing: 8) {
                    ProgressView()
                    Text("Getting the card ready…").font(.footnote).foregroundStyle(.secondary)
                }
                let reason = ToolInput.string(event.input, "reason")
                if !reason.isEmpty {
                    Text(reason).font(.subheadline).fixedSize(horizontal: false, vertical: true)
                }
            }
        } else if let request = model.appRequest {
            AppRequestCard(model: model, request: request)
                .id(request.id)
                .transition(.move(edge: .bottom).combined(with: .opacity))
        } else if let event = model.pendingAppEvent {
            CardContainer(title: ToolLabel.phrase(tool: event.tool, input: event.input, running: true), systemImage: "puzzlepiece.extension.fill") {
                HStack(spacing: 8) {
                    ProgressView()
                    Text("Getting the Connect card ready…").font(.footnote).foregroundStyle(.secondary)
                }
            }
        }
    }
}

struct AppRequestCard: View {
    let model: SessionModel
    let request: AppRequest
    @Environment(\.openURL) private var openURL
    @State private var problem: String?

    var body: some View {
        CardContainer(title: request.isPayment ? "Claude needs you to pay" : "Claude wants to connect \(request.appLabel)", systemImage: request.isPayment ? "creditcard.fill" : "puzzlepiece.extension.fill") {
            let detail = request.isPayment ? request.payReason : request.reason
            if !detail.isEmpty {
                Text(detail)
                    .font(.subheadline)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !request.error.isEmpty {
                Text(request.error)
                    .font(.footnote)
                    .foregroundStyle(Color.entDanger)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let problem {
                Text(problem)
                    .font(.footnote)
                    .foregroundStyle(Color.entDanger)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let url = request.url {
                Button {
                    openURL(url)
                } label: {
                    Text(request.actionTitle).frame(maxWidth: .infinity)
                }
                .buttonStyle(.ink)
                .disabled(model.answering)
            }
            Text(request.hint(at: .now))
                .font(.footnote)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack {
                if request.isPayment {
                    Button("I’ve Paid") {
                        Task { await model.markPaid(request) }
                    }
                    .buttonStyle(.bordered)
                    .disabled(model.answering)
                }
                Spacer()
                Button(request.isPayment ? "Decline" : "Not Now", role: request.isPayment ? .destructive : nil) {
                    Task { problem = await model.decline(request) }
                }
                .disabled(model.answering)
            }
        }
    }
}

struct SecretCard: View {
    let model: SessionModel
    let request: SecretRequest
    @State private var name = ""
    @State private var value = ""
    @State private var problem: String?
    @State private var existing: Set<String> = []
    @State private var saved = 0

    var body: some View {
        CardContainer(title: "Claude needs a secret", systemImage: "key.fill") {
            if !request.reason.isEmpty {
                Text(request.reason)
                    .font(.subheadline)
                    .fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text("Name").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                TextField("NAME", text: $name)
                    .font(.system(.body, design: .monospaced))
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .padding(.horizontal, 12)
                    .padding(.vertical, 9)
                    .background(Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    .disabled(model.answering)
                if let nameProblem {
                    Text(nameProblem).font(.caption).foregroundStyle(Color.entDanger)
                } else if existing.contains(trimmedName) {
                    Text("Replaces the \(trimmedName) you already have.").font(.caption).foregroundStyle(.secondary)
                }
            }
            VStack(alignment: .leading, spacing: 4) {
                Text("Value").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                SecureField("Paste it here", text: $value)
                    .font(.system(.body, design: .monospaced))
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .textContentType(.oneTimeCode)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 9)
                    .background(Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    .disabled(model.answering)
            }
            Label("Saved encrypted in Settings → Environment and set in all your sandboxes. Claude gets the name, never the value.", systemImage: "lock.shield")
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let problem {
                Text(problem).font(.footnote).foregroundStyle(Color.entDanger)
            }
            HStack {
                Button("Not Now") {
                    Task { problem = await model.declineSecret(request) }
                }
                .disabled(model.answering)
                Spacer()
                Button {
                    let typed = value
                    Task {
                        problem = await model.saveSecret(request, name: name, value: typed)
                        if problem == nil {
                            value = ""
                            saved += 1
                        }
                    }
                } label: {
                    HStack(spacing: 6) {
                        if model.answering { ProgressView().controlSize(.small) }
                        Text("Save")
                    }
                }
                .buttonStyle(.ink)
                .disabled(model.answering || nameProblem != nil || value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .onAppear { if name.isEmpty { name = request.name } }
        .task {
            if let vars = try? await model.account.client.environment() {
                existing = Set(vars.map(\.key))
            }
        }
        .sensoryFeedback(.success, trigger: saved)
    }

    private var trimmedName: String {
        name.trimmingCharacters(in: .whitespaces)
    }

    private var nameProblem: String? {
        SecretRequest.nameProblem(name)
    }
}

struct CardContainer<Content: View>: View {
    let title: String
    let systemImage: String
    @ViewBuilder let content: Content

    var body: some View {
        ViewThatFits(in: .vertical) {
            inner
            ScrollView { inner }
                .frame(maxHeight: 380)
        }
    }

    private var inner: some View {
        VStack(alignment: .leading, spacing: 12) {
            Label(title, systemImage: systemImage)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Color.entWarning)
            content
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .accessibilityElement(children: .contain)
    }
}

struct QuestionCard: View {
    let model: SessionModel
    let questions: [Question]
    @State private var answers: [QuestionAnswer] = []
    @State private var sent = false
    @State private var sendCount = 0

    var body: some View {
        CardContainer(title: "Claude needs your input", systemImage: "questionmark.bubble.fill") {
            if sent {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(AnswerPlan.summary(questions, answers).enumerated()), id: \.offset) { _, pair in
                        Text(pair.question).font(.footnote).foregroundStyle(.secondary)
                        Text(pair.answer).font(.body.weight(.medium))
                    }
                    HStack(spacing: 8) {
                        ProgressView()
                        Text("Sending your answer…").font(.footnote).foregroundStyle(.secondary)
                    }
                }
            } else {
                ForEach(Array(questions.enumerated()), id: \.offset) { index, question in
                    questionView(index, question)
                }
                if !isLone {
                    Button {
                        submit()
                    } label: {
                        Text("Send Answers").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.ink)
                    .disabled(!ready || model.answering)
                }
            }
        }
        .onAppear {
            if answers.count != questions.count { answers = questions.map { _ in QuestionAnswer() } }
        }
        .sensoryFeedback(.success, trigger: sendCount)
    }

    private var isLone: Bool {
        questions.count == 1 && !questions[0].multiSelect
    }

    private var ready: Bool {
        answers.count == questions.count && zip(questions, answers).allSatisfy { $1.isComplete(for: $0) }
    }

    @ViewBuilder
    private func questionView(_ index: Int, _ question: Question) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if !question.header.isEmpty {
                Text(question.header.uppercased())
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.secondary)
            }
            Text(question.question)
                .font(.body.weight(.medium))
                .fixedSize(horizontal: false, vertical: true)
            if question.multiSelect {
                Text("Select all that apply").font(.caption).foregroundStyle(.secondary)
            }
            ForEach(Array(question.shownOptions.enumerated()), id: \.offset) { optionIndex, option in
                optionButton(index, question, optionIndex, option)
            }
            if !question.multiSelect {
                HStack {
                    TextField("Something else…", text: otherBinding(index), axis: .vertical)
                        .lineLimit(1...4)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .background(Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    if isLone, !(answer(index).other.trimmingCharacters(in: .whitespaces).isEmpty) {
                        Button {
                            submit()
                        } label: {
                            Image(systemName: "arrow.up.circle.fill").font(.title2)
                        }
                        .accessibilityLabel("Send answer")
                    }
                }
            }
        }
    }

    private func optionButton(_ index: Int, _ question: Question, _ optionIndex: Int, _ option: QuestionOption) -> some View {
        let selected = answer(index).selected.contains(optionIndex)
        return Button {
            choose(index, question, optionIndex)
        } label: {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: question.multiSelect ? (selected ? "checkmark.square.fill" : "square") : (selected ? "largecircle.fill.circle" : "circle"))
                    .foregroundStyle(selected ? Color.accentColor : .secondary)
                    .font(.body)
                VStack(alignment: .leading, spacing: 2) {
                    Text(option.label).font(.body).foregroundStyle(.primary)
                    if !option.description.isEmpty {
                        Text(option.description).font(.footnote).foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(selected ? Color.accentColor.opacity(0.12) : Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(model.answering)
        .accessibilityAddTraits(selected ? [.isSelected] : [])
    }

    private func answer(_ index: Int) -> QuestionAnswer {
        index < answers.count ? answers[index] : QuestionAnswer()
    }

    private func otherBinding(_ index: Int) -> Binding<String> {
        Binding {
            answer(index).other
        } set: { value in
            guard index < answers.count else { return }
            answers[index].other = value
            if !value.trimmingCharacters(in: .whitespaces).isEmpty { answers[index].selected = [] }
        }
    }

    private func choose(_ index: Int, _ question: Question, _ optionIndex: Int) {
        guard index < answers.count else { return }
        if question.multiSelect {
            if let existing = answers[index].selected.firstIndex(of: optionIndex) {
                answers[index].selected.remove(at: existing)
            } else {
                answers[index].selected.append(optionIndex)
            }
        } else {
            answers[index].selected = [optionIndex]
            answers[index].other = ""
        }
        if isLone { submit() }
    }

    private func submit() {
        guard ready, !sent else { return }
        sent = true
        sendCount += 1
        Task {
            let ok = await model.answer(questions, with: answers)
            if !ok { sent = false }
        }
    }
}

struct PromptCard: View {
    let model: SessionModel
    let prompt: SessionPrompt
    @State private var reply = ""
    @State private var chosen = 0
    @State private var typing = false
    @FocusState private var replyFocused: Bool

    var body: some View {
        let plan = model.planToApprove
        let asks = plan == nil && prompt.showsAsQuestionCard
        CardContainer(title: plan != nil ? "Approve Claude’s plan?" : asks ? "Claude needs your input" : prompt.title.isEmpty ? "Claude is waiting for you" : prompt.title, systemImage: asks ? "questionmark.bubble.fill" : "hand.raised.fill") {
            if let plan, !plan.isEmpty {
                ScrollView {
                    PageMarkdown(source: plan)
                        .font(.subheadline)
                        .textSelection(.enabled)
                        .padding(10)
                }
                .frame(maxHeight: 320)
                .background(Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            } else if !prompt.body.isEmpty {
                // The whole command, wrapped, scrolling inside the card after about eight lines, so the end of what you approve can be read.
                let command = Text(prompt.body.joined(separator: "\n"))
                    .font(.system(.footnote, design: .monospaced))
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .textSelection(.enabled)
                ViewThatFits(in: .vertical) {
                    command
                    ScrollView { command }
                }
                .frame(maxHeight: 150)
                .background(Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }
            if asks, !prompt.questionHeader.isEmpty {
                Text(prompt.questionHeader.uppercased())
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.secondary)
            }
            if plan == nil, !prompt.question.isEmpty {
                Text(prompt.question).font(.body.weight(.medium))
            }
            if let note = model.confirmingModelNote {
                Text(note)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let link = prompt.signInLink.flatMap({ URL(string: $0) }) {
                Link(destination: link) {
                    Label("Open Sign-In Page", systemImage: "safari")
                }
                .buttonStyle(.bordered)
            }
            ForEach(Array((asks ? prompt.questionChoices : prompt.options).enumerated()), id: \.offset) { index, option in
                Button {
                    if option.isTyped {
                        typing = true
                        replyFocused = true
                        return
                    }
                    chosen += 1
                    Task { await model.choose(option) }
                } label: {
                    Text(option.label)
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.vertical, 2)
                }
                .buttonStyle(PromptOptionStyle(prominent: !asks && index == 0))
                .disabled(model.answering)
                .accessibilityIdentifier("promptOption\(index)")
            }
            if prompt.input || typing || (asks && prompt.typedOption != nil) {
                HStack {
                    TextField(asks ? "Something else…" : typing ? (prompt.typedOption?.label ?? "Type your answer") : "Type your answer", text: $reply, axis: .vertical)
                        .lineLimit(1...4)
                        .focused($replyFocused)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .background(Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    Button {
                        let text = reply
                        chosen += 1
                        Task {
                            if await model.reply(toPrompt: text) {
                                reply = ""
                                typing = false
                            }
                        }
                    } label: {
                        Image(systemName: "arrow.up.circle.fill").font(.title2)
                    }
                    .disabled(reply.trimmingCharacters(in: .whitespaces).isEmpty || model.answering)
                    .accessibilityLabel("Send answer")
                }
            }
        }
        .sensoryFeedback(.impact(weight: .medium), trigger: chosen)
        .onChange(of: prompt.signature) { typing = false }
    }
}

struct PromptOptionStyle: ButtonStyle {
    let prominent: Bool
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.body.weight(prominent ? .semibold : .regular))
            .foregroundStyle(prominent ? Color.white : Color.primary)
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(prominent ? Color.accentColor : Color(.tertiarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .opacity(isEnabled ? (configuration.isPressed ? 0.7 : 1) : 0.5)
    }
}

struct LoginCard: View {
    let model: SessionModel
    @State private var showingForm = false
    @Environment(\.openURL) private var openURL

    var body: some View {
        let request = model.loginRequest
        CardContainer(title: "Sign in to \(request?.siteName ?? siteFromTool)", systemImage: "person.badge.key.fill") {
            if let request {
                if !request.reason.isEmpty {
                    Text(request.reason).font(.subheadline)
                }
                if !request.detail.isEmpty {
                    Text(request.detail).font(.footnote).foregroundStyle(.secondary)
                }
                if !request.failure.isEmpty {
                    Text(request.failure).font(.footnote).foregroundStyle(Color.entDanger)
                }
                actions(request)
            } else {
                HStack(spacing: 8) {
                    ProgressView()
                    Text("Loading the sign-in request…").font(.footnote).foregroundStyle(.secondary)
                }
            }
        }
        .task(id: model.pendingLoginEvent?.id) {
            await model.loadLoginRequests()
        }
        .sheet(isPresented: $showingForm) {
            if let request {
                LoginFormView(model: model, request: request)
            }
        }
        .onChange(of: request?.id) { _, id in
            if id == nil { showingForm = false }
        }
    }

    private var siteFromTool: String {
        let site = ToolInput.string(model.pendingLoginEvent?.input ?? "", "site")
        return site.isEmpty ? "a site" : LoginSite.name(site)
    }

    @ViewBuilder
    private func actions(_ request: SiteLoginRequest) -> some View {
        let saved = model.savedLogins(for: request)
        ForEach(saved) { login in
            Button {
                Task { await model.answer(request, .saved(login.id)) }
            } label: {
                Label("Use \(login.account)", systemImage: "key.fill").frame(maxWidth: .infinity, alignment: .leading)
            }
            .buttonStyle(PromptOptionStyle(prominent: true))
            .disabled(model.answering)
        }
        let others = model.otherSavedLogins(for: request)
        if !others.isEmpty {
            Menu {
                ForEach(others) { login in
                    Button("\(LoginSite.name(login.site)) · \(login.account)") {
                        Task { await model.answer(request, .saved(login.id)) }
                    }
                }
            } label: {
                Label("Use a Login Saved for Another Site", systemImage: "key").frame(maxWidth: .infinity, alignment: .leading)
            }
            .buttonStyle(PromptOptionStyle(prominent: false))
            .disabled(model.answering)
        }
        Button {
            showingForm = true
        } label: {
            Label("Enter \(request.formTitle)", systemImage: "person.text.rectangle").frame(maxWidth: .infinity, alignment: .leading)
        }
        .buttonStyle(PromptOptionStyle(prominent: saved.isEmpty))
        .disabled(model.answering)
        if request.state == .signingIn {
            Button {
                Task { await model.answer(request, .done) }
            } label: {
                Label("I’ve Signed In", systemImage: "checkmark.circle").frame(maxWidth: .infinity, alignment: .leading)
            }
            .buttonStyle(PromptOptionStyle(prominent: false))
            .disabled(model.answering)
        } else {
            Button {
                Task {
                    if await model.answer(request, .here) {
                        openURL(await model.account.signedInURL(model.account.desktopURL(sandboxName: request.sandboxName.isEmpty ? (model.sandbox?.name ?? "") : request.sandboxName)))
                    }
                }
            } label: {
                Label("Sign In on a Remote Desktop", systemImage: "display").frame(maxWidth: .infinity, alignment: .leading)
            }
            .buttonStyle(PromptOptionStyle(prominent: false))
            .disabled(model.answering)
        }
        Button {
            Task { await model.answer(request, .decline) }
        } label: {
            Text("Not Now").frame(maxWidth: .infinity)
        }
        .padding(.top, 2)
        .disabled(model.answering)
        Text("Logins are saved encrypted in your ent password manager. Claude never sees them.")
            .font(.caption)
            .foregroundStyle(.secondary)
    }
}

struct LoginFormView: View {
    let model: SessionModel
    let request: SiteLoginRequest
    @State private var values: [String: String] = [:]
    @State private var opened: Set<String> = []
    @State private var save = true
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let fields = request.formFields
        NavigationStack {
            Form {
                Section {
                    ForEach(fields.filter { !$0.startsCollapsed || opened.contains($0.name) }) { field in
                        fieldRow(field)
                    }
                    ForEach(fields.filter { $0.startsCollapsed && !opened.contains($0.name) }) { field in
                        Button {
                            opened.insert(field.name)
                        } label: {
                            Label("Add a \(field.label)", systemImage: "plus")
                        }
                    }
                } header: {
                    Text(request.siteName)
                } footer: {
                    Text("Claude signs in with these in the sandbox’s browser. They’re stored encrypted on your server and never shown to Claude.")
                }
                Section {
                    Toggle("Save for next time", isOn: $save)
                }
            }
            .navigationTitle("Sign In")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") {
                        let answer = SiteLoginAnswer.fields(LoginField.cleaned(fields, values), save: save)
                        Task {
                            if await model.answer(request, answer) { dismiss() }
                        }
                    }
                    .disabled(LoginField.missing(fields, values) != nil || model.answering)
                }
            }
        }
    }

    private func binding(_ field: LoginField) -> Binding<String> {
        Binding(
            get: { values[field.name] ?? "" },
            set: { values[field.name] = $0 }
        )
    }

    private func placeholder(_ field: LoginField) -> String {
        field.optional ? "\(field.label) (optional)" : field.label
    }

    @ViewBuilder
    private func fieldRow(_ field: LoginField) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            if field.isHidden {
                SecureField(placeholder(field), text: binding(field))
                    .textContentType(field.name == "password" ? .password : nil)
            } else if field.isTOTP {
                TextField(placeholder(field), text: binding(field))
                    .textInputAutocapitalization(.characters)
                    .autocorrectionDisabled()
                    .font(.system(.body, design: .monospaced))
            } else {
                TextField(placeholder(field), text: binding(field))
                    .textContentType(field.name == "username" || field.name == "email" ? .username : nil)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            if !field.helpText.isEmpty {
                Text(field.helpText)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

struct QueueStrip: View {
    let model: SessionModel

    var body: some View {
        let failed = model.outgoing.filter { if case .failed = $0.state { return true } else { return false } }
        let upNext = model.upNext
        if !failed.isEmpty || !upNext.isEmpty {
            VStack(spacing: 6) {
                ForEach(upNext) { item in
                    switch item {
                    case .remote(let message):
                        QueueRow(
                            text: message.text,
                            label: message.status == .delivering ? "Sending" : message.mode == .interrupt ? "Next" : "Up next",
                            systemImage: "clock",
                            tag: message.tag,
                            problem: message.deliveryProblem,
                            sendNowLabel: sendNowLabel,
                            onSendNow: remoteSendNow(message)
                        ) {
                            Task { await model.cancelQueued(message) }
                        }
                    case .own(let message):
                        QueueRow(
                            text: message.text,
                            label: message.state == .sending ? "Sending" : message.mode == .interrupt ? "Next" : "Up next",
                            systemImage: "clock",
                            sendNowLabel: sendNowLabel,
                            onSendNow: ownSendNow(message)
                        ) {
                            model.discard(message.id)
                        }
                    }
                }
                ForEach(failed) { message in
                    QueueRow(
                        text: message.text,
                        label: "Not sent",
                        systemImage: "exclamationmark.circle",
                        tint: Color.entDanger,
                        note: failureReason(message),
                        retry: { model.retry(message.id) },
                        edit: { model.edit(message.id) }
                    ) {
                        model.discard(message.id)
                    }
                }
            }
        }
    }

    private var sendNowLabel: String {
        model.prompt?.asksQuestion == true ? "Send Instead of Answering" : "Send Now"
    }

    private func remoteSendNow(_ message: Message) -> (() -> Void)? {
        guard message.status == .pending, message.mode == .queue, model.session?.running == true, !model.askingBeforeStart else { return nil }
        return { Task { await model.sendNow(message) } }
    }

    private func ownSendNow(_ message: OutgoingMessage) -> (() -> Void)? {
        guard message.state == .queued, message.mode == .queue, message.messageId != nil, model.session?.running == true, !model.askingBeforeStart else { return nil }
        return { Task { await model.sendOutgoingNow(message.id) } }
    }

    private func failureReason(_ message: OutgoingMessage) -> String? {
        if case .failed(let reason) = message.state, !reason.isEmpty { return reason }
        return nil
    }
}

struct QueueRow: View {
    let text: String
    let label: String
    let systemImage: String
    var tint: Color = .secondary
    var tag: String?
    var note: String?
    var problem: DeliveryProblem?
    var sendNowLabel = "Send Now"
    var onSendNow: (() -> Void)?
    var retry: (() -> Void)?
    var edit: (() -> Void)?
    let onCancel: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: systemImage)
                .font(.footnote)
                .foregroundStyle(tint)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(label)
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(tint)
                    Text(text)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    if let tag {
                        Text(tag)
                            .font(.caption2.weight(.medium))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color(.tertiarySystemFill), in: Capsule())
                            .lineLimit(1)
                            .fixedSize()
                    }
                }
                if let note {
                    Text(note)
                        .font(.caption2)
                        .foregroundStyle(tint)
                        .lineLimit(1)
                }
                if let problem {
                    Text(problem.text)
                        .font(.caption2)
                        .foregroundStyle(Color.entWarning)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .accessibilityElement(children: .combine)
            if let problem, let url = problem.url, let label = problem.linkLabel {
                Link(label, destination: url)
                    .font(.footnote.weight(.semibold))
                    .buttonStyle(.borderless)
            }
            Spacer(minLength: 4)
            if let onSendNow {
                Button(sendNowLabel, action: onSendNow)
                    .font(.footnote.weight(.semibold))
                    .buttonStyle(.borderless)
                    .accessibilityHint("Interrupts Claude and sends this message now")
            }
            if let retry {
                Button("Retry", action: retry)
                    .font(.footnote.weight(.semibold))
                    .buttonStyle(.borderless)
            }
            if let edit {
                Button("Edit", action: edit)
                    .font(.footnote.weight(.semibold))
                    .buttonStyle(.borderless)
            }
            Button(action: onCancel) {
                Image(systemName: "xmark.circle.fill")
                    .foregroundStyle(.tertiary)
                    .frame(width: 28, height: 28)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Cancel message")
        }
        .padding(.leading, 12)
        .padding(.trailing, 4)
        .padding(.vertical, 4)
        .frame(minHeight: 36)
        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .accessibilityElement(children: .contain)
    }
}

struct StatusLine: View {
    let model: SessionModel

    var body: some View {
        switch model.feed {
        case .retrying(let reason):
            line(systemImage: "wifi.exclamationmark", text: "Reconnecting… \(reason)", tint: Color.entWarning)
        case .unavailable(let reason):
            HStack {
                line(systemImage: "exclamationmark.triangle", text: reason, tint: Color.entDanger)
                Button("Retry") { model.reconnect() }.font(.footnote.weight(.semibold))
            }
        case .connecting where model.items.isEmpty:
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text("Loading transcript…").font(.footnote).foregroundStyle(.secondary)
                Spacer()
            }
        default:
            if model.turnShown, model.pendingQuestion == nil {
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text(model.currentActivity?.phrase ?? "Working…")
                            .font(.footnote)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        if let since = model.workingSince {
                            Text(RelativeTime.elapsed(since: since, now: context.date))
                                .font(.footnote.monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }
                    .foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
            } else if model.showsUnfinishedNotice {
                line(systemImage: "pause.circle", text: "Claude stopped before finishing. Send a message to pick it up again.", tint: .secondary)
            }
        }
    }

    private func line(systemImage: String, text: String, tint: Color) -> some View {
        HStack(spacing: 6) {
            Image(systemName: systemImage)
            Text(text).lineLimit(2)
            Spacer(minLength: 0)
        }
        .font(.footnote)
        .foregroundStyle(tint)
    }
}

struct StoppedSandboxBar: View {
    let model: SessionModel
    let sandbox: Sandbox
    @State private var failure: ShownError?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Image(systemName: sandbox.state == .error ? "exclamationmark.triangle" : "moon.zzz")
                Text(sentence)
                    .font(.subheadline)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer()
                if sandbox.state == .stopped || sandbox.state == .error {
                    Button("Start") {
                        failure = nil
                        Task {
                            do {
                                try await model.account.start(sandbox)
                            } catch {
                                failure = ShownError(error)
                            }
                        }
                    }
                    .buttonStyle(.ink)
                    .disabled(model.account.busySandboxes.contains(sandbox.id))
                } else if sandbox.state.isTransitioning {
                    ProgressView()
                }
            }
            if let failure {
                FailureText(failure: failure)
                    .font(.caption)
            }
        }
        .padding(.vertical, 4)
    }

    private var sentence: String {
        switch sandbox.state {
        case .stopped: sandbox.stopNote.map { "\(sandbox.name): \($0)" } ?? "\(sandbox.name) is stopped. Start it to message Claude."
        case .error: "\(sandbox.name) hit a problem. Try starting it again."
        case .unknown: "Checking \(sandbox.name)…"
        default: "\(sandbox.name) is \(sandbox.state.label.lowercased())…"
        }
    }
}

struct Composer: View {
    let model: SessionModel
    @State private var draft = ""
    @State private var sent = 0
    @State private var dictation = Dictation()
    @State private var picked: [PhotosPickerItem] = []
    @FocusState private var focused: Bool
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if !model.attachments.items.isEmpty {
                AttachmentChips(tray: model.attachments)
            }
            HStack(alignment: .bottom, spacing: 8) {
                HStack(alignment: .bottom, spacing: 4) {
                    TextField(model.working ? "Queue a message for Claude" : "Message Claude", text: $draft, axis: .vertical)
                        .lineLimit(1...6)
                        .focused($focused)
                        .padding(.vertical, 9)
                        .accessibilityIdentifier("composer")
                    PhotosPicker(selection: $picked, maxSelectionCount: AttachmentTray.limit, matching: .images) {
                        Image(systemName: "photo")
                            .font(.system(size: 17))
                            .foregroundStyle(.secondary)
                            .frame(width: 30, height: 30)
                    }
                    .disabled(model.attachments.isFull)
                    .accessibilityLabel("Attach Photos")
                    .padding(.bottom, 5)
                    DictationButton(dictation: dictation, text: $draft)
                        .padding(.bottom, 5)
                }
                .padding(.leading, 14)
                .padding(.trailing, 6)
                .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 20, style: .continuous))
                if !canSend && model.turnShown {
                    Button {
                        Task { await model.interrupt() }
                    } label: {
                        Image(systemName: "stop.circle.fill")
                            .font(.system(size: 32))
                            .symbolRenderingMode(.hierarchical)
                    }
                    .accessibilityLabel("Interrupt Claude")
                    .accessibilityIdentifier("interrupt")
                } else if model.askingBeforeStart {
                    Button {
                        send(.queue)
                    } label: {
                        Image(systemName: "arrow.up.circle.fill")
                            .font(.system(size: 32))
                    }
                    .disabled(!canSend || model.attachments.isUploading)
                    .accessibilityLabel("Send")
                    .accessibilityIdentifier("send")
                } else {
                    Menu {
                        Button("Send Now, Interrupting Claude", systemImage: "bolt") { send(.interrupt) }
                    } label: {
                        Image(systemName: "arrow.up.circle.fill")
                            .font(.system(size: 32))
                    } primaryAction: {
                        send(.queue)
                    }
                    .disabled(!canSend || model.attachments.isUploading)
                    .accessibilityLabel("Send")
                    .accessibilityIdentifier("send")
                }
            }
        }
        .sensoryFeedback(.impact(weight: .light), trigger: sent)
        .onAppear { draft = Drafts.load(model.key) }
        .onDisappear { Drafts.save(draft, for: model.key) }
        .onChange(of: scenePhase) { _, phase in
            if phase != .active { Drafts.save(draft, for: model.key) }
        }
        .onChange(of: picked) { _, items in
            guard !items.isEmpty else { return }
            picked = []
            Task { await attach(items) }
        }
        .onChange(of: model.recalled) { _, recalled in
            guard let recalled else { return }
            draft = recalled.appended(to: draft)
            focused = true
        }
    }

    private var canSend: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !model.attachments.paths.isEmpty
    }

    private func attach(_ items: [PhotosPickerItem]) async {
        for (index, item) in items.enumerated() {
            guard let data = try? await item.loadTransferable(type: Data.self) else { continue }
            let jpeg = UIImage(data: data)?.jpegData(compressionQuality: 0.85) ?? data
            await model.attachments.add(name: AttachmentTray.photoName(index: index), data: jpeg, contentType: "image/jpeg")
        }
    }

    private func send(_ mode: MessageMode) {
        guard canSend, !model.attachments.isUploading else { return }
        let text = model.attachments.message(draft)
        dictation.cancel()
        model.send(text, mode: mode)
        model.attachments.clear()
        draft = ""
        Drafts.save("", for: model.key)
        sent += 1
    }
}

struct AttachmentChips: View {
    let tray: AttachmentTray

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(tray.items) { item in
                        chip(item)
                    }
                }
            }
            if let problem = problem {
                Text(problem)
                    .font(.caption)
                    .foregroundStyle(Color.entDanger)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var problem: String? {
        for item in tray.items {
            if case .failed(let message) = item.state { return "\(item.name): \(message)" }
        }
        return nil
    }

    private func chip(_ item: AttachmentTray.Item) -> some View {
        HStack(spacing: 5) {
            switch item.state {
            case .uploading:
                ProgressView().controlSize(.mini)
            case .ready:
                Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.entSuccess)
            case .failed:
                Image(systemName: "exclamationmark.circle.fill").foregroundStyle(Color.entDanger)
            }
            Text(item.name)
                .font(.caption)
                .lineLimit(1)
                .truncationMode(.middle)
            if case .failed = item.state {
                Button("Retry") { Task { await tray.retry(item.id) } }
                    .font(.caption.weight(.semibold))
            }
            Button {
                tray.remove(item.id)
            } label: {
                Image(systemName: "xmark")
                    .font(.caption2.weight(.bold))
                    .frame(width: 22, height: 22)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Remove \(item.name)")
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .background(Color(.secondarySystemBackground), in: Capsule())
    }
}

enum Drafts {
    private static func key(_ session: SessionKey) -> String {
        "draft.\(session.sandboxId).\(session.sessionId)"
    }

    static func load(_ session: SessionKey) -> String {
        UserDefaults.standard.string(forKey: key(session)) ?? ""
    }

    static func save(_ text: String, for session: SessionKey) {
        if text.isEmpty {
            UserDefaults.standard.removeObject(forKey: key(session))
        } else {
            UserDefaults.standard.set(text, forKey: key(session))
        }
    }
}
