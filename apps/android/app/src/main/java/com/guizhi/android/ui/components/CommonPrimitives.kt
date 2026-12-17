package com.guizhi.android.ui.components

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.LocalTextStyle
import androidx.compose.material.MaterialTheme
import androidx.compose.material.ProvideTextStyle
import androidx.compose.material.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import com.guizhi.android.navigation.transition.PageOrigin
import com.guizhi.android.navigation.transition.pageOrigin
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.designsystem.theme.PressFeedback
import com.guizhi.core.designsystem.theme.SmoothCornerShape
import com.guizhi.core.designsystem.theme.pressScale

/**
 * 遵循 Oolong 设计系统（design-system.md §8.1）的页面内按压交互修饰符：
 * - 先挂载 pressScale（向内微缩 2.5dp，与 clickable 共享滚动防误触延迟，上下滑列表不会误触发膨胀）；
 * - 若绑定了 [origin]，同步接入 PageMorphHost 卡片共享元素生长转场并在点击时标记 leave()；
 * - 最后裁剪圆角、填充背景并应用同形状柔和按压遮罩。
 */
@Composable
fun Modifier.surfaceCardInteractive(
    shape: Shape,
    backgroundColor: Color,
    onClick: (() -> Unit)? = null,
    enabled: Boolean = true,
    origin: PageOrigin? = null,
): Modifier {
    val withOrigin = if (origin != null) this.pageOrigin(origin) else this
    if (onClick == null) {
        return withOrigin
            .background(color = backgroundColor, shape = shape)
    }
    val interactionSource = remember { MutableInteractionSource() }
    return withOrigin
        .pressScale(interactionSource)
        .background(color = backgroundColor, shape = shape)
        .clickable(
            interactionSource = interactionSource,
            indication = PressFeedback.overlay(shape),
            enabled = enabled,
            onClick = {
                origin?.leave()
                onClick()
            },
        )
}

@Composable
fun SurfaceCard(
    modifier: Modifier = Modifier,
    cornerRadius: Dp = 18.dp,
    backgroundColor: Color = ExtendedTheme.colors.card,
    contentPadding: PaddingValues = PaddingValues(16.dp),
    onClick: (() -> Unit)? = null,
    enabled: Boolean = true,
    origin: PageOrigin? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val shape = remember(cornerRadius) { SmoothCornerShape(cornerRadius) }
    Column(
        modifier = modifier
            .fillMaxWidth()
            .surfaceCardInteractive(
                shape = shape,
                backgroundColor = backgroundColor,
                onClick = onClick,
                enabled = enabled,
                origin = origin,
            )
            .padding(contentPadding),
        content = content,
    )
}

@Composable
fun SelectablePill(
    label: String,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    verticalPadding: Dp = 6.dp,
) {
    val colors = ExtendedTheme.colors
    val interactionSource = remember { MutableInteractionSource() }
    Box(
        modifier = modifier
            .pressScale(interactionSource)
            .background(color = if (selected) colors.accent else colors.chip, shape = CircleShape)
            .clickable(
                interactionSource = interactionSource,
                indication = PressFeedback.overlay(CircleShape),
                onClick = onClick,
            )
            .padding(horizontal = 12.dp, vertical = verticalPadding),
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.caption,
            color = if (selected) colors.onAccent else colors.onChip,
            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
        )
    }
}

@Composable
fun TextWithMinWidth(
    text: String,
    modifier: Modifier = Modifier,
    color: Color = Color.Unspecified,
    fontSize: TextUnit = TextUnit.Unspecified,
    fontStyle: FontStyle? = null,
    fontWeight: FontWeight? = null,
    fontFamily: FontFamily? = null,
    letterSpacing: TextUnit = TextUnit.Unspecified,
    textDecoration: TextDecoration? = null,
    textAlign: TextAlign? = null,
    lineHeight: TextUnit = TextUnit.Unspecified,
    overflow: TextOverflow = TextOverflow.Clip,
    softWrap: Boolean = true,
    maxLines: Int = Int.MAX_VALUE,
    minLines: Int = 1,
    minLength: Int = 0,
    onTextLayout: (TextLayoutResult) -> Unit = {},
    style: TextStyle = LocalTextStyle.current,
) {
    val displayText = if (text.length < minLength) text.padEnd(minLength, '\u2007') else text
    Text(
        text = displayText,
        modifier = modifier,
        color = color,
        fontSize = fontSize,
        fontStyle = fontStyle,
        fontWeight = fontWeight,
        fontFamily = fontFamily,
        letterSpacing = letterSpacing,
        textDecoration = textDecoration,
        textAlign = textAlign,
        lineHeight = lineHeight,
        overflow = overflow,
        softWrap = softWrap,
        maxLines = maxLines,
        minLines = minLines,
        onTextLayout = onTextLayout,
        style = style,
    )
}

@Composable
fun TipScreen(
    title: @Composable () -> Unit,
    modifier: Modifier = Modifier,
    image: (@Composable () -> Unit)? = null,
    message: (@Composable () -> Unit)? = null,
    actions: (@Composable ColumnScope.() -> Unit)? = null,
) {
    Column(
        modifier = modifier.padding(horizontal = 24.dp, vertical = 32.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        if (image != null) {
            Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                image()
            }
            Spacer(modifier = Modifier.height(16.dp))
        }
        ProvideTextStyle(
            value = MaterialTheme.typography.subtitle1.copy(color = ExtendedTheme.colors.text),
            content = title,
        )
        if (message != null) {
            Spacer(modifier = Modifier.height(8.dp))
            ProvideTextStyle(
                value = MaterialTheme.typography.body2.copy(color = ExtendedTheme.colors.textSecondary),
                content = message,
            )
        }
        if (actions != null) {
            Spacer(modifier = Modifier.height(16.dp))
            actions()
        }
    }
}
