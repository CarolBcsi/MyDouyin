package dev.margbug.mydouyin.tv.ui

import android.content.SharedPreferences
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import dev.margbug.mydouyin.tv.core.ChannelTab
import dev.margbug.mydouyin.tv.core.CoreJson
import dev.margbug.mydouyin.tv.core.Mode
import kotlinx.serialization.Serializable

/** How the user arranged one mode's top tabs, by channel id (#1494). */
@Serializable
internal data class TabLayout(val order: List<String> = emptyList(), val hidden: List<String> = emptyList()) {
    /** [tabs] in the user's order; ones the core added since come last, in its order. */
    fun sorted(tabs: List<ChannelTab>): List<ChannelTab> =
        tabs.sortedBy { tab -> order.indexOf(tab.id).takeIf { it >= 0 } ?: order.size }

    /** [sorted] without the hidden ones; all of them when only hidden ones loaded, so a mode never opens with none. */
    fun shown(tabs: List<ChannelTab>): List<ChannelTab> =
        sorted(tabs).let { sorted -> sorted.filter { it.id !in hidden }.ifEmpty { sorted } }

    /** [id] swapped with its neighbour in [tabs]; tabs that did not load this time keep their places. */
    fun moved(tabs: List<ChannelTab>, id: String, step: Int): TabLayout {
        val ids = sorted(tabs).map { it.id }
        val from = ids.indexOf(id)
        val other = ids.getOrNull(from + step)
        if (from < 0 || other == null) return this
        return copy(order = (order + ids).distinct().map { if (it == id) other else if (it == other) id else it })
    }
}

private const val PREF_TAB_LAYOUTS = "tabLayouts"

/** Every mode's [TabLayout], kept on this device. */
internal class TabLayouts(private val prefs: SharedPreferences) {
    private var byMode by mutableStateOf(
        prefs.getString(PREF_TAB_LAYOUTS, null)
            ?.let { runCatching { CoreJson.decodeFromString<Map<String, TabLayout>>(it) }.getOrNull() }.orEmpty(),
    )

    fun of(m: Mode): TabLayout = byMode[m.id] ?: TabLayout()

    fun update(m: Mode, transform: (TabLayout) -> TabLayout) {
        byMode = byMode + (m.id to transform(of(m)))
        prefs.edit().putString(PREF_TAB_LAYOUTS, CoreJson.encodeToString(byMode)).apply()
    }
}
