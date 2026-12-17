package com.guizhi.android.data.di

import android.content.Context
import com.guizhi.core.database.GuiZhiDao
import com.guizhi.core.database.GuiZhiDatabase
import com.guizhi.core.network.GuiZhiServerClient
import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.android.qualifiers.ApplicationContext
import dagger.hilt.components.SingletonComponent
import okhttp3.OkHttpClient
import javax.inject.Singleton

@Module
@InstallIn(SingletonComponent::class)
object DataModule {
    @Provides
    @Singleton
    fun provideOkHttpClient(): OkHttpClient = GuiZhiServerClient.defaultOkHttpClient()

    @Provides
    @Singleton
    fun provideDatabase(@ApplicationContext context: Context): GuiZhiDatabase =
        GuiZhiDatabase.create(context)

    @Provides
    @Singleton
    fun provideDao(database: GuiZhiDatabase): GuiZhiDao = database.dao()
}
