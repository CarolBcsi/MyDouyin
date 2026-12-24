package dev.margbug.mydouyin.tv.ui.phone

/** The three upright strips of a landscape picture that a vertical swipe can start in (#1402). */
internal enum class StageStrip(val label: String) { LEFT("左侧"), MIDDLE("中间"), RIGHT("右侧") }

/** The feed's sides are a quarter each: the long player's 40% left it a sliver to swipe videos in (#1240). */
internal fun feedStripAt(xFraction: Float): StageStrip = stripAt(xFraction, side = 0.25f)

internal fun longStripAt(xFraction: Float): StageStrip = stripAt(xFraction, side = 0.40f)

private fun stripAt(xFraction: Float, side: Float) = when {
    xFraction < side -> StageStrip.LEFT
    xFraction > 1f - side -> StageStrip.RIGHT
    else -> StageStrip.MIDDLE
}

/** What a vertical swipe in a strip does. [STEP] is the swipe the player has of its own: the next video in the feed. */
internal enum class LandscapeSwipe(val label: String) {
    DEFAULT("默认"),
    BRIGHTNESS("调亮度"),
    VOLUME("调音量"),
    STEP("切换视频"),
    NONE("无效果"),
}

/** 横屏上下滑动 (#1402): what the user picked for each strip, [LandscapeSwipe.DEFAULT] where nothing was. */
internal data class LandscapeSwipes(val picked: Map<StageStrip, LandscapeSwipe> = emptyMap()) {
    fun of(strip: StageStrip): LandscapeSwipe = picked[strip] ?: LandscapeSwipe.DEFAULT

    fun with(strip: StageStrip, swipe: LandscapeSwipe) = LandscapeSwipes(picked + (strip to swipe))

    /** What [strip] does; by default brightness on the left and volume on the right where the player has those [sides]. */
    fun resolve(strip: StageStrip, sides: Boolean): LandscapeSwipe = of(strip).takeIf { it != LandscapeSwipe.DEFAULT } ?: when {
        !sides || strip == StageStrip.MIDDLE -> LandscapeSwipe.STEP
        strip == StageStrip.LEFT -> LandscapeSwipe.BRIGHTNESS
        else -> LandscapeSwipe.VOLUME
    }
}

internal fun landscapeSwipePicker(prefs: PhoneOverlayPrefs, strip: StageStrip) = SettingsPicker(
    title = "横屏${strip.label}上下滑动",
    message = "横屏播放时在画面${strip.label}上下滑动。长视频没有上下切换，选「切换视频」时下滑退出全屏",
    options = LandscapeSwipe.entries.map { PickerOption(it.name, it.label, if (it == LandscapeSwipe.DEFAULT) defaultLabel(strip) else null) },
    selected = prefs.landscapeSwipes.of(strip).name,
    onSelect = { name -> LandscapeSwipe.entries.firstOrNull { it.name == name }?.let { prefs.updateLandscapeSwipe(strip, it) } },
)

private fun defaultLabel(strip: StageStrip): String = when (strip) {
    StageStrip.LEFT -> "调亮度；平板刷视频时切换视频"
    StageStrip.MIDDLE -> "切换视频"
    StageStrip.RIGHT -> "调音量；平板刷视频时切换视频"
}
