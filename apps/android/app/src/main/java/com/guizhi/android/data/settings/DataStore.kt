package com.guizhi.android.data.settings

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.preferencesDataStore

object DataStoreConst {
    const val DATA_STORE_NAME = "guizhi_preferences"
}

private val dataStoreInstance by lazy(mode = LazyThreadSafetyMode.SYNCHRONIZED) {
    preferencesDataStore(name = DataStoreConst.DATA_STORE_NAME)
}

val Context.dataStore: DataStore<Preferences> by dataStoreInstance
