package ai.bizino.camera.common

import android.content.ContentUris
import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Build
import android.provider.MediaStore
import android.provider.MediaStore.MediaColumns
import android.provider.MediaStore.Video.Media
import android.util.Log
import androidx.annotation.ChecksSdkIntAtLeast
import androidx.annotation.RequiresApi
import java.io.File
import java.io.IOException

/** Máy cũ hơn thì phải xin quyền đọc ghi cả bộ nhớ mới cất được vào thư viện ảnh. */
@ChecksSdkIntAtLeast(api = 29)
fun canSaveClips() = Build.VERSION.SDK_INT >= 29

/**
 * Album [name] trong thư viện ảnh của máy, chỉ chứa những đoạn app tự lưu. Nằm ở đó thì Google Photos hay app sao lưu khác thấy được.
 * App chỉ nhìn thấy tệp do chính nó tạo, nên không thể xoá nhầm ảnh và video khác.
 */
@RequiresApi(29)
class ClipAlbum(context: Context, name: String) {
    private val media = context.contentResolver
    private val cache = context.cacheDir
    private val volume = Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
    private val path = "Movies/$name/"
    private val mine = "${MediaColumns.RELATIVE_PATH} = ? AND ${MediaColumns.OWNER_PACKAGE_NAME} = ?"
    private val me = arrayOf(path, context.packageName)

    private class Item(val uri: Uri, val kept: Kept)

    private fun items(): List<Item> = media.query(volume, arrayOf(MediaColumns._ID, MediaColumns.DISPLAY_NAME, MediaColumns.DATE_TAKEN, MediaColumns.SIZE, MediaColumns.DATE_ADDED), mine, me, null)?.use { c ->
        List(c.count) {
            c.moveToNext()
            Item(ContentUris.withAppendedId(volume, c.getLong(0)), Kept(c.getString(1), if (c.isNull(2)) c.getLong(4) * 1000 else c.getLong(2), c.getLong(3)))
        }
    }.orEmpty()

    fun kept(): List<Kept> = items().map { it.kept }

    /** Cất [length] byte đầu của [file], một tệp MP4 do trạm cắt ra. [at] là giờ có chuyển động. */
    fun add(name: String, file: File, length: Long, at: Long) {
        val plain = File(cache, name)
        try {
            val done = runCatching { plainMp4(file, length, plain, at) }.onFailure { Log.w("album", "giữ nguyên dạng trạm gửi", it) }.isSuccess
            if (done) put(name, plain, plain.length(), at) else put(name, file, length, at)
        } finally {
            plain.delete()
        }
    }

    /** Đã có đoạn cùng tên từ lần chép trước thì chỉ giữ bản dài hơn. */
    private fun put(name: String, file: File, length: Long, at: Long) {
        val old = items().filter { it.kept.name == name }
        if (old.any { it.kept.bytes >= length }) return
        val v = ContentValues().apply {
            put(MediaColumns.DISPLAY_NAME, name)
            put(MediaColumns.MIME_TYPE, "video/mp4")
            put(MediaColumns.RELATIVE_PATH, path)
            put(MediaColumns.DATE_TAKEN, at)
            put(MediaColumns.IS_PENDING, 1)
        }
        val uri = media.insert(volume, v) ?: throw IOException("thư viện ảnh không nhận tệp")
        try {
            media.openOutputStream(uri)!!.use { out ->
                file.inputStream().use { s ->
                    val b = ByteArray(32 shl 10)
                    var left = length
                    while (left > 0) {
                        val n = s.read(b, 0, minOf(left, b.size.toLong()).toInt())
                        if (n < 0) throw IOException("tệp ngắn hơn lúc đo")
                        out.write(b, 0, n)
                        left -= n
                    }
                }
            }
            old.forEach { media.delete(it.uri, null, null) }
            media.update(uri, ContentValues().apply {
                put(MediaColumns.DISPLAY_NAME, name) // lúc bản cũ còn đó thì hệ thống đã tự thêm số vào tên
                put(MediaColumns.DATE_TAKEN, at)
                put(MediaColumns.IS_PENDING, 0)
            }, null, null)
        } catch (e: Exception) {
            media.delete(uri, null, null)
            throw e
        }
    }

    fun trim(limit: Long) {
        val all = items()
        val gone = tooMany(all.map { it.kept }, limit).toSet()
        all.filter { it.kept in gone }.forEach { media.delete(it.uri, null, null) }
    }
}
