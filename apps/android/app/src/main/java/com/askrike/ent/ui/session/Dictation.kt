package com.askrike.ent.ui.session

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.Spinner
import java.util.Locale

/**
 * Speech to text for the composer with Android's SpeechRecognizer, on the device when the phone offers it.
 * Words are written into the field as you speak; listening goes on across pauses until you tap the mic again.
 */
class Dictation(private val context: Context) {
    enum class Phase { Idle, Preparing, Listening }

    sealed interface Problem {
        val title: String
        val message: String

        data object MicrophoneDenied : Problem {
            override val title = "Microphone access is off"
            override val message = "Allow ent to use the microphone in Settings to dictate messages."
        }

        data object Unsupported : Problem {
            override val title = "Dictation isn’t available"
            override val message = "This phone can’t turn speech into text."
        }

        data class Failed(val reason: String) : Problem {
            override val title = "Dictation stopped"
            override val message = reason
        }
    }

    var phase by mutableStateOf(Phase.Idle)
        private set
    var problem by mutableStateOf<Problem?>(null)

    private var recognizer: SpeechRecognizer? = null
    private var base = ""
    private var finalized = ""
    private var volatile = ""
    private var apply: ((String) -> Unit)? = null

    val isActive: Boolean get() = phase != Phase.Idle

    val hasPermission: Boolean
        get() = ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

    fun start(text: String, apply: (String) -> Unit) {
        if (phase != Phase.Idle) return
        problem = null
        if (!hasPermission) {
            problem = Problem.MicrophoneDenied
            return
        }
        val recognizer = when {
            Build.VERSION.SDK_INT >= 31 && SpeechRecognizer.isOnDeviceRecognitionAvailable(context) -> SpeechRecognizer.createOnDeviceSpeechRecognizer(context)
            SpeechRecognizer.isRecognitionAvailable(context) -> SpeechRecognizer.createSpeechRecognizer(context)
            else -> null
        }
        if (recognizer == null) {
            problem = Problem.Unsupported
            return
        }
        phase = Phase.Preparing
        base = text
        finalized = ""
        volatile = ""
        this.apply = apply
        this.recognizer = recognizer
        recognizer.setRecognitionListener(listener)
        listen()
    }

    private fun listen() {
        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
            putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
            putExtra(RecognizerIntent.EXTRA_LANGUAGE, Locale.getDefault().toLanguageTag())
            putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
            putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, true)
            putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_COMPLETE_SILENCE_LENGTH_MILLIS, 4000L)
            putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_POSSIBLY_COMPLETE_SILENCE_LENGTH_MILLIS, 3000L)
        }
        try {
            recognizer?.startListening(intent)
        } catch (error: Exception) {
            fail(error.message ?: "The recognizer couldn't start.")
        }
    }

    fun toggle(text: String, apply: (String) -> Unit) {
        if (isActive) stop() else start(text, apply)
    }

    fun stop() {
        if (phase == Phase.Idle) return
        if (volatile.isNotEmpty()) {
            finalized = join(finalized, volatile)
            volatile = ""
            apply?.invoke(join(base, finalized))
        }
        teardown()
    }

    fun cancel() {
        if (phase == Phase.Idle) return
        apply = null
        teardown()
    }

    private fun teardown() {
        val current = recognizer
        recognizer = null
        apply = null
        phase = Phase.Idle
        try {
            current?.cancel()
            current?.destroy()
        } catch (_: Exception) {
        }
    }

    private fun fail(reason: String) {
        if (phase == Phase.Idle) return
        problem = Problem.Failed(reason)
        teardown()
    }

    private fun receive(text: String, isFinal: Boolean) {
        if (isFinal) {
            finalized = join(finalized, text)
            volatile = ""
        } else {
            volatile = text
        }
        apply?.invoke(join(base, join(finalized, volatile)))
    }

    private val listener = object : RecognitionListener {
        override fun onReadyForSpeech(params: Bundle?) {
            if (phase == Phase.Preparing) phase = Phase.Listening
        }

        override fun onBeginningOfSpeech() {}
        override fun onRmsChanged(rmsdB: Float) {}
        override fun onBufferReceived(buffer: ByteArray?) {}
        override fun onEndOfSpeech() {}
        override fun onEvent(eventType: Int, params: Bundle?) {}

        override fun onPartialResults(partialResults: Bundle?) {
            val text = partialResults?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull() ?: return
            receive(text, isFinal = false)
        }

        override fun onResults(results: Bundle?) {
            val text = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull().orEmpty()
            receive(text, isFinal = true)
            // Keep listening across pauses until the person taps the mic again.
            if (phase != Phase.Idle) listen()
        }

        override fun onError(error: Int) {
            if (phase == Phase.Idle) return
            when (error) {
                SpeechRecognizer.ERROR_NO_MATCH, SpeechRecognizer.ERROR_SPEECH_TIMEOUT -> listen()
                SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS -> {
                    problem = Problem.MicrophoneDenied
                    teardown()
                }
                SpeechRecognizer.ERROR_LANGUAGE_NOT_SUPPORTED, SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE -> {
                    problem = Problem.Unsupported
                    teardown()
                }
                SpeechRecognizer.ERROR_NETWORK, SpeechRecognizer.ERROR_NETWORK_TIMEOUT -> fail("Dictation needs a connection on this phone.")
                SpeechRecognizer.ERROR_RECOGNIZER_BUSY -> fail("The microphone is busy.")
                else -> fail("The recognizer stopped (error $error).")
            }
        }
    }

    companion object {
        fun join(base: String, spoken: String): String {
            val words = spoken.trim()
            if (words.isEmpty()) return base
            if (base.isEmpty() || base.last().isWhitespace()) return base + words
            return "$base $words"
        }
    }
}

@Composable
fun rememberDictation(): Dictation {
    val context = LocalContext.current
    val dictation = remember { Dictation(context.applicationContext) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(lifecycle) {
        val observer = LifecycleEventObserver { _, event -> if (event == Lifecycle.Event.ON_PAUSE) dictation.stop() }
        lifecycle.addObserver(observer)
        onDispose {
            lifecycle.removeObserver(observer)
            dictation.cancel()
        }
    }
    return dictation
}

/** The mic in the composer: grey when idle, a spinner while starting, a pulsing red mic while listening. */
@Composable
fun DictationButton(dictation: Dictation, text: String, onText: (String) -> Unit) {
    val context = LocalContext.current
    val currentText by rememberUpdatedState(text)
    val setText by rememberUpdatedState(onText)
    var askedOnce by remember { mutableStateOf(false) }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        askedOnce = true
        if (granted) dictation.start(currentText) { setText(it) } else dictation.problem = Dictation.Problem.MicrophoneDenied
    }
    Box(
        Modifier
            .size(30.dp)
            .clip(CircleShape)
            .clickable {
                if (dictation.isActive) {
                    dictation.stop()
                } else if (!dictation.hasPermission && !askedOnce) {
                    permission.launch(Manifest.permission.RECORD_AUDIO)
                } else {
                    dictation.start(currentText) { setText(it) }
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        when (dictation.phase) {
            Dictation.Phase.Idle -> Icon(Icons.Outlined.Mic, contentDescription = "Dictate", tint = Ent.colors.secondary, modifier = Modifier.size(21.dp))
            Dictation.Phase.Preparing -> Spinner(16.dp)
            Dictation.Phase.Listening -> {
                val pulse = rememberInfiniteTransition(label = "mic")
                val alpha by pulse.animateFloat(1f, 0.35f, infiniteRepeatable(tween(700), RepeatMode.Reverse), label = "alpha")
                Icon(Icons.Filled.Mic, contentDescription = "Stop Dictation", tint = Ent.colors.danger, modifier = Modifier.size(21.dp).alpha(alpha))
            }
        }
    }
    dictation.problem?.let { problem ->
        AlertDialog(
            onDismissRequest = { dictation.problem = null },
            title = { Text(problem.title) },
            text = { Text(problem.message) },
            confirmButton = {
                if (problem == Dictation.Problem.MicrophoneDenied) {
                    TextButton(onClick = {
                        dictation.problem = null
                        context.startActivity(
                            Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                        )
                    }) { Text("Open Settings") }
                } else {
                    TextButton(onClick = { dictation.problem = null }) { Text("OK") }
                }
            },
            dismissButton = if (problem == Dictation.Problem.MicrophoneDenied) ({ TextButton(onClick = { dictation.problem = null }) { Text("Cancel") } }) else null,
            containerColor = Ent.colors.card,
        )
    }
}
