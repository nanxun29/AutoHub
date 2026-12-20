package dev.autohub.app

import android.content.Context
import androidx.room.Dao
import androidx.room.Database
import androidx.room.Entity
import androidx.room.PrimaryKey
import androidx.room.Query
import androidx.room.Room
import androidx.room.RoomDatabase
import androidx.room.Upsert
import org.json.JSONArray
import org.json.JSONObject

@Entity(tableName = "records")
data class Record(@PrimaryKey val key: String, val value: String)

@Dao
interface Records {
    @Query("SELECT value FROM records WHERE `key` = :key") suspend fun get(key: String): String?
    @Query("SELECT * FROM records WHERE `key` LIKE :prefix || '%' ORDER BY rowid") suspend fun list(prefix: String): List<Record>
    @Query("SELECT `key` FROM records WHERE `key` LIKE 'command:%' ORDER BY rowid DESC LIMIT 256 OFFSET :skip")
    suspend fun commandKeys(skip: Int): List<String>
    @Upsert suspend fun put(record: Record)
    @Query("DELETE FROM records WHERE `key` = :key") suspend fun remove(key: String)
}

@Database(entities = [Record::class], version = 1, exportSchema = false)
abstract class LocalDatabase : RoomDatabase() {
    abstract fun records(): Records
    companion object {
        fun create(context: Context) = Room.databaseBuilder(context, LocalDatabase::class.java, "autohub.db").build()
    }
}

internal fun JSONArray.objects(): List<JSONObject> = List(length(), ::getJSONObject)
internal fun JSONObject.items(): JSONArray = getJSONArray("items")
