package com.guizhi.android

import android.app.Activity
import android.app.Application
import android.content.res.Configuration
import android.os.Bundle
import androidx.annotation.Keep
import com.guizhi.android.ui.designsystem.theme.ThemeUtil
import dagger.hilt.android.HiltAndroidApp

@HiltAndroidApp
class App : Application() {
    override fun onCreate() {
        _instance = this
        super.onCreate()
        registerActivityLifecycleCallbacks(ThemeLifecycleCallbacks)
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        ThemeUtil.refresh()
    }

    private object ThemeLifecycleCallbacks : ActivityLifecycleCallbacks {
        override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) = ThemeUtil.refresh()
        override fun onActivityResumed(activity: Activity) = ThemeUtil.refresh()
        override fun onActivityStarted(activity: Activity) {}
        override fun onActivityPaused(activity: Activity) {}
        override fun onActivityStopped(activity: Activity) {}
        override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) {}
        override fun onActivityDestroyed(activity: Activity) {}
    }

    @Keep
    fun mzNightModeUseOf(): Int = 2

    companion object {
        @Volatile
        private var _instance: App? = null

        val INSTANCE: App
            get() = _instance ?: error("App is not initialized")

        val isInitialized: Boolean
            get() = _instance != null

        val isSystemNight: Boolean
            get() = _instance?.let {
                (it.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES
            } ?: false
    }
}
