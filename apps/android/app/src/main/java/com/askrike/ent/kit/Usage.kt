package com.askrike.ent.kit

import java.time.Duration
import java.time.Instant
import java.util.Locale

object Usage {
    const val WINDOW: Double = 3600.0

    /** Where the next stats request should start: after the last sample, or an hour back. */
    fun from(usage: List<UsageSample>, now: Instant): Instant =
        usage.lastOrNull()?.let { Instant.ofEpochMilli((it.t * 1000).toLong()) } ?: now.minusSeconds(WINDOW.toLong())

    fun merge(existing: List<UsageSample>, incoming: List<UsageSample>, now: Instant, window: Double = WINDOW): List<UsageSample> {
        val last = existing.lastOrNull()?.t ?: Double.NEGATIVE_INFINITY
        val cutoff = now.epochSecond.toDouble() - window
        return (existing + incoming.filter { it.t > last }).filter { it.t >= cutoff }
    }

    fun memory(megabytes: Int): String {
        if (megabytes != 0 && megabytes < 1024) return "$megabytes MB"
        val gigabytes = megabytes / 1024.0
        return if (Math.rint(gigabytes) == gigabytes) "${gigabytes.toInt()} GB" else String.format(Locale.US, "%.1f GB", gigabytes)
    }

    fun uptime(since: Instant, now: Instant = Instant.now()): String {
        val minutes = maxOf(0L, Duration.between(since, now).seconds / 60)
        if (minutes < 60) return "${minutes}m"
        val hours = minutes / 60
        if (hours < 24) return "${hours}h ${minutes % 60}m"
        return "${hours / 24}d ${hours % 24}h"
    }

    fun summary(sandboxes: List<Sandbox>): String? {
        if (sandboxes.isEmpty()) return null
        val running = sandboxes.filter { it.state == SandboxState.Running }
        val counts = "${running.size} of ${sandboxes.size} running"
        if (running.isEmpty()) return counts
        val cpus = running.sumOf { it.cpus }
        val memory = running.sumOf { it.memoryMB }
        return "$counts · $cpus vCPU and ${memory(memory)} memory in use"
    }
}

private fun capitalized(value: String): String =
    value.split(" ").joinToString(" ") { word -> word.lowercase().replaceFirstChar { it.titlecase(Locale.getDefault()) } }

val Sandbox.stopNote: String?
    get() {
        val reason = stopReason.trim()
        if (state != SandboxState.Stopped || reason.isEmpty() || error.isNotEmpty()) return null
        val sentence = reason.take(1).uppercase() + reason.drop(1)
        return (if (sentence.endsWith(".")) sentence else "$sentence.") + " Start it to pick up where it left off."
    }

val Sandbox.sizeLabel: String get() = if (size.isEmpty()) "Custom" else capitalized(size)

val Sandbox.specs: String
    get() {
        val parts = mutableListOf<String>()
        if (cpus > 0) parts.add("$cpus vCPU")
        if (memoryMB > 0) parts.add(Usage.memory(memoryMB))
        if (diskGB > 0) parts.add("$diskGB GB")
        return parts.joinToString(" · ")
    }

val SandboxTemplate.summary: String
    get() {
        val parts = mutableListOf("v$version", if (size.isEmpty()) "Custom" else capitalized(size))
        if (cpus > 0) parts.add("$cpus vCPU")
        if (memoryMB > 0) parts.add(Usage.memory(memoryMB))
        if (diskGB > 0) parts.add("$diskGB GB")
        if (sourceName.isNotEmpty()) parts.add("from $sourceName")
        return parts.joinToString(" · ")
    }
