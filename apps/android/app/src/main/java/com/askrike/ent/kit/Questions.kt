package com.askrike.ent.kit

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull

sealed interface InputStep {
    data class Keys(val keys: List<String>) : InputStep
    data class Text(val text: String) : InputStep
}

data class QuestionOption(val label: String, val description: String = "")

data class Question(
    val question: String,
    val header: String = "",
    val multiSelect: Boolean = false,
    val options: List<QuestionOption>,
) {
    val shownOptions: List<QuestionOption> get() = options.take(MAX_OPTIONS)

    companion object {
        const val MAX_OPTIONS = 9

        private fun JsonObject.str(key: String): String? = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.content

        /** Reads AskUserQuestion's input: {"questions": [{question, header, multiSelect, options: [{label, description}]}]}. */
        fun parse(input: String): List<Question>? {
            val record = ToolInput.obj(input) ?: return null
            val raw = record["questions"] as? JsonArray ?: return null
            val questions = mutableListOf<Question>()
            for (entry in raw) {
                val item = entry as? JsonObject ?: continue
                val text = item.str("question") ?: continue
                val options = (item["options"] as? JsonArray ?: JsonArray(emptyList())).mapNotNull { option ->
                    val parsed = option as? JsonObject ?: return@mapNotNull null
                    val label = parsed.str("label") ?: return@mapNotNull null
                    QuestionOption(label, parsed.str("description") ?: "")
                }
                val multi = (item["multiSelect"] as? JsonPrimitive)?.booleanOrNull ?: false
                questions.add(Question(text, item.str("header") ?: "", multi, options))
            }
            return questions.ifEmpty { null }
        }
    }
}

data class QuestionAnswer(val selected: List<Int> = emptyList(), val other: String = "") {
    fun isComplete(question: Question): Boolean {
        if (question.multiSelect) return selected.isNotEmpty()
        return selected.isNotEmpty() || other.isNotBlank()
    }
}

object AnswerPlan {
    /** The keystrokes and text that answer Claude's question screen in the terminal, the same as the iOS app sends. */
    fun steps(questions: List<Question>, answers: List<QuestionAnswer>): List<InputStep> {
        val steps = mutableListOf<InputStep>()
        fun push(keys: List<String>) {
            val last = steps.lastOrNull()
            if (last is InputStep.Keys) steps[steps.lastIndex] = InputStep.Keys(last.keys + keys) else steps.add(InputStep.Keys(keys))
        }
        questions.forEachIndexed { index, question ->
            val answer = answers.getOrElse(index) { QuestionAnswer() }
            val other = answer.other.trim()
            when {
                question.multiSelect -> {
                    push(answer.selected.sorted().map { (it + 1).toString() })
                    push(listOf("Right"))
                }
                other.isNotEmpty() -> {
                    push(listOf((question.options.size + 1).toString()))
                    steps.add(InputStep.Text(other))
                }
                else -> push(listOf(((answer.selected.firstOrNull() ?: 0) + 1).toString()))
            }
        }
        if (questions.size > 1 || questions.any { it.multiSelect }) push(listOf("1"))
        return steps
    }

    fun summary(questions: List<Question>, answers: List<QuestionAnswer>): List<Pair<String, String>> =
        questions.mapIndexed { index, question ->
            val answer = answers.getOrElse(index) { QuestionAnswer() }
            val other = answer.other.trim()
            val chosen = answer.selected.sorted().mapNotNull { question.options.getOrNull(it)?.label }
            question.question to if (!question.multiSelect && other.isNotEmpty()) other else chosen.joinToString(", ")
        }
}

suspend fun APIClient.run(steps: List<InputStep>, key: SessionKey) {
    for (step in steps) {
        when (step) {
            is InputStep.Keys -> sendKeys(key, step.keys)
            is InputStep.Text -> sendText(key, step.text)
        }
    }
}
