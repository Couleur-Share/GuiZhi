package com.guizhi.android.feature.main

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.displayCutout
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.pager.PagerState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.Icon
import androidx.compose.material.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.guizhi.android.ui.designsystem.floatingGlass
import com.guizhi.android.ui.designsystem.rememberElasticPress
import com.guizhi.android.ui.designsystem.theme.CapTextScale
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.designsystem.theme.Motion
import com.guizhi.core.designsystem.theme.PressFeedback
import com.guizhi.core.designsystem.theme.SmoothCornerShape
import com.guizhi.core.designsystem.theme.pressScale
import kotlinx.collections.immutable.ImmutableList
import kotlin.math.abs
import kotlin.math.roundToInt

private val NavBarHeight = 62.dp
private val NavBarInset = 4.dp

/**
 * 悬浮毛玻璃胶囊底栏：
 * - 左右横滑 Pager 时，胶囊滑块在绘制层实时读取 `currentPage + currentPageOffsetFraction` 零重组跟手移动；
 * - 横向拖拽底栏时滑块平滑跟随手指并给出刻度触觉反馈，不在图标上方动态插拔遮挡折射层，杜绝点击闪烁；
 * - 图标采用常驻双层 GPU 透明度过渡、文字采用稳宽占位，消除空心/实心硬切与字重切换重排。
 */
@Composable
fun GuiZhiFloatingBottomBar(
    items: ImmutableList<MainTabItem>,
    selectedIndex: Int,
    onSelect: (Int) -> Unit,
    modifier: Modifier = Modifier,
    pagerState: PagerState? = null,
) {
    val colors = ExtendedTheme.colors
    val density = LocalDensity.current
    val haptics = LocalHapticFeedback.current
    val touchSlop = LocalViewConfiguration.current.touchSlop
    val currentOnSelect by rememberUpdatedState(onSelect)
    val currentSelected by rememberUpdatedState(selectedIndex)

    val navInsets = WindowInsets.navigationBars.union(WindowInsets.displayCutout)
        .only(WindowInsetsSides.Bottom + WindowInsetsSides.Horizontal)

    val count = items.size.coerceAtLeast(1)
    val maxIndex = (count - 1).coerceAtLeast(0).toFloat()
    val animatedIndex by animateFloatAsState(
        targetValue = selectedIndex.toFloat(),
        animationSpec = Motion.snap(),
        label = "BottomBarIndex",
    )

    val dragIndicator = rememberElasticPress(
        initialValue = selectedIndex.toFloat(),
        valueRange = 0f..maxIndex,
        pressedScale = 1f,
        velocityScale = 3f,
    )
    var draggingPill by remember { mutableStateOf(false) }

    val pagerPosition: () -> Float = {
        pagerState?.let { (it.currentPage + it.currentPageOffsetFraction).coerceIn(0f, maxIndex) }
            ?: animatedIndex.coerceIn(0f, maxIndex)
    }
    val bubblePosition: () -> Float = {
        if (draggingPill) {
            dragIndicator.value.coerceIn(0f, maxIndex)
        } else {
            pagerPosition()
        }
    }

    val bubbleColor = colors.accent.copy(alpha = if (colors.isNightMode) 0.22f else 0.14f)

    CapTextScale {
        Box(
            modifier = modifier
                .fillMaxWidth()
                .windowInsetsPadding(navInsets)
                .padding(horizontal = 20.dp, vertical = 10.dp),
            contentAlignment = Alignment.Center,
        ) {
            BoxWithConstraints(
                modifier = Modifier
                    .widthIn(max = 420.dp)
                    .fillMaxWidth()
                    .height(NavBarHeight),
            ) {
                val insetPx = with(density) { NavBarInset.toPx() }
                val barWidthPx = with(density) { maxWidth.toPx() }
                val innerWidthPx = (barWidthPx - insetPx * 2f).coerceAtLeast(1f)
                val slotWidthPx = innerWidthPx / count

                Box(
                    modifier = Modifier
                        .matchParentSize()
                        .floatingGlass(
                            shape = SmoothCornerShape.Capsule,
                            barButton = false,
                        )
                        .padding(NavBarInset)
                        .selectableGroup()
                        .drawBehind {
                            val pos = bubblePosition()
                            drawRoundRect(
                                color = bubbleColor,
                                topLeft = Offset(slotWidthPx * pos, 0f),
                                size = Size(slotWidthPx, size.height),
                                cornerRadius = CornerRadius(size.height / 2f),
                            )
                        }
                        .pointerInput(count, slotWidthPx) {
                            awaitEachGesture {
                                val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                                val downIndex = (down.position.x / slotWidthPx).toInt().coerceIn(0, count - 1)
                                var dragging = false
                                var lastTick = downIndex
                                try {
                                    while (true) {
                                        val change = awaitPointerEvent(PointerEventPass.Initial).changes
                                            .firstOrNull { it.id == down.id } ?: break
                                        if (!change.pressed) {
                                            if (dragging) {
                                                change.consume()
                                                val target = dragIndicator.value.roundToInt().coerceIn(0, count - 1)
                                                if (target != currentSelected) {
                                                    currentOnSelect(target)
                                                }
                                            }
                                            break
                                        }
                                        if (change.isConsumed) break
                                        val moved = change.position - down.position
                                        if (!dragging && (abs(moved.x) > touchSlop || abs(moved.y) > touchSlop)) {
                                            if (abs(moved.y) > abs(moved.x)) break
                                            dragging = true
                                            dragIndicator.snapTo(pagerPosition())
                                            draggingPill = true
                                        }
                                        if (dragging) {
                                            change.consume()
                                            val fractional = ((change.position.x - slotWidthPx / 2f) / slotWidthPx)
                                                .coerceIn(0f, maxIndex)
                                            dragIndicator.follow(fractional)
                                            val nearest = fractional.roundToInt().coerceIn(0, count - 1)
                                            if (nearest != lastTick) {
                                                lastTick = nearest
                                                haptics.performHapticFeedback(HapticFeedbackType.SegmentTick)
                                            }
                                        }
                                    }
                                } finally {
                                    draggingPill = false
                                }
                            }
                        },
                ) {
                    Row(modifier = Modifier.fillMaxWidth().fillMaxHeight()) {
                        items.forEachIndexed { index, item ->
                            val selected = index == selectedIndex
                            val tint by animateColorAsState(
                                targetValue = if (selected) colors.accent else colors.topBarContentSecondary,
                                animationSpec = Motion.snap(),
                                label = "BottomBarTint",
                            )
                            val interaction = remember { MutableInteractionSource() }
                            Column(
                                modifier = Modifier
                                    .weight(1f)
                                    .fillMaxHeight()
                                    .pressScale(interaction)
                                    .clip(CircleShape)
                                    .selectable(
                                        selected = selected,
                                        interactionSource = interaction,
                                        indication = null,
                                        role = Role.Tab,
                                        onClick = {
                                            haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                            onSelect(index)
                                        },
                                    ),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.Center,
                            ) {
                                Icon(
                                    imageVector = if (selected) item.selectedIcon else item.icon,
                                    contentDescription = null,
                                    tint = tint,
                                    modifier = Modifier.size(22.dp),
                                )
                                Spacer(modifier = Modifier.height(2.dp))
                                NavTabLabel(
                                    label = item.label,
                                    selected = selected,
                                    color = tint,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

/**
 * 稳宽导航标签：使用隐藏的 SemiBold 文本固定测量宽度，消除切换选中态时字重变化造成的微跳。
 */
@Composable
private fun NavTabLabel(
    label: String,
    selected: Boolean,
    color: Color,
) {
    Box(contentAlignment = Alignment.Center) {
        Text(
            text = label,
            color = color,
            fontSize = 11.sp,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier
                .alpha(0f)
                .clearAndSetSemantics {},
        )
        Text(
            text = label,
            color = color,
            fontSize = 11.sp,
            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/** 宽屏 / 平板模式下的左侧导航栏，与 Oolong LeadingChrome + ListDetailScene 协同工作。 */
@Composable
fun GuiZhiNavigationRail(
    items: ImmutableList<MainTabItem>,
    selectedIndex: Int,
    showLabels: Boolean,
    onSelect: (Int) -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = ExtendedTheme.colors
    val railInsets = WindowInsets.systemBars.union(WindowInsets.displayCutout)
        .only(WindowInsetsSides.Vertical + WindowInsetsSides.Start)

    CapTextScale {
        Column(
            modifier = modifier
                .fillMaxHeight()
                .background(colors.background)
                .windowInsetsPadding(railInsets)
                .width(if (showLabels) 80.dp else 68.dp)
                .padding(vertical = 16.dp, horizontal = 8.dp)
                .selectableGroup(),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            items.forEachIndexed { index, item ->
                val selected = index == selectedIndex
                val interaction = remember { MutableInteractionSource() }
                val tint by animateColorAsState(
                    targetValue = if (selected) colors.accent else colors.topBarContentSecondary,
                    animationSpec = Motion.snap(),
                    label = "RailTint",
                )
                val pillColor by animateColorAsState(
                    targetValue = if (selected) {
                        colors.accent.copy(alpha = if (colors.isNightMode) 0.22f else 0.14f)
                    } else {
                        colors.background.copy(alpha = 0f)
                    },
                    animationSpec = Motion.snap(),
                    label = "RailPill",
                )
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .pressScale(interaction)
                        .clip(CircleShape)
                        .background(pillColor)
                        .clickable(
                            interactionSource = interaction,
                            indication = PressFeedback.overlay(CircleShape),
                            onClick = { onSelect(index) },
                        )
                        .padding(vertical = 10.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.Center,
                ) {
                    Icon(
                        imageVector = if (selected) item.selectedIcon else item.icon,
                        contentDescription = null,
                        tint = tint,
                        modifier = Modifier.size(22.dp),
                    )
                    if (showLabels) {
                        Spacer(modifier = Modifier.height(3.dp))
                        NavTabLabel(
                            label = item.label,
                            selected = selected,
                            color = tint,
                        )
                    }
                }
            }
        }
    }
}
