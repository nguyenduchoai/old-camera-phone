package ai.bizino.camera.remote

import ai.bizino.camera.common.ClipAlbum
import android.content.Context
import android.net.Uri
import android.os.PowerManager
import android.util.Log
import androidx.annotation.RequiresApi
import androidx.core.content.edit
import androidx.lifecycle.LiveData
import androidx.lifecycle.MutableLiveData
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.time.Instant
import java.time.ZoneId
import kotlin.concurrent.thread

/** Vì sao chưa lưu được hình của từng Host, theo địa chỉ. */
object SavingProblems {
    private val all = HashMap<String, String>()
    private val live = MutableLiveData<Map<String, String>>(emptyMap())
    val state: LiveData<Map<String, String>> get() = live

    @Synchronized fun tell(host: String, problem: String?) {
        if (all[host] == problem) return
        if (problem == null) all.remove(host) else all[host] = problem
        live.postValue(all.toMap())
    }
}

/**
 * Tải đoạn hình có chuyển động về máy này, từng đoạn một. Máy camera bị lấy mất giữa chừng thì phần đã về vẫn được giữ.
 * [skip] cho biết vì sao lúc này không nên hỏi Host đó: PART là để sau, NOTHING là thôi hẳn, null là cứ lấy.
 */
@RequiresApi(29)
class ClipSaver(context: Context, private val skip: (host: String) -> Got?) {
    private companion object {
        const val LIMIT = 2L shl 30
        const val QUEUE = "queue"
        const val LONGEST = 5 * 60_000L // mạng chậm tới mấy thì cũng không giữ máy thức lâu hơn
        /** Dịch vụ tắt rồi bật lại ngay thì hai bộ lưu chồng nhau một lúc, mà chỗ chứa tạm chỉ có một. */
        val files = Any()
    }

    private val album = ClipAlbum(context, "Camera Remote")
    private val saved = context.getSharedPreferences("clips", Context.MODE_PRIVATE)
    private val queue = ClipQueue(saved.getString(QUEUE, null))
    private val folder = File(context.filesDir, "clips")
    private val wake = context.getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "camera:luu").apply { setReferenceCounted(false) }
    private val lock = Object()
    private var stopped = false
    @Volatile private var connection: HttpURLConnection? = null

    fun start() = thread(name = "luu-hinh") {
        synchronized(files, ::rescue)
        while (true) {
            val clip = synchronized(lock) {
                if (stopped) return@thread
                queue.take(System.currentTimeMillis()).also { if (it == null) lock.wait(if (queue.empty) 0 else 15_000) }
            } ?: continue
            wake.acquire(LONGEST)
            val got = try {
                skip(clip.host) ?: runCatching { synchronized(files) { fetch(clip) } }.onFailure { Log.w("luu", "chưa lấy được đoạn hình", it) }.getOrDefault(Got.PART)
            } finally {
                if (wake.isHeld) wake.release()
            }
            synchronized(lock) {
                if (stopped) return@thread // hàng chờ đã nhớ vẫn còn đoạn này
                queue.done(clip, got, System.currentTimeMillis())
                remember()
            }
        }
    }

    fun add(clips: List<Clip>) = synchronized(lock) {
        clips.forEach(queue::add)
        remember()
        lock.notifyAll()
    }

    /** Vừa có mạng, hoặc máy vừa thức: đồng hồ chờ đứng yên trong lúc máy ngủ. */
    fun nudge() = synchronized(lock) { lock.notifyAll() }

    fun stop() {
        synchronized(lock) {
            stopped = true
            lock.notifyAll()
        }
        thread { runCatching { connection?.disconnect() } }
    }

    private fun remember() {
        val text = queue.save()
        if (text != saved.getString(QUEUE, "")) saved.edit { putString(QUEUE, text) }
    }

    private fun fetch(clip: Clip): Got {
        val query = Uri.Builder().path("/api/clip").appendQueryParameter("camera", clip.cameraId)
            .appendQueryParameter("from", Instant.ofEpochMilli(clip.from).toString()).appendQueryParameter("to", Instant.ofEpochMilli(clip.to).toString()).build()
        val c = URL("${clip.host}$query").openConnection() as HttpURLConnection
        connection = c
        c.connectTimeout = 10_000
        c.readTimeout = 20_000
        c.instanceFollowRedirects = false
        try {
            when (c.responseCode) {
                200 -> Unit
                404 -> {
                    // Host cũ chưa có đường này thì máy chủ web tự trả câu tiếng Anh của nó.
                    val old = c.errorStream?.bufferedReader()?.use { it.readText() }?.startsWith("404 page not found") == true
                    SavingProblems.tell(clip.host, if (old) "Chưa tự lưu được hình: app Host là bản cũ, cần bản 0.6" else null)
                    return Got.NOTHING
                }
                403 -> return Got.NOTHING
                else -> return Got.PART
            }
            return receive(clip, c)
        } finally {
            connection = null
            c.disconnect()
        }
    }

    /** Ghi vào chỗ riêng của app trước: nếu app bị tắt ngang thì lần chạy sau [rescue] vẫn cứu được phần đã về. */
    private fun receive(clip: Clip, c: HttpURLConnection): Got {
        folder.mkdirs()
        val file = File(folder, clip.name(ZoneId.systemDefault()))
        val part = PlayablePart()
        var whole = false
        try {
            file.outputStream().use { out ->
                val b = ByteArray(32 shl 10)
                while (true) {
                    val n = try {
                        c.inputStream.read(b)
                    } catch (e: IOException) {
                        Log.w("luu", "đứt giữa chừng, giữ phần đã về", e)
                        break
                    }
                    if (n < 0) {
                        whole = true
                        break
                    }
                    out.write(b, 0, n)
                    part.feed(b, n)
                }
            }
        } catch (e: IOException) {
            SavingProblems.tell(clip.host, "Chưa tự lưu được hình: điện thoại này có thể đã đầy bộ nhớ")
            file.delete()
            throw e
        }
        if (part.length > 0) publish(file, part.length, clip.at)
        file.delete()
        SavingProblems.tell(clip.host, null)
        return if (whole) Got.ALL else Got.PART
    }

    private fun publish(file: File, length: Long, at: Long) {
        album.add(file.name, file, length, at)
        album.trim(LIMIT)
    }

    private fun rescue() {
        for (file in folder.listFiles().orEmpty()) runCatching {
            val part = PlayablePart()
            file.inputStream().use { s ->
                val b = ByteArray(32 shl 10)
                while (true) part.feed(b, s.read(b).also { if (it < 0) return@use })
            }
            // Giờ chuyển động chính xác đã mất cùng hàng chờ; giờ ghi tệp lệch không quá nửa phút.
            if (part.length > 0) publish(file, part.length, file.lastModified())
            file.delete()
        }.onFailure { Log.w("luu", "chưa cứu được ${file.name}", it) }
    }
}
