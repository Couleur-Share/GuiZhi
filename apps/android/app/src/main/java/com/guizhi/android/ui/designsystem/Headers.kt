package com.guizhi.android.ui.designsystem

import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.MaterialTheme
import androidx.compose.material.ProvideTextStyle
import androidx.compose.material.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.guizhi.android.ui.designsystem.placeholder.PlaceholderHighlight
import com.guizhi.android.ui.designsystem.placeholder.fade
import com.guizhi.android.ui.designsystem.placeholder.placeholder
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.designsystem.theme.PressFeedback
import com.guizhi.core.designsystem.theme.pressScale

@Composable
fun UserHeaderPlaceholder(
    avatarSize: Dp
) {
    UserHeader(
        avatar = {
            Box(
                modifier = Modifier
                    .size(avatarSize)
                    .placeholder(
                        visible = true,
                        shape = CircleShape,
                        highlight = PlaceholderHighlight.fade(),
                    ),
            )
        },
        name = {
            Text(
                text = "Username",
                modifier = Modifier.placeholder(
                    visible = true,
                    highlight = PlaceholderHighlight.fade(),
                )
            )
        },
        desc = {
            Text(
                text = "Desc",
                modifier = Modifier.placeholder(
                    visible = true,
                    highlight = PlaceholderHighlight.fade(),
                )
            )
        }
    )
}

@Composable
fun UserHeader(
    avatar: @Composable () -> Unit,
    name: @Composable () -> Unit,
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    desc: @Composable (() -> Unit)? = null,
    content: @Composable (RowScope.() -> Unit)? = null,
) {
    val interaction = remember { MutableInteractionSource() }
    // The avatar is a control of its own: pressed in, in its round shape
    val clickableModifier = if (onClick != null) {
        Modifier
            .pressScale(interaction)
            .clickable(
                interactionSource = interaction,
                indication = PressFeedback.overlay(CircleShape),
                onClick = onClick,
            )
    } else Modifier
    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Start
    ) {
        Box(
            modifier = clickableModifier,
        ) {
            avatar()
        }
        Spacer(modifier = Modifier.width(8.dp))
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            ProvideTextStyle(
                value = MaterialTheme.typography.subtitle1.merge(
                    TextStyle(
                        color = ExtendedTheme.colors.text,
                        fontSize = 13.sp
                    )
                )
            ) {
                name()
            }
            if (desc != null) {
                ProvideTextStyle(
                    value = MaterialTheme.typography.caption.merge(
                        TextStyle(
                            color = ExtendedTheme.colors.textSecondary,
                            fontSize = 11.sp
                        )
                    )
                ) {
                    desc()
                }
            }
        }
        content?.invoke(this)
    }
}
