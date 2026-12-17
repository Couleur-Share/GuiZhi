package com.guizhi.core.database

import android.content.Context
import androidx.room.Database
import androidx.room.Room
import androidx.room.RoomDatabase
import androidx.room.migration.Migration
import androidx.sqlite.db.SupportSQLiteDatabase

@Database(
    entities = [
        ItemEntity::class,
        ItemFtsEntity::class,
        CollectionEntity::class,
        TagEntity::class,
        WikiPageEntity::class,
        SyncMetaEntity::class,
        CaptureDraftEntity::class,
    ],
    version = 3,
    exportSchema = true,
)
abstract class GuiZhiDatabase : RoomDatabase() {
    abstract fun dao(): GuiZhiDao

    companion object {
        const val DB_NAME = "guizhi_offline.db"

        val MIGRATION_1_2 = object : Migration(1, 2) {
            override fun migrate(db: SupportSQLiteDatabase) {
                db.execSQL(
                    """
                    CREATE TABLE IF NOT EXISTS `capture_drafts` (
                        `id` TEXT NOT NULL,
                        `rawText` TEXT NOT NULL,
                        `collectionId` TEXT NOT NULL,
                        `lastError` TEXT NOT NULL,
                        `createdAt` INTEGER NOT NULL,
                        `updatedAt` INTEGER NOT NULL,
                        PRIMARY KEY(`id`)
                    )
                    """.trimIndent(),
                )
            }
        }

        val MIGRATION_2_3 = object : Migration(2, 3) {
            override fun migrate(db: SupportSQLiteDatabase) {
                db.execSQL("ALTER TABLE `knowledge_items` ADD COLUMN `previewExcerpt` TEXT NOT NULL DEFAULT ''")
                db.execSQL("ALTER TABLE `wiki_pages` ADD COLUMN `previewExcerpt` TEXT NOT NULL DEFAULT ''")
                db.execSQL("ALTER TABLE `wiki_pages` ADD COLUMN `sourceItemCount` INTEGER NOT NULL DEFAULT 0")
                // 为历史存量离线数据补齐初始轻量摘要，无需用户清空重拉即可立即生效
                db.execSQL(
                    """
                    UPDATE `knowledge_items`
                    SET `previewExcerpt` = TRIM(SUBSTR(
                        COALESCE(NULLIF(TRIM(`summary`), ''), NULLIF(TRIM(`content`), ''), COALESCE(`transcript`, '')),
                        1,
                        160
                    ))
                    WHERE TRIM(`userNote`) = '' AND `previewExcerpt` = ''
                    """.trimIndent(),
                )
                db.execSQL(
                    """
                    UPDATE `wiki_pages`
                    SET `previewExcerpt` = TRIM(SUBSTR(COALESCE(NULLIF(TRIM(`summary`), ''), `body`), 1, 160))
                    WHERE `previewExcerpt` = ''
                    """.trimIndent(),
                )
            }
        }

        fun create(context: Context): GuiZhiDatabase = Room.databaseBuilder(
            context.applicationContext,
            GuiZhiDatabase::class.java,
            DB_NAME,
        )
            .addMigrations(MIGRATION_1_2, MIGRATION_2_3)
            .fallbackToDestructiveMigration(dropAllTables = true)
            .build()
    }
}
