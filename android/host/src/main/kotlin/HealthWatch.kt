package ai.bizino.camera.host

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.BatteryManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import org.json.JSONArray
import org.json.JSONObject

/** Pin và nhiệt độ đo được, cùng kết luận từ đó. */
data class Health(
    val level: Int, val plugged: Boolean,
    /** Nhiệt độ viên pin. null khi máy không cho biết hoặc đã tháo pin: trạm và máy xem gọi số này là "Pin". */
    val celsius: Double?,
    val heat: Heat, val power: PowerRules.Trouble,
    /** Nhiệt độ bo mạch, chỉ có khi đã tháo pin. */
    val board: Double? = null,
) {
    /** Dạng trạm nhận (hub.PhoneHealth). */
    fun json(): String = JSONObject().put("battery", level).put("plugged", plugged).put("temperature", celsius ?: 0.0).put("problems", JSONArray().apply {
        if (heat == Heat.HOT) put("hot")
        if (heat == Heat.TOO_HOT) put("too_hot")
        if (power.unplugged) put("unplugged")
        if (power.low) put("low_battery")
    }).toString()
}

/** Đo pin và nhiệt độ, chạy trên luồng giao diện. Dịch vụ quay giữ máy thức nên nhịp đo không bị đứng. */
class HealthWatch(private val context: Context, private val noBattery: () -> Boolean, private val measured: (Health) -> Unit) {
    private companion object {
        const val EVERY = 20_000L
    }

    private val main = Handler(Looper.getMainLooper())
    private val phone = context.getSystemService(PowerManager::class.java)
    private val rules = PhoneRules()
    private val beat = object : Runnable {
        override fun run() {
            main.postDelayed(this, EVERY) // cắm rút, nguội dần đều tính theo thời gian nên phải đo cả khi không có gì đổi
            measure(null)
        }
    }
    private val changed = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) = measure(intent)
    }
    private val thermal = if (Build.VERSION.SDK_INT >= 29) PowerManager.OnThermalStatusChangedListener { measure(null) } else null

    fun start() {
        context.registerReceiver(changed, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        if (Build.VERSION.SDK_INT >= 29) phone.addThermalStatusListener(context.mainExecutor, thermal!!)
        beat.run()
    }

    fun stop() {
        main.removeCallbacks(beat)
        runCatching { context.unregisterReceiver(changed) }
        if (Build.VERSION.SDK_INT >= 29) runCatching { phone.removeThermalStatusListener(thermal!!) }
    }

    /** Đo lại ngay, không chờ nhịp sau. */
    fun again() = measure(null)

    private fun measure(news: Intent?) {
        val b = news ?: context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED)) ?: return
        val scale = b.getIntExtra(BatteryManager.EXTRA_SCALE, 100)
        val raw = b.getIntExtra(BatteryManager.EXTRA_LEVEL, -1)
        if (raw < 0 || scale <= 0) return
        val level = (raw * 100 / scale).coerceIn(0, 100)
        val plugged = b.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0
        // Android tính bằng phần mười độ; 0 là máy không đo được.
        val celsius = b.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, 0).takeIf { it != 0 }?.let { it / 10.0 }
        val now = SystemClock.elapsedRealtime()
        val status = if (Build.VERSION.SDK_INT >= 29) phone.currentThermalStatus else 0
        measured(rules.update(level, plugged, celsius, status, now, noBattery()))
    }
}
