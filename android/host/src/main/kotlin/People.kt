package ai.bizino.camera.host

import ai.bizino.camera.person.PersonFinder
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Log
import androidx.lifecycle.LiveData
import androidx.lifecycle.MutableLiveData
import kotlin.concurrent.thread

/** Giữ mô hình nhận người cho Host. Mọi việc chạm vào mô hình đều đi qua [turns], mỗi lúc một việc. */
class People(private val context: Context) {
    enum class State { OFF, OPENING, NPU, CPU, FAILED }

    companion object {
        private val live = MutableLiveData(State.OFF)
        val state: LiveData<State> get() = live
        private const val RETRY = 500L
        private const val TRIES = 60
    }

    private val turns = Turns()
    @Volatile private var wanted = false
    private var finder: PersonFinder? = null
    private var broken = false

    /** Mở sẵn mô hình; mất hơn một giây nên không chờ. Lúc chưa xong thì [score] trả null. */
    fun open() {
        if (wanted) return
        live.postValue(State.OPENING)
        change(true)
    }

    fun close() {
        if (!wanted) return
        live.postValue(State.OFF)
        change(false)
    }

    fun score(picture: Bitmap): Float? = turns.own { find(picture) }

    /** Nhận người trong ảnh JPEG của máy khác; null khi không nhận được. */
    fun scoreFor(jpeg: ByteArray): Float? {
        val picture = BitmapFactory.decodeByteArray(jpeg, 0, jpeg.size) ?: return null
        return turns.guest { find(picture) }
    }

    private fun find(picture: Bitmap) = finder?.runCatching { score(picture) }?.onFailure { Log.e("People", "nhận người", it) }?.getOrNull()

    /** Gạt công tắc liên tiếp thì việc sau có thể tới lúc việc trước còn dở: thử lại tới khi mô hình đúng ý sau cùng. */
    private fun change(on: Boolean) {
        wanted = on
        thread {
            repeat(TRIES) {
                if (turns.own(::settle) != null) return@thread
                Thread.sleep(RETRY)
            }
        }
    }

    private fun settle() {
        if (!wanted) {
            finder?.close()
            finder = null
            broken = false
        } else if (finder == null && !broken) {
            runCatching { PersonFinder.open(context) }.onSuccess { finder = it }.onFailure {
                broken = true
                Log.e("People", "mở mô hình nhận người", it)
            }
        }
        val state = finder.let { if (!wanted) State.OFF else if (it == null) State.FAILED else if (it.onNpu) State.NPU else State.CPU }
        live.postValue(state)
    }
}
