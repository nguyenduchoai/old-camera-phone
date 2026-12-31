package ai.bizino.camera.host

import ai.bizino.camera.mobile.Screen
import android.accessibilityservice.AccessibilityService
import android.accessibilityservice.GestureDescription
import android.accessibilityservice.InputMethod
import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Path
import android.graphics.Point
import android.hardware.display.DisplayManager
import android.os.Build
import android.os.PowerManager
import android.os.SystemClock
import android.view.Display
import android.view.KeyEvent
import android.view.accessibility.AccessibilityEvent
import androidx.annotation.RequiresApi
import androidx.lifecycle.MutableLiveData
import java.io.ByteArrayOutputStream
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ExecutionException
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import kotlin.math.max

/**
 * Chụp màn hình và làm thao tác thay ngón tay, qua quyền Trợ năng. Android giữ dịch vụ này chạy khi
 * quyền còn bật, nhưng nó không làm gì nếu công tắc trong app Host đang tắt.
 */
@SuppressLint("NewApi") // supported chặn từ công tắc; máy cũ hơn Android 11 không mở được cửa
class ScreenService : AccessibilityService(), Screen {
    companion object {
        val gate = ScreenGate()
        /** Ai đang vào màn hình; rỗng là không có ai. */
        val watcher = MutableLiveData("")
        /** Báo mỗi khi một trong hai khoá đổi. */
        val changed = MutableLiveData<Unit>()
        var running: ScreenService? = null
            private set
        /** Android 11 mới cho app chụp màn hình qua quyền Trợ năng. */
        val supported = Build.VERSION.SDK_INT >= 30
        private const val CHANNEL = "screen"
        private const val NOTE = 2
        private const val LONG_SIDE = 1600
        private const val QUALITY = 60

        /** Không ai được vào màn hình trong im lặng: thông báo bị tắt thì cũng không cho vào. */
        fun canTell(s: Context): Boolean {
            val m = s.getSystemService(NotificationManager::class.java)
            m.createNotificationChannel(NotificationChannel(CHANNEL, "Có người vào màn hình", NotificationManager.IMPORTANCE_DEFAULT).apply { setSound(null, null) })
            return m.areNotificationsEnabled() && m.getNotificationChannel(CHANNEL).importance != NotificationManager.IMPORTANCE_NONE
        }
    }

    private val pace = ScreenPace()
    private val displays by lazy { getSystemService(DisplayManager::class.java) }
    private var bright: PowerManager.WakeLock? = null

    @Volatile private var visitor = ""

    /** Màn hình của ảnh vừa gửi đi. Thao tác phải rơi đúng màn đó: khi cắm DeX, máy có hai màn riêng. */
    @Volatile private var shown = Display.DEFAULT_DISPLAY

    override fun onServiceConnected() {
        gate.wanted = Settings(this).screen
        gate.granted = supported
        running = this
        changed.postValue(Unit)
    }

    override fun onUnbind(intent: Intent?): Boolean {
        gate.granted = false
        running = null
        watching("")
        changed.postValue(Unit)
        return super.onUnbind(intent)
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) = Unit
    override fun onInterrupt() = Unit

    // ---- trạm gọi vào, từ luồng của Go ----

    override fun capture(): ByteArray {
        allowed()
        val display = pick()
        if (display.state == Display.STATE_OFF) throw Refused("Màn hình điện thoại đang tắt. Bấm Bật màn để xem")
        val shot = CompletableFuture<ScreenshotResult>()
        Thread.sleep(pace.next(SystemClock.elapsedRealtime()))
        takeScreenshot(display.displayId, { it.run() }, object : TakeScreenshotCallback {
            override fun onSuccess(r: ScreenshotResult) {
                if (!shot.complete(r)) r.hardwareBuffer.close()
            }

            override fun onFailure(code: Int) {
                shot.completeExceptionally(Refused("Điện thoại không chụp được màn hình (mã $code)"))
            }
        })
        val r = await(shot, 3000)
        shown = display.displayId
        return r.hardwareBuffer.use { b ->
            val hard = Bitmap.wrapHardwareBuffer(b, r.colorSpace) ?: throw Refused("Điện thoại không đọc được ảnh màn hình")
            jpeg(hard)
        }
    }

    override fun input(action: String, x: Double, y: Double, x2: Double, y2: Double, ms: Long, key: String, text: String) {
        allowed()
        when (action) {
            "tap" -> stroke(x, y, x, y, 60)
            "hold" -> stroke(x, y, x, y, 800)
            "swipe" -> stroke(x, y, x2, y2, ms)
            "key" -> press(key)
            "text" -> type(text)
            else -> throw Refused("App Host chưa biết thao tác này")
        }
    }

    override fun watching(login: String) {
        visitor = login
        if (login.isEmpty()) getSystemService(NotificationManager::class.java).cancel(NOTE) else tell()
        keepBright(login.isNotEmpty())
        watcher.postValue(login)
    }

    // ----

    /** Hiện lại nếu thông báo không còn: từ Android 14, thông báo loại này vẫn bị gạt đi được. */
    private fun tell() {
        val m = getSystemService(NotificationManager::class.java)
        if (canTell(this) && m.activeNotifications.none { it.id == NOTE }) m.notify(NOTE, note(visitor))
    }

    private fun allowed() {
        if (!gate.open) throw Refused("Điện thoại đã tắt cho điều khiển màn hình")
        if (!canTell(this)) throw Refused("Thông báo của Camera Host đang bị tắt trên điện thoại cũ nên không cho vào màn hình. Bật lại thông báo rồi thử lại")
        tell()
    }

    /** Màn hình đang được dùng: có DeX thì thường là màn DeX, rút DeX ra thì là màn của máy. */
    private fun pick(): Display {
        val all = windowsOnAllDisplays
        for (i in 0 until all.size()) {
            if (all.valueAt(i).any { it.isFocused }) displays.getDisplay(all.keyAt(i))?.let { return it }
        }
        return displays.getDisplay(shown) ?: displays.getDisplay(Display.DEFAULT_DISPLAY)
    }

    private fun jpeg(hard: Bitmap): ByteArray {
        val full = hard.copy(Bitmap.Config.ARGB_8888, false)
        hard.recycle()
        val scale = LONG_SIDE.toFloat() / max(full.width, full.height)
        val image = if (scale < 1) Bitmap.createScaledBitmap(full, (full.width * scale).toInt(), (full.height * scale).toInt(), true) else full
        val out = ByteArrayOutputStream(200_000)
        image.compress(Bitmap.CompressFormat.JPEG, QUALITY, out)
        if (image !== full) image.recycle()
        full.recycle()
        return out.toByteArray()
    }

    private fun stroke(x: Double, y: Double, x2: Double, y2: Double, ms: Long) {
        val display = displays.getDisplay(shown) ?: throw Refused("Màn hình vừa xem không còn nữa")
        @Suppress("DEPRECATION")
        val size = Point().also(display::getRealSize)
        val path = Path().apply {
            moveTo(pixel(x, size.x), pixel(y, size.y))
            if (x != x2 || y != y2) lineTo(pixel(x2, size.x), pixel(y2, size.y))
        }
        val g = GestureDescription.Builder().setDisplayId(shown).addStroke(GestureDescription.StrokeDescription(path, 0, ms)).build()
        val done = CompletableFuture<Unit>()
        val sent = dispatchGesture(g, object : GestureResultCallback() {
            override fun onCompleted(d: GestureDescription?) { done.complete(Unit) }
            override fun onCancelled(d: GestureDescription?) { done.completeExceptionally(Refused("Thao tác bị huỷ giữa chừng, có thể vì có người đang chạm vào điện thoại")) }
        }, null)
        if (!sent) throw Refused("Điện thoại không nhận thao tác này")
        await(done, ms + 2000)
    }

    private fun press(key: String) {
        val ok = when (key) {
            "back" -> performGlobalAction(GLOBAL_ACTION_BACK)
            "home" -> performGlobalAction(GLOBAL_ACTION_HOME)
            "recents" -> performGlobalAction(GLOBAL_ACTION_RECENTS)
            "lock" -> performGlobalAction(GLOBAL_ACTION_LOCK_SCREEN)
            "wake" -> wake()
            "enter" -> typeKey(KeyEvent.KEYCODE_ENTER)
            "delete" -> typeKey(KeyEvent.KEYCODE_DEL)
            else -> throw Refused("App Host chưa biết phím này")
        }
        if (!ok) throw Refused("Điện thoại không nhận phím này")
    }

    private fun type(text: String) = field().commitText(text, 1, null)

    private fun typeKey(code: Int): Boolean {
        val f = field()
        f.sendKeyEvent(KeyEvent(KeyEvent.ACTION_DOWN, code))
        f.sendKeyEvent(KeyEvent(KeyEvent.ACTION_UP, code))
        return true
    }

    private fun field(): InputMethod.AccessibilityInputConnection {
        if (Build.VERSION.SDK_INT < 33) throw Refused("Gõ chữ từ xa cần điện thoại cũ chạy Android 13 trở lên")
        return typing() ?: throw Refused("Chưa có ô nhập nào đang mở. Chạm vào ô cần gõ trước")
    }

    @RequiresApi(33)
    private fun typing() = inputMethod?.takeIf { it.currentInputStarted }?.currentInputConnection

    // ---- đèn màn hình ----

    @Suppress("DEPRECATION")
    private fun wake(): Boolean {
        // Android không có lệnh bật màn cho app; khoá sáng kiểu cũ là cách duy nhất còn dùng được.
        getSystemService(PowerManager::class.java)
            .newWakeLock(PowerManager.SCREEN_BRIGHT_WAKE_LOCK or PowerManager.ACQUIRE_CAUSES_WAKEUP, "camera:wake").acquire(3000)
        return true
    }

    /** Giữ màn sáng khi đang có người xem, không thì màn tự tắt giữa chừng. */
    @Suppress("DEPRECATION", "WakelockTimeout")
    @Synchronized private fun keepBright(on: Boolean) {
        if (on == (bright != null)) return
        if (on) {
            bright = getSystemService(PowerManager::class.java).newWakeLock(PowerManager.SCREEN_DIM_WAKE_LOCK, "camera:screen").apply { acquire() }
        } else {
            bright?.release()
            bright = null
        }
    }

    // ----

    private fun note(login: String): Notification {
        val open = PendingIntent.getActivity(this, 2, Intent(this, HostActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.ic_note).setContentTitle("Đang có người vào màn hình này")
            .setContentText("$login đang xem và chạm được. Bấm để mở Camera Host và tắt.").setContentIntent(open).setOngoing(true).setOnlyAlertOnce(true).build()
    }

    private fun <T> await(f: CompletableFuture<T>, ms: Long): T = try {
        f.get(ms, TimeUnit.MILLISECONDS)
    } catch (e: ExecutionException) {
        throw e.cause as Exception
    } catch (e: TimeoutException) {
        f.cancel(false)
        throw Refused("Màn hình điện thoại không trả lời")
    }
}
