package ai.bizino.camera.host

import java.util.concurrent.Callable
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Quyết định chuyển động nào đáng ghi thành sự kiện khi chủ chỉ muốn báo lúc có người.
 * Ghi hình liên tục không đi qua đây.
 */
class PersonGate {
    private companion object {
        /** Bộ bắt chuyển động nghỉ ngần này sau mỗi lần báo. Phải nhìn suốt lúc đó, không thì sót người vào sau. */
        const val WATCH = 30_000L
        const val REST = 30_000L
        const val SURE = 0.4f
        /** Mô hình hay nhìn nhầm đúng một khung, nên phải thấy hai lần trong khoảng này. */
        const val TWICE = 1_000L
    }

    /** Chủ có bật "Chỉ báo khi thấy người" không. */
    @Volatile var on = false

    private var until: Long? = null
    private var seenAt: Long? = null
    private var toldAt: Long? = null

    /**
     * Gọi cho từng khung hình được nhìn tới. [moved] là khung này vừa có chuyển động đáng báo, [now] tính bằng mili giây.
     * [ask] nhận hình trên đúng khung này: điểm có người từ 0 tới 1, hoặc null khi không nhận được. Trả true đúng lúc cần ghi sự kiện.
     */
    fun look(moved: Boolean, now: Long, ask: () -> Float?): Boolean {
        if (!on) {
            until = null
            return moved
        }
        if (moved) until = now + WATCH
        if (until.let { it == null || now >= it } || toldAt.let { it != null && now - it < REST }) return false
        // Không nhận được hình thì báo luôn: thà thừa còn hơn sót.
        if (ask()?.let { certain(it, now) } == false) return false
        seenAt = null
        toldAt = now
        return true
    }

    private fun certain(score: Float, now: Long): Boolean {
        if (score < SURE) return false
        val before = seenAt
        seenAt = now
        return before != null && now - before <= TWICE
    }
}

/** Che những chỗ chủ không cần canh, để người đi trong đó không bị tính. [ignored] theo lưới của MotionDetector. */
fun erase(pixels: IntArray, width: Int, height: Int, ignored: BooleanArray?) {
    if (ignored == null) return
    val gray = 0xFF808080.toInt()
    for (i in pixels.indices) {
        val col = i % width * MotionDetector.WIDTH / width
        val row = i / width * MotionDetector.HEIGHT / height
        if (ignored[row * MotionDetector.WIDTH + col]) pixels[i] = gray
    }
}

/** Không để việc nhận hình treo kéo theo việc canh chuyển động: quá [limit] mili giây thì coi như không nhận được. */
class Patience(private val limit: Long) {
    private val worker = Executors.newSingleThreadExecutor { Thread(it, "nhan-nguoi").apply { isDaemon = true } }
    private val busy = AtomicBoolean()

    /** Việc trước còn dở thì trả null ngay, không xếp hàng: lúc tới lượt thì hình đã cũ. */
    fun <T> ask(work: () -> T): T? {
        if (!busy.compareAndSet(false, true)) return null
        val job = worker.submit(Callable { try { work() } finally { busy.set(false) } })
        return runCatching { job.get(limit, TimeUnit.MILLISECONDS) }.getOrNull()
    }
}
