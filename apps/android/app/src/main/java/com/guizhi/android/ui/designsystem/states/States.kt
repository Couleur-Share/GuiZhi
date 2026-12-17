package com.guizhi.android.ui.designsystem.states

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.MaterialTheme
import androidx.compose.material.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.guizhi.android.R
import com.guizhi.android.ui.components.TipScreen
import com.guizhi.android.ui.designsystem.Button
import com.guizhi.android.ui.designsystem.ContentSwap
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme

val DefaultLoadingScreen: @Composable StateScreenScope.() -> Unit = {
    Box(
        modifier = Modifier.fillMaxWidth(),
        contentAlignment = Alignment.Center,
    ) {
        CircularProgressIndicator(
            modifier = Modifier.size(32.dp),
            color = ExtendedTheme.colors.accent,
            strokeWidth = 3.dp,
        )
    }
}

val DefaultEmptyScreen: @Composable StateScreenScope.() -> Unit = {
    TipScreen(
        title = { Text(text = stringResource(id = R.string.title_empty)) },
        actions = {
            if (canReload) {
                Button(onClick = { reload() }) {
                    Text(text = stringResource(id = R.string.btn_refresh))
                }
            }
        },
        modifier = Modifier.fillMaxWidth(),
    )
}

val DefaultErrorScreen: @Composable StateScreenScope.() -> Unit = {
    Text(
        text = stringResource(id = R.string.error_tip),
        style = MaterialTheme.typography.body1,
        color = ExtendedTheme.colors.textSecondary
    )
}

@Composable
fun StateScreen(
    isEmpty: Boolean,
    isError: Boolean,
    isLoading: Boolean,
    modifier: Modifier = Modifier,
    onReload: (() -> Unit)? = null,
    clickToReload: Boolean = false,
    emptyScreen: @Composable StateScreenScope.() -> Unit = DefaultEmptyScreen,
    errorScreen: @Composable StateScreenScope.() -> Unit = DefaultErrorScreen,
    loadingScreen: @Composable StateScreenScope.() -> Unit = DefaultLoadingScreen,
    content: @Composable StateScreenScope.() -> Unit,
) {
    val stateScreenScope = remember(key1 = onReload) { StateScreenScope(onReload) }
    val clickableModifier = if (onReload != null && clickToReload) Modifier.clickable(
        enabled = isEmpty && !isLoading,
        onClick = onReload
    ) else Modifier
    val phase = when {
        !isEmpty -> Phase.Content
        isLoading -> Phase.Loading
        isError -> Phase.Error
        else -> Phase.Empty
    }
    ContentSwap(targetState = phase, modifier = modifier then clickableModifier, contentAlignment = Alignment.Center) { shown ->
        when (shown) {
            Phase.Content -> stateScreenScope.content()
            Phase.Loading -> stateScreenScope.loadingScreen()
            Phase.Error -> stateScreenScope.errorScreen()
            Phase.Empty -> stateScreenScope.emptyScreen()
        }
    }
}

private enum class Phase { Content, Loading, Error, Empty }

class StateScreenScope(
    private val onReload: (() -> Unit)? = null
) {
    val canReload: Boolean
        get() = onReload != null

    fun reload() {
        onReload?.invoke()
    }
}
