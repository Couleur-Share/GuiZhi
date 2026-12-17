package com.guizhi.android.data.settings

import com.guizhi.android.ui.designsystem.DefaultGlassClarity
import com.guizhi.android.ui.designsystem.theme.ThemeUtil.TRANSLUCENT_THEME_LIGHT

/** 归知安卓端通用外观、动效与导航设置键（与设计系统解耦对接）。 */
object SettingKeys {
    val CustomPrimaryColor = Setting.optionalString("custom_primary_color")
    val ReduceMotion = Setting.boolean("reduceMotion", false)
    val TranslucentBackgroundTheme = Setting.int("translucent_background_theme", TRANSLUCENT_THEME_LIGHT)
    val PredictiveBack = Setting.boolean("predictiveBack", true)
    val ChromeStyle = Setting.string("chromeStyle", "Floating")
    val ReduceTransparency = Setting.boolean("reduceTransparency", false)
    val GlassMaterial = Setting.string("glassMaterial", "")
    val GlassClarity = Setting.float("glassClarity", DefaultGlassClarity)
    val ListPaneWidth = Setting.optionalFloat("listPaneWidth")
}
