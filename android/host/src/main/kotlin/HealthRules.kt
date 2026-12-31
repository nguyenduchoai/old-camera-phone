package ai.bizino.camera.host

/** Máy nóng tới đâu. HOT: giảm chất lượng, tắt đèn. TOO_HOT: tạm dừng quay cho nguội. */
enum class Heat { OK, HOT, TOO_HOT }

/** Từ [hot] thì giảm hình, từ [tooHot] thì dừng quay; phải mát dưới [cool] mới được trở lại như cũ. */
enum class Limits(val hot: Double, val tooHot: Double, val cool: Double) { BATTERY(43.0, 48.0, 40.0), BOARD(50.0, 60.0, 47.0) }

/** Quyết định mức nóng từ nhiệt độ pin và mức nhiệt Android báo (PowerManager.THERMAL_STATUS_*). */
class HeatRules {
    private companion object {
        const val SEVERE = 3
        const val COOLING = 5 * 60_000L
    }

    private var heat = Heat.OK
    private var coolSince: Long? = null

    /** [celsius] là null khi máy không cho biết; [now] tính bằng mili giây. */
    fun update(celsius: Double?, thermal: Int, now: Long, limits: Limits = Limits.BATTERY): Heat {
        val c = celsius?.takeIf { it in -30.0..100.0 } // cảm biến hỏng trả số vô nghĩa: chỉ còn tin Android
        val battery = if (c == null || c < limits.hot) Heat.OK else if (c < limits.tooHot) Heat.HOT else Heat.TOO_HOT
        val phone = if (thermal < SEVERE) Heat.OK else if (thermal == SEVERE) Heat.HOT else Heat.TOO_HOT
        val measured = maxOf(battery, phone)
        // Nóng lên thì làm ngay; nguội đi thì xuống từng nấc, mỗi nấc phải mát đủ lâu.
        // Giảm việc là máy nguội liền, trả lại việc sớm quá thì cứ bật tắt mãi.
        val enough = c == null || c < if (heat == Heat.TOO_HOT) limits.hot else limits.cool
        if (measured >= heat) heat = measured
        if (measured >= heat || !enough) {
            coolSince = null
            return heat
        }
        val since = coolSince ?: now.also { coolSince = it }
        if (now - since >= COOLING) {
            heat = Heat.entries[heat.ordinal - 1]
            coolSince = null
        }
        return heat
    }
}

/** Máy ảnh phải chạy thế nào. */
data class Plan(val capture: Boolean, val quality: Quality, val torch: Boolean)

/** Ghép ý người dùng với mức nóng. Không đổi ý người dùng đã chọn, để nguội là trở lại đúng như cũ. */
fun plan(wanted: Plan, heat: Heat): Plan = when (heat) {
    Heat.OK -> wanted
    Heat.HOT -> wanted.copy(quality = Quality.LOW, torch = false)
    Heat.TOO_HOT -> Plan(capture = false, quality = Quality.LOW, torch = false)
}

/** Quyết định lúc nào thì báo mất sạc và sắp hết pin. */
class PowerRules {
    data class Trouble(val unplugged: Boolean = false, val low: Boolean = false)

    private companion object {
        const val LOOSE = 60_000L // ổ cắm lỏng, điện nháy thì chưa tính
        const val LOW = 20
        const val ENOUGH = 30
    }

    private var charged = false // đã từng cắm sạc từ lúc app chạy
    private var unpluggedAt: Long? = null
    private var low = false

    fun update(level: Int, plugged: Boolean, now: Long): Trouble {
        if (plugged) {
            charged = true
            unpluggedAt = null
        } else if (charged && unpluggedAt == null) unpluggedAt = now
        low = level <= LOW || low && level < ENOUGH
        return Trouble(unpluggedAt.let { it != null && now - it >= LOOSE }, low)
    }
}

/** Kết luận tình trạng máy từ các số đo. Máy đã tháo pin thì những số Android gọi là "pin" không còn là của viên pin nào. */
class PhoneRules {
    private val heat = HeatRules()
    private val power = PowerRules()

    fun update(level: Int, plugged: Boolean, celsius: Double?, thermal: Int, now: Long, noBattery: Boolean = false): Health {
        val c = celsius?.takeIf { it in -30.0..100.0 }
        val h = heat.update(c, thermal, now, if (noBattery) Limits.BOARD else Limits.BATTERY)
        val p = power.update(level, plugged, now)
        return if (noBattery) Health(level, plugged, null, h, PowerRules.Trouble(), c) else Health(level, plugged, c, h, p)
    }
}
