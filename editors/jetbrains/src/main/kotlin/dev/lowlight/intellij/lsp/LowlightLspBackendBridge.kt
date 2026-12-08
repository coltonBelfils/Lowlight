package dev.lowlight.intellij.lsp

import com.intellij.openapi.extensions.ExtensionPointName
import com.intellij.openapi.project.Project
import dev.lowlight.intellij.settings.LowlightSettingsState

/**
 * Optional backend bridge implemented independently by Native LSP and LSP4IJ modules so
 * core plugin code never directly links against optional IDE modules.
 */
data class LowlightTargetValidationResult(
    val accepted: Boolean,
    val errorMessage: String? = null
)

/**
 * Reads a `lowlight.expandDocument` reply as (expanded text, resolved target). LSP clients
 * hand back untyped command results as either Gson objects or plain maps.
 */
internal fun parseExpandDocumentResult(result: Any?): Pair<String, String>? = when (result) {
    is Map<*, *> -> (result["text"] as? String)?.let { it to (result["target"] as? String).orEmpty() }
    is com.google.gson.JsonObject ->
        result.get("text")?.asString?.let { it to result.get("target")?.asString.orEmpty() }
    else -> null
}

interface LowlightLspBackendBridge {
    val backendId: String
    fun isActive(project: Project): Boolean
    fun restart(project: Project)
    fun notifyConfigurationChanged(project: Project, state: LowlightSettingsState)
    fun expandDocument(project: Project, fileUri: String): Pair<String, String>? = null
    fun setTarget(project: Project, target: String): LowlightTargetValidationResult? = null

    companion object {
        val EP_NAME: ExtensionPointName<LowlightLspBackendBridge> =
            ExtensionPointName.create("dev.lowlight.intellij.lspBackendBridge")

        fun setTarget(project: Project, target: String): LowlightTargetValidationResult? {
            for (bridge in EP_NAME.extensionList) {
                if (!bridge.isActive(project)) continue
                val res = runCatching { bridge.setTarget(project, target) }
                    .getOrElse { err -> LowlightTargetValidationResult(false, err.message ?: err.toString()) }
                if (res != null) return res
            }
            return null
        }

        fun expandDocument(project: Project, fileUri: String): Pair<String, String>? {
            for (bridge in EP_NAME.extensionList) {
                val res = runCatching {
                    if (bridge.isActive(project)) bridge.expandDocument(project, fileUri) else null
                }.getOrNull()
                if (res != null) return res
            }
            return null
        }

        fun restartAll(project: Project) {
            for (bridge in EP_NAME.extensionList) {
                runCatching { bridge.restart(project) }
            }
        }

        fun notifyAllSettingsChanged(project: Project, state: LowlightSettingsState, toolchainChanged: Boolean) {
            for (bridge in EP_NAME.extensionList) {
                runCatching {
                    if (toolchainChanged) {
                        bridge.restart(project)
                    } else {
                        bridge.notifyConfigurationChanged(project, state)
                    }
                }
            }
        }
    }
}
