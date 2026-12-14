import Foundation

public enum InputStep: Sendable, Equatable {
    case keys([String])
    case text(String)
}

public struct QuestionOption: Sendable, Equatable, Hashable {
    public var label: String
    public var description: String

    public init(label: String, description: String = "") {
        self.label = label
        self.description = description
    }
}

public struct Question: Sendable, Equatable, Hashable {
    public var question: String
    public var header: String
    public var multiSelect: Bool
    public var options: [QuestionOption]

    public init(question: String, header: String = "", multiSelect: Bool = false, options: [QuestionOption]) {
        self.question = question
        self.header = header
        self.multiSelect = multiSelect
        self.options = options
    }

    public static let maxOptions = 9

    public var shownOptions: [QuestionOption] {
        Array(options.prefix(Question.maxOptions))
    }

    public static func parse(_ input: String) -> [Question]? {
        guard let record = ToolInput.object(input), let raw = record["questions"] as? [Any] else { return nil }
        var questions: [Question] = []
        for entry in raw {
            guard let item = entry as? [String: Any], let text = item["question"] as? String else { continue }
            let options = (item["options"] as? [Any] ?? []).compactMap { option -> QuestionOption? in
                guard let parsed = option as? [String: Any], let label = parsed["label"] as? String else { return nil }
                return QuestionOption(label: label, description: parsed["description"] as? String ?? "")
            }
            questions.append(Question(question: text, header: item["header"] as? String ?? "", multiSelect: item["multiSelect"] as? Bool ?? false, options: options))
        }
        return questions.isEmpty ? nil : questions
    }
}

public struct QuestionAnswer: Sendable, Equatable {
    public var selected: [Int]
    public var other: String

    public init(selected: [Int] = [], other: String = "") {
        self.selected = selected
        self.other = other
    }

    public func isComplete(for question: Question) -> Bool {
        if question.multiSelect { return !selected.isEmpty }
        return !selected.isEmpty || !other.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

public enum AnswerPlan {
    public static func steps(_ questions: [Question], _ answers: [QuestionAnswer]) -> [InputStep] {
        var steps: [InputStep] = []
        func push(_ keys: [String]) {
            if case .keys(let existing) = steps.last {
                steps[steps.count - 1] = .keys(existing + keys)
            } else {
                steps.append(.keys(keys))
            }
        }
        for (index, question) in questions.enumerated() {
            let answer = index < answers.count ? answers[index] : QuestionAnswer()
            let other = answer.other.trimmingCharacters(in: .whitespacesAndNewlines)
            if question.multiSelect {
                push(answer.selected.sorted().map { String($0 + 1) })
                push(["Right"])
            } else if !other.isEmpty {
                push([String(question.options.count + 1)])
                steps.append(.text(other))
            } else {
                push([String((answer.selected.first ?? 0) + 1)])
            }
        }
        if questions.count > 1 || questions.contains(where: \.multiSelect) { push(["1"]) }
        return steps
    }

    public static func summary(_ questions: [Question], _ answers: [QuestionAnswer]) -> [(question: String, answer: String)] {
        questions.enumerated().map { index, question in
            let answer = index < answers.count ? answers[index] : QuestionAnswer()
            let other = answer.other.trimmingCharacters(in: .whitespacesAndNewlines)
            let chosen = answer.selected.sorted().compactMap { $0 < question.options.count ? question.options[$0].label : nil }
            return (question.question, !question.multiSelect && !other.isEmpty ? other : chosen.joined(separator: ", "))
        }
    }
}
