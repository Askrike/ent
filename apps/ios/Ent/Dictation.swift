import SwiftUI
import AVFoundation
import Speech

@MainActor
@Observable
final class Dictation {
    enum Phase: Equatable {
        case idle
        case preparing
        case listening
    }

    enum Problem: Equatable {
        case microphoneDenied
        case unsupportedLanguage
        case failed(String)

        var title: String {
            switch self {
            case .microphoneDenied: "Microphone access is off"
            case .unsupportedLanguage: "Dictation isn’t available"
            case .failed: "Dictation stopped"
            }
        }

        var message: String {
            switch self {
            case .microphoneDenied: "Allow ent to use the microphone in Settings to dictate messages."
            case .unsupportedLanguage: "This iPhone can’t transcribe your language on the device."
            case .failed(let reason): reason
            }
        }
    }

    private(set) var phase: Phase = .idle
    var problem: Problem?

    private var engine: AVAudioEngine?
    private var analyzer: SpeechAnalyzer?
    private var input: AsyncStream<AnalyzerInput>.Continuation?
    private var resultsTask: Task<Void, Never>?
    private var base = ""
    private var finalized = ""
    private var volatile = ""
    private var apply: ((String) -> Void)?

    var isActive: Bool { phase != .idle }

    func toggle(text: String, apply: @escaping (String) -> Void) {
        if isActive {
            Task { await stop() }
        } else {
            Task { await start(text: text, apply: apply) }
        }
    }

    func start(text: String, apply: @escaping (String) -> Void) async {
        guard phase == .idle else { return }
        phase = .preparing
        problem = nil
        base = text
        finalized = ""
        volatile = ""
        self.apply = apply
        do {
            guard await AVAudioApplication.requestRecordPermission() else {
                throw Problem.microphoneDenied
            }
            guard let locale = await SpeechTranscriber.supportedLocale(equivalentTo: Locale.current) else {
                throw Problem.unsupportedLanguage
            }
            let transcriber = SpeechTranscriber(
                locale: locale,
                transcriptionOptions: [],
                reportingOptions: [.volatileResults],
                attributeOptions: []
            )
            if let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
                try await request.downloadAndInstall()
            }
            guard phase == .preparing else {
                await teardown()
                return
            }
            let analyzer = SpeechAnalyzer(modules: [transcriber])
            guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) else {
                throw Problem.unsupportedLanguage
            }
            let (stream, continuation) = AsyncStream<AnalyzerInput>.makeStream()
            self.analyzer = analyzer
            self.input = continuation
            resultsTask = Task { [weak self] in
                do {
                    for try await result in transcriber.results {
                        self?.receive(String(result.text.characters), isFinal: result.isFinal)
                    }
                } catch {
                    self?.fail(error)
                }
            }
            try await analyzer.start(inputSequence: stream)
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.record, mode: .measurement, options: .duckOthers)
            try session.setActive(true, options: .notifyOthersOnDeactivation)
            let engine = AVAudioEngine()
            self.engine = engine
            Self.feed(engine.inputNode, into: continuation, as: format)
            engine.prepare()
            try engine.start()
            guard phase == .preparing else {
                await teardown()
                return
            }
            phase = .listening
        } catch let problem as Problem {
            await teardown()
            self.problem = problem
        } catch {
            await teardown()
            self.problem = .failed(error.localizedDescription)
        }
    }

    func stop() async {
        guard phase != .idle else { return }
        if phase == .preparing {
            phase = .idle
            return
        }
        engine?.inputNode.removeTap(onBus: 0)
        engine?.stop()
        input?.finish()
        try? await analyzer?.finalizeAndFinishThroughEndOfInput()
        await resultsTask?.value
        await teardown()
    }

    func cancel() {
        guard phase != .idle else { return }
        apply = nil
        if phase == .preparing {
            phase = .idle
            return
        }
        Task { await teardown() }
    }

    private func teardown() async {
        engine?.inputNode.removeTap(onBus: 0)
        engine?.stop()
        input?.finish()
        await analyzer?.cancelAndFinishNow()
        resultsTask?.cancel()
        engine = nil
        analyzer = nil
        input = nil
        resultsTask = nil
        apply = nil
        phase = .idle
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func receive(_ text: String, isFinal: Bool) {
        if isFinal {
            finalized += text
            volatile = ""
        } else {
            volatile = text
        }
        apply?(Self.join(base, finalized + volatile))
    }

    private func fail(_ error: Error) {
        guard phase != .idle, !(error is CancellationError) else { return }
        problem = .failed(error.localizedDescription)
        Task { await teardown() }
    }

    private static func join(_ base: String, _ spoken: String) -> String {
        let spoken = spoken.trimmingCharacters(in: .whitespaces)
        guard !spoken.isEmpty else { return base }
        guard let last = base.last, !last.isWhitespace else { return base + spoken }
        return base + " " + spoken
    }

    nonisolated private static func feed(_ node: AVAudioInputNode, into input: AsyncStream<AnalyzerInput>.Continuation, as format: AVAudioFormat) {
        let converter = BufferConverter(to: format)
        node.installTap(onBus: 0, bufferSize: 4096, format: node.outputFormat(forBus: 0)) { buffer, _ in
            if let converted = converter.convert(buffer) {
                input.yield(AnalyzerInput(buffer: converted))
            }
        }
    }
}

extension Dictation.Problem: Error {}

private final class BufferConverter: @unchecked Sendable {
    private let format: AVAudioFormat
    private var converter: AVAudioConverter?

    init(to format: AVAudioFormat) {
        self.format = format
    }

    func convert(_ buffer: AVAudioPCMBuffer) -> AVAudioPCMBuffer? {
        if buffer.format == format { return buffer }
        if converter == nil || converter?.inputFormat != buffer.format {
            converter = AVAudioConverter(from: buffer.format, to: format)
            converter?.primeMethod = .none
        }
        guard let converter else { return nil }
        let ratio = format.sampleRate / buffer.format.sampleRate
        let capacity = AVAudioFrameCount((Double(buffer.frameLength) * ratio).rounded(.up))
        guard let output = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: capacity) else { return nil }
        var consumed = false
        var error: NSError?
        let status = converter.convert(to: output, error: &error) { _, inputStatus in
            if consumed {
                inputStatus.pointee = .noDataNow
                return nil
            }
            consumed = true
            inputStatus.pointee = .haveData
            return buffer
        }
        return status == .error ? nil : output
    }
}

struct DictationButton: View {
    let dictation: Dictation
    @Binding var text: String
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        Button {
            dictation.toggle(text: text) { text = $0 }
        } label: {
            Group {
                switch dictation.phase {
                case .idle:
                    Image(systemName: "mic")
                        .foregroundStyle(.secondary)
                case .preparing:
                    ProgressView()
                        .controlSize(.small)
                case .listening:
                    Image(systemName: "mic.fill")
                        .foregroundStyle(.red)
                        .symbolEffect(.pulse, options: .repeating)
                }
            }
            .frame(width: 28, height: 28)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(dictation.isActive ? "Stop Dictation" : "Dictate")
        .accessibilityIdentifier("dictate")
        .sensoryFeedback(.start, trigger: dictation.phase == .listening) { _, listening in listening }
        .onChange(of: scenePhase) { _, phase in
            if phase != .active { Task { await dictation.stop() } }
        }
        .onDisappear { dictation.cancel() }
        .alert(
            dictation.problem?.title ?? "",
            isPresented: Binding(get: { dictation.problem != nil }, set: { if !$0 { dictation.problem = nil } })
        ) {
            if dictation.problem == .microphoneDenied {
                Button("Open Settings") {
                    if let url = URL(string: UIApplication.openSettingsURLString) { openURL(url) }
                }
                Button("Cancel", role: .cancel) {}
            } else {
                Button("OK", role: .cancel) {}
            }
        } message: {
            Text(dictation.problem?.message ?? "")
        }
    }
}
