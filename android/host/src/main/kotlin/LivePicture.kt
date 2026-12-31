package ai.bizino.camera.host

import android.media.MediaCodec
import android.media.MediaFormat
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import android.util.Size
import android.view.Surface
import java.nio.ByteBuffer
import java.util.concurrent.atomic.AtomicInteger

/** Các loại khối H.264 có trong một khung, theo thứ tự. */
fun nalTypes(data: ByteArray): List<Int> = buildList {
    var i = 0
    while (i + 3 < data.size) {
        if (data[i].toInt() == 0 && data[i + 1].toInt() == 0 && data[i + 2].toInt() == 1) {
            add(data[i + 3].toInt() and 31)
            i += 3
        } else i++
        if (lastOrNull().let { it == 1 || it == 5 }) break // phần còn lại là hình, quét tiếp chỉ tốn máy
    }
}

/** Phần khai báo (SPS, PPS) đứng trước hình trong một khung; null nếu khung không mang theo. */
fun declaration(data: ByteArray): ByteArray? {
    if (7 !in nalTypes(data)) return null
    var i = 0
    while (i + 3 < data.size) {
        if (data[i].toInt() == 0 && data[i + 1].toInt() == 0 && data[i + 2].toInt() == 1) {
            if ((data[i + 3].toInt() and 31).let { it == 1 || it == 5 }) return data.copyOf(if (i > 0 && data[i - 1].toInt() == 0) i - 1 else i)
            i += 3
        } else i++
    }
    return data
}

/**
 * Hiện hình H.264 lên một mặt vẽ. Camera của máy này thì mở nén chính luồng đang ghi: hình đúng chất lượng đang lưu,
 * và bật tắt màn xem không phải mở lại máy ảnh giữa lúc quay. Máy khác thì mở nén luồng nhận qua mạng.
 */
class LivePicture(private val surface: Surface, private val needKey: () -> Unit, private val onSize: (Size) -> Unit, private val onFail: () -> Unit) {
    private val thread = HandlerThread("hien-hinh").apply { start() }
    private val handler = Handler(thread.looper)
    private val waiting = AtomicInteger()
    private val info = MediaCodec.BufferInfo()
    private var codec: MediaCodec? = null
    private var head: ByteArray? = null
    private var needsKey = true
    private var fails = 0
    @Volatile private var dropped = false

    /** Gọi từ luồng nén, nên không bao giờ chờ: hiện không kịp thì bỏ khung chứ không làm chậm việc ghi. */
    fun frame(data: ByteArray, micros: Long) {
        if (waiting.get() > MOST_WAITING) {
            dropped = true
            return
        }
        waiting.incrementAndGet()
        val posted = handler.post {
            waiting.decrementAndGet()
            try {
                show(data, micros)
            } catch (e: Exception) {
                Log.w("LivePicture", "bộ mở nén hỏng", e)
                close()
                if (++fails >= 3) onFail() else head?.let { runCatching { open(it); askKey() } }
            }
        }
        if (!posted) waiting.decrementAndGet()
    }

    private fun show(data: ByteArray, micros: Long) {
        val types = nalTypes(data)
        // Bộ nén của máy này đưa khai báo riêng một lần; máy khác gửi kèm trong từng khung đầy đủ.
        if (7 in types) {
            val start = declaration(data)!!
            if (codec == null || !start.contentEquals(head)) open(start)
            if (5 !in types) return askKey()
        }
        val c = codec ?: return
        if (dropped) {
            dropped = false
            askKey()
        }
        if (needsKey && 5 !in types) return
        val i = c.dequeueInputBuffer(20_000)
        if (i < 0) return askKey()
        needsKey = false
        c.getInputBuffer(i)!!.apply { clear(); put(data) }
        c.queueInputBuffer(i, 0, data.size, micros, 0)
        draw(c)
    }

    private fun draw(c: MediaCodec) {
        while (true) {
            val o = c.dequeueOutputBuffer(info, 0)
            if (o >= 0) {
                c.releaseOutputBuffer(o, true)
                fails = 0
            } else if (o == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) onSize(sizeOf(c.outputFormat))
            else return
        }
    }

    private fun sizeOf(f: MediaFormat) =
        if (f.containsKey("crop-right")) Size(f.getInteger("crop-right") - f.getInteger("crop-left") + 1, f.getInteger("crop-bottom") - f.getInteger("crop-top") + 1)
        else Size(f.getInteger(MediaFormat.KEY_WIDTH), f.getInteger(MediaFormat.KEY_HEIGHT))

    private fun askKey() {
        needsKey = true
        needKey()
    }

    private fun open(start: ByteArray) {
        close()
        head = start
        // Cỡ khai ở đây chỉ là dự kiến, cỡ thật nằm trong phần mở đầu của luồng hình.
        val f = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, Quality.HIGH.width, Quality.HIGH.height)
        f.setByteBuffer("csd-0", ByteBuffer.wrap(start))
        if (android.os.Build.VERSION.SDK_INT >= 30) f.setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
        codec = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC).also { it.configure(f, surface, null, 0); it.start() }
        needsKey = true
    }

    private fun close() {
        codec?.run { runCatching { stop() }; release() }
        codec = null
    }

    /** Chờ bộ mở nén buông mặt vẽ rồi mới trả về, vì mặt vẽ sắp bị huỷ. */
    fun release() {
        handler.removeCallbacksAndMessages(null)
        handler.post(::close)
        thread.quitSafely()
        thread.join(1000)
    }

    private companion object {
        const val MOST_WAITING = 12
    }
}
