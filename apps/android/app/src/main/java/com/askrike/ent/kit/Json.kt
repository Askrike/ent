package com.askrike.ent.kit

import kotlinx.serialization.KSerializer
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import java.time.Instant
import java.time.OffsetDateTime
import java.time.format.DateTimeFormatter

/** One JSON configuration for the whole app: lenient like EntKit's decoders, where a missing or odd field falls back to its default. */
val EntJson: Json = Json {
    ignoreUnknownKeys = true
    coerceInputValues = true
    explicitNulls = false
    isLenient = true
    encodeDefaults = true
}

object Dates {
    private val zeroCutoff: Instant = Instant.EPOCH

    fun parse(value: String): Instant? {
        if (value.isEmpty()) return null
        return try {
            OffsetDateTime.parse(value, DateTimeFormatter.ISO_OFFSET_DATE_TIME).toInstant()
        } catch (_: Exception) {
            try {
                Instant.parse(value)
            } catch (_: Exception) {
                null
            }
        }
    }

    fun format(date: Instant): String = DateTimeFormatter.ISO_INSTANT.format(date)

    /** Dates at or before 1970 mean "unset" on the server (Go's zero time). */
    fun meaningful(date: Instant?): Instant? = date?.takeIf { it.isAfter(zeroCutoff) }
}

/** Reads ISO 8601 dates; anything unreadable or the zero time becomes null instead of failing the whole object. */
object InstantSerializer : KSerializer<Instant?> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor("EntInstant", PrimitiveKind.STRING)

    override fun deserialize(decoder: Decoder): Instant? {
        if (decoder is JsonDecoder) {
            val element = decoder.decodeJsonElement()
            if (element is JsonNull) return null
            val primitive = element as? JsonPrimitive ?: return null
            return Dates.meaningful(Dates.parse(primitive.content))
        }
        return Dates.meaningful(Dates.parse(decoder.decodeString()))
    }

    override fun serialize(encoder: Encoder, value: Instant?) {
        if (value == null) encoder.encodeString("") else encoder.encodeString(Dates.format(value))
    }
}

typealias Date = @kotlinx.serialization.Serializable(with = InstantSerializer::class) Instant?
