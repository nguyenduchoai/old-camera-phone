package ai.bizino.camera.host

import android.graphics.Bitmap
import java.io.ByteArrayOutputStream
import java.util.concurrent.TimeUnit
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock

/** Ai cần gì để nhận người. [onlyPeople]: chỉ ghi sự kiện khi thấy người. [model]: phải mở mô hình. [answers]: trả lời máy khác. */
data class Duties(val onlyPeople: Boolean, val model: Boolean, val answers: Boolean)

/**
 * [onlyPeople] là công tắc của chủ, [helped] là đang có máy khác nhận giúp, [helping] là đang nhận giúp máy khác.
 * Máy được giúp vẫn mở sẵn mô hình của mình, để máy giúp vừa mất là tự nhận được ngay.
 */
fun duties(onlyPeople: Boolean, helped: Boolean, helping: Boolean, heat: Heat): Duties {
    val filter = onlyPeople || helped
    return Duties(filter, model = filter || helping, answers = helping && heat == Heat.OK)
}

/** Máy yếu hỏi máy giúp trước, không được thì tự nhận. Chỉ gọi từ một luồng. */
class Advice {
    private companion object {
        /** Mỗi lần hỏi hụt mất gần nửa giây, nên hụt liền ngần này lần thì nghỉ hỏi một lúc. */
        const val FAILS = 3
        const val REST = 30_000L
    }

    private var fails = 0
    private var restUntil: Long? = null

    /** [helper] null là không có ai giúp. Trả null khi cả hai đều không nhận được. */
    fun score(now: Long, helper: (() -> Float?)?, own: () -> Float?): Float? {
        if (helper == null) { // chủ tắt rồi bật lại là muốn thử ngay
            fails = 0
            restUntil = null
            return own()
        }
        if (restUntil.let { it != null && now < it }) return own()
        restUntil = null
        val answer = runCatching(helper).getOrNull()
        if (answer != null) {
            fails = 0
            return answer
        }
        if (++fails >= FAILS) {
            fails = 0
            restUntil = now + REST
        }
        return own()
    }
}

/**
 * Một mô hình cho nhiều nơi cần. Camera của máy này luôn tới lượt trước máy khác: với nó, không nhận được
 * nghĩa là báo thừa một sự kiện, nên không được hụt chỉ vì máy khác đang hỏi.
 */
class Turns {
    private companion object {
        const val LIMIT = 1_000L
        /** Máy hỏi chỉ chờ 0,4 giây kể cả đường mạng; lâu hơn thì nó đã tự nhận rồi. */
        const val GUEST_WAIT = 300L
    }

    private val patience = Patience(LIMIT)
    private val lock = ReentrantLock()
    private val changed = lock.newCondition()
    private var taken = false
    private var ownWaiting = 0

    fun <T> own(work: () -> T): T? = take(LIMIT, own = true, work)

    /** Cho máy khác hỏi. Trả null khi không tới lượt kịp; khi đó [work] không bao giờ chạy nữa. */
    fun <T> guest(work: () -> T): T? = take(GUEST_WAIT, own = false, work)

    private fun <T> take(limit: Long, own: Boolean, work: () -> T): T? {
        if (!waitTurn(limit, own)) return null
        try {
            return patience.ask(work)
        } finally {
            lock.withLock {
                taken = false
                changed.signalAll()
            }
        }
    }

    private fun waitTurn(limit: Long, own: Boolean): Boolean = lock.withLock {
        var left = TimeUnit.MILLISECONDS.toNanos(limit)
        if (own) ownWaiting++
        try {
            while (taken || !own && ownWaiting > 0) {
                if (left <= 0) return false
                left = changed.awaitNanos(left)
            }
            taken = true
            return true
        } finally {
            if (own) {
                ownWaiting--
                changed.signalAll()
            }
        }
    }
}

/** Hình gửi sang máy giúp. */
fun jpeg(picture: Bitmap): ByteArray = ByteArrayOutputStream().also { picture.compress(Bitmap.CompressFormat.JPEG, 80, it) }.toByteArray()
