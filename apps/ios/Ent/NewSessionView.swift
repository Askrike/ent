import SwiftUI
import EntKit

struct NewSessionView: View {
    @State private var model: NewSessionModel
    let onStarted: (ClaudeSession) -> Void
    @Environment(\.dismiss) private var dismiss
    @FocusState private var promptFocused: Bool
    @State private var started = 0
    @State private var dictation = Dictation()

    init(model: NewSessionModel, onStarted: @escaping (ClaudeSession) -> Void) {
        _model = State(initialValue: model)
        self.onStarted = onStarted
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack(alignment: .bottom, spacing: 8) {
                        TextField("What should Claude do?", text: $model.prompt, axis: .vertical)
                            .lineLimit(4...12)
                            .focused($promptFocused)
                            .accessibilityIdentifier("newSessionPrompt")
                        DictationButton(dictation: dictation, text: $model.prompt)
                    }
                }
                if let failure = model.failure {
                    Section {
                        FailureText(failure: failure)
                    }
                }
                Section("Sandbox") {
                    Picker("Sandbox", selection: sandboxSelection) {
                        ForEach(model.choices) { sandbox in
                            HStack {
                                Text(sandbox.name)
                                if sandbox.state != .running {
                                    Text(sandbox.state.label).foregroundStyle(.secondary)
                                }
                            }
                            .tag(Optional(sandbox.id))
                        }
                    }
                    if let sandbox = model.sandbox, sandbox.state != .running {
                        Button {
                            Task { await model.startSandbox() }
                        } label: {
                            HStack {
                                Text(model.startingSandbox || sandbox.state.isTransitioning ? "Starting \(sandbox.name)…" : "Start \(sandbox.name)")
                                Spacer()
                                if model.startingSandbox || sandbox.state.isTransitioning { ProgressView() }
                            }
                        }
                        .disabled(model.startingSandbox || sandbox.state.isTransitioning)
                    }
                }
                Section("Folder") {
                    Picker("Folder", selection: $model.folder) {
                        Text("Home").tag("")
                        ForEach(model.folders, id: \.self) { folder in
                            Text(model.folderLabel(folder)).tag(folder)
                        }
                    }
                    .disabled(model.loadingFolders)
                }
                Section {
                    Picker("Model", selection: $model.model) {
                        ForEach(model.modelChoices) { choice in
                            Text(choice.label).tag(choice.value)
                        }
                    }
                    Picker("Subagents", selection: $model.subagentModel) {
                        ForEach(model.subagentChoices) { choice in
                            Text(choice.label).tag(choice.value)
                        }
                    }
                } header: {
                    Text("Model")
                } footer: {
                    Text("Subagents are helpers Claude launches for parts of the task. They use this model unless Claude asks for another.")
                }
            }
            .navigationTitle("New Session")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if model.starting {
                        ProgressView()
                    } else {
                        Button("Start") {
                            dictation.cancel()
                            Task {
                                if let session = await model.start() {
                                    started += 1
                                    onStarted(session)
                                }
                            }
                        }
                        .disabled(!model.canStart)
                        .accessibilityIdentifier("startSession")
                    }
                }
            }
            .onAppear {
                promptFocused = true
                model.loadFolders()
            }
            .task { await model.loadDefaults() }
            .onChange(of: model.failure) { _, failure in
                if failure != nil { promptFocused = false }
            }
            .interactiveDismissDisabled(model.starting)
            .sensoryFeedback(.success, trigger: started)
        }
        .opensPageLinksInApp(model.account)
        .presentationDetents([.large])
    }

    private var sandboxSelection: Binding<String?> {
        Binding {
            model.sandboxId
        } set: { id in
            if let id { model.selectSandbox(id) }
        }
    }
}
