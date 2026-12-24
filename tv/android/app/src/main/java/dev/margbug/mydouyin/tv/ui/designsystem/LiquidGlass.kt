package dev.margbug.mydouyin.tv.ui.designsystem

import android.graphics.RenderEffect
import android.graphics.RuntimeShader
import android.graphics.Shader
import android.os.Build
import androidx.annotation.RequiresApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.margbug.mydouyin.tv.player.isLowRamDevice

/** The page under a glass bar, kept as it draws so the bar can blur what is behind it (#1400). */
@Stable
internal class GlassBackdrop(val layer: GraphicsLayer) {
    var origin by mutableStateOf(Offset.Zero)
}

/** RenderEffect came with Android 12; a low-RAM phone keeps to the plain frosted look. */
internal fun glassBlurs(sdk: Int, lowRam: Boolean): Boolean = sdk >= Build.VERSION_CODES.S && !lowRam

/** Null where the glass cannot blur, or [wanted] is off: nothing is recorded then. */
@Composable
internal fun rememberGlassBackdrop(wanted: Boolean): GlassBackdrop? {
    val context = LocalContext.current
    val blurs = remember(context) { glassBlurs(Build.VERSION.SDK_INT, context.isLowRamDevice()) }
    if (!wanted || !blurs) return null
    val layer = rememberGraphicsLayer()
    return remember(layer) { GlassBackdrop(layer) }
}

/** Draws as before and keeps the picture, over [canvas], for the glass above. */
internal fun Modifier.glassBackdrop(backdrop: GlassBackdrop?, canvas: Color): Modifier =
    if (backdrop == null) this else onGloballyPositioned { backdrop.origin = it.positionInRoot() }.drawWithContent {
        backdrop.layer.record {
            drawRect(canvas)
            this@drawWithContent.drawContent()
        }
        drawLayer(backdrop.layer)
    }

/** The glass's tint: strong enough for the labels on it over any picture, stronger where nothing is blurred. */
internal fun glassTint(isDark: Boolean, blurred: Boolean): Color = when {
    isDark -> Color(0xFF22242C).copy(alpha = if (blurred) 0.78f else 0.90f)
    else -> Color.White.copy(alpha = if (blurred) 0.72f else 0.92f)
}

private fun glassRim(isDark: Boolean): Brush = Brush.verticalGradient(
    if (isDark) listOf(Color(0x73FFFFFF), Color(0x14FFFFFF), Color(0x33FFFFFF))
    else listOf(Color.White, Color(0x1A0F172A), Color(0x290F172A)),
)

/** A floating glass bar: the page blurred and bent at the rim, a tint, a sheen from the top and a bright edge. */
@Composable
internal fun LiquidGlass(backdrop: GlassBackdrop?, radius: Dp, modifier: Modifier = Modifier, content: @Composable BoxScope.() -> Unit) {
    val isDark = MyDouyinColors.current.isDark
    val shape = RoundedCornerShape(radius)
    val shade = if (isDark) Color(0xA6000000) else Color(0x330F172A)
    Box(modifier.shadow(14.dp, shape, ambientColor = shade, spotColor = shade).clip(shape)) {
        if (backdrop != null && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            var origin by remember { mutableStateOf(Offset.Zero) }
            Box(
                Modifier.matchParentSize()
                    .onGloballyPositioned { origin = it.positionInRoot() }
                    .graphicsLayer {
                        clip = true
                        renderEffect = glassEffect(size, blurPx = 18.dp.toPx(), radiusPx = radius.toPx(), rimPx = 14.dp.toPx()).asComposeRenderEffect()
                    }
                    .drawBehind {
                        translate(backdrop.origin.x - origin.x, backdrop.origin.y - origin.y) { drawLayer(backdrop.layer) }
                    },
            )
        }
        val sheen = if (isDark) 0.10f else 0.45f
        Box(
            Modifier.matchParentSize()
                .background(glassTint(isDark, blurred = backdrop != null))
                .background(Brush.verticalGradient(0f to Color.White.copy(alpha = sheen), 0.5f to Color.Transparent))
                .border(1.dp, glassRim(isDark), shape),
        )
        content()
    }
}

/** The drop of glass under the chosen tab: tinted by the accent, lit at its rim. */
internal fun Modifier.glassDrop(accent: Color, isDark: Boolean): Modifier {
    val shape = RoundedCornerShape(percent = 50)
    val fill = if (isDark) listOf(Color(0x24FFFFFF), Color(0x0DFFFFFF)) else listOf(Color(0xCCFFFFFF), Color(0x66FFFFFF))
    return clip(shape)
        .background(accent.copy(alpha = if (isDark) 0.10f else 0.12f))
        .background(Brush.verticalGradient(fill))
        .border(1.dp, glassRim(isDark), shape)
}

@RequiresApi(Build.VERSION_CODES.S)
private fun glassEffect(size: Size, blurPx: Float, radiusPx: Float, rimPx: Float): RenderEffect {
    val blur = RenderEffect.createBlurEffect(blurPx, blurPx, Shader.TileMode.CLAMP)
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU || size.isEmpty()) return blur
    // A driver that turns the lens down still gets the blur.
    return runCatching { RenderEffect.createChainEffect(lens(size, radiusPx, rimPx), blur) }.getOrDefault(blur)
}

@RequiresApi(Build.VERSION_CODES.TIRAMISU)
internal fun lens(size: Size, radiusPx: Float, rimPx: Float): RenderEffect {
    val shader = RuntimeShader(LENS)
    shader.setFloatUniform("size", size.width, size.height)
    shader.setFloatUniform("radius", radiusPx)
    shader.setFloatUniform("rim", rimPx)
    return RenderEffect.createRuntimeShaderEffect(shader, "content")
}

/** Within [rim] of the edge, the picture is taken from further in, more so the nearer the edge, as thick glass bends it. */
private const val LENS = """
uniform shader content;
uniform float2 size;
uniform float radius;
uniform float rim;

float edge(float2 p) {
    float2 q = abs(p - size * 0.5) - size * 0.5 + radius;
    return length(max(q, float2(0.0))) + min(max(q.x, q.y), 0.0) - radius;
}

half4 main(float2 p) {
    float near = 1.0 - smoothstep(0.0, rim, -edge(p));
    float2 out_ = float2(edge(p + float2(1.0, 0.0)) - edge(p - float2(1.0, 0.0)), edge(p + float2(0.0, 1.0)) - edge(p - float2(0.0, 1.0)));
    return content.eval(p - out_ * 0.5 * near * near * rim);
}
"""
