package ai.bizino.camera.host

import kotlin.math.abs
import kotlin.math.min
import kotlin.math.roundToInt

/**
 * Bắt chuyển động trên ảnh xám thu nhỏ. Cùng thuật toán và thông số với hub/web/chuyen-dong.js:
 * sửa một bên thì sửa cả bên kia, để camera web và camera app báo giống nhau.
 */
class MotionDetector {
    companion object {
        const val WIDTH = 96
        const val HEIGHT = 54
        private const val PIXEL_DELTA = 25f
        private const val LEARN_RATE = 0.02f
        private const val SETTLE_MS = 2_000L
        private const val COOLDOWN_MS = 30_000L
    }

    private var background: FloatArray? = null
    private var settledAt = 0L
    private var streak = 0
    private var lastAlert: Long? = null
    private var sensitivity = Sensitivity.MEDIUM
    private var ignored: BooleanArray? = null
    private var watched = 0 // số điểm còn canh khi có vùng bỏ qua

    /** Đổi độ nhạy và những điểm ảnh không cần canh (true là bỏ qua; null là canh cả khung). */
    fun configure(sensitivity: Sensitivity, ignored: BooleanArray?) {
        this.sensitivity = sensitivity
        this.ignored = ignored
        watched = ignored?.count { !it } ?: 0
        streak = 0
    }

    /** Nhận một khung ảnh xám và giờ tính bằng mili giây, trả true đúng lúc cần ghi một sự kiện. */
    fun check(gray: IntArray, now: Long): Boolean {
        val bg = background
        if (bg == null) settledAt = now + SETTLE_MS
        if (bg == null || now < settledAt) {
            background = FloatArray(gray.size) { gray[it].toFloat() }
            return false
        }
        val skip = ignored
        val shift = lightShift(gray, bg)
        var changed = 0
        for (i in gray.indices) {
            var expected = (bg[i] + shift).coerceIn(0f, 255f)
            // Điểm cháy sáng hay tối đen không đổi đều theo phần còn lại khi ánh sáng đổi.
            if (shift < 0 && bg[i] > 250 && gray[i] > expected || shift > 0 && bg[i] < 5 && gray[i] < expected) expected = gray[i].toFloat()
            val diff = gray[i] - expected
            if (skip?.get(i) != true && abs(diff) > PIXEL_DELTA) changed++
            // Vùng bỏ qua vẫn học nền: bỏ vùng đi thì xe đã đậu sẵn ở đó không bị coi là vừa tới.
            bg[i] = expected + diff * LEARN_RATE
        }
        // Chỉ canh một góc nhỏ thì cả góc đó đổi cũng không tới mức chung, nên lấy một phần tư chỗ còn canh.
        val enough = min(gray.size * sensitivity.areaRatio, if (skip != null) watched / 4.0 else Double.MAX_VALUE)
        streak = if (changed >= enough) streak + 1 else 0
        if (streak < sensitivity.frames || lastAlert?.let { now - it < COOLDOWN_MS } == true) return false
        lastAlert = now
        return true
    }

    /** Quên cảnh cũ: gọi khi đổi ống kính, đèn, phóng to hoặc quay tiếp. Vẫn giữ thời gian nghỉ. */
    fun reset() {
        background = null
        streak = 0
    }

    /**
     * Có vùng bỏ qua thì tính riêng phần còn canh, vì tivi trong vùng đó chớp không được làm lệch phần kia.
     * Nhưng cả khung cũng phải lệch theo: người đứng chật góc còn canh không phải là đèn vừa bật.
     */
    private fun lightShift(gray: IntArray, bg: FloatArray): Int {
        val all = median(gray, bg, null, gray.size)
        val skip = ignored ?: return all
        val own = median(gray, bg, skip, watched)
        return if (all * own > 0 && abs(all) * 2 >= abs(own)) own else 0
    }

    private fun median(gray: IntArray, bg: FloatArray, skip: BooleanArray?, size: Int): Int {
        val count = IntArray(511)
        for (i in gray.indices) if (skip?.get(i) != true) count[(gray[i] - bg[i]).roundToInt() + 255]++
        var seen = 0
        var k = 0
        while (true) {
            seen += count[k]
            if (seen > size / 2) return k - 255
            k++
        }
    }
}
