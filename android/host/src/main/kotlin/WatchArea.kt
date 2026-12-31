package ai.bizino.camera.host

import org.json.JSONObject
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min

/** [areaRatio] là phần khung hình phải đổi, [frames] là số khung liên tiếp phải đổi. */
enum class Sensitivity(val id: String, val areaRatio: Double, val frames: Int) {
    LOW("low", 0.025, 3), MEDIUM("medium", 0.01, 2), HIGH("high", 0.004, 2)
}

/**
 * Độ nhạy và những ô không cần canh, do chủ đặt từ xa. Cùng cách chia ô và quy đổi với hub/web/vung.js:
 * sửa một bên thì sửa cả bên kia.
 */
data class WatchArea(val sensitivity: Sensitivity = Sensitivity.MEDIUM, val front: Boolean = false, val ignore: Set<Int> = emptySet()) {
    companion object {
        private const val COLS = 16
        private const val ROWS = 9

        /** Đọc thiết lập trạm gửi xuống; trạm đã kiểm nội dung. */
        fun of(o: JSONObject): WatchArea {
            val cells = o.getJSONArray("ignore")
            return WatchArea(Sensitivity.entries.first { it.id == o.getString("sensitivity") }, o.getString("lens") == "front", (0 until cells.length()).map(cells::getInt).toSet())
        }
    }

    /**
     * Những điểm của ảnh thu nhỏ phải bỏ qua, hoặc null khi phải canh cả khung. [width], [height] là cỡ khung hình gốc.
     * Vùng vẽ ở ống kính khác, hoặc hình đang phóng to, thì không còn đúng chỗ: canh cả khung.
     */
    fun ignoredPixels(front: Boolean, zoom: Double, width: Int, height: Int): BooleanArray? {
        if (ignore.isEmpty() || front != this.front || zoom != 1.0) return null
        // Lưới nằm trên phần 16:9 ở giữa khung, để đổi sang hình 4:3 thì ô vẫn đúng chỗ ngoài đời.
        val part = min(1.0, max(width, height) * 9.0 / 16 / min(width, height))
        val partX = if (width >= height) 1.0 else part
        val partY = if (width >= height) part else 1.0
        val w = MotionDetector.WIDTH
        val h = MotionDetector.HEIGHT
        return BooleanArray(w * h) { k ->
            val col = floor((0.5 + ((k % w + 0.5) / w - 0.5) / partX) * COLS).toInt()
            val row = floor((0.5 + ((k / w + 0.5) / h - 0.5) / partY) * ROWS).toInt()
            col in 0 until COLS && row in 0 until ROWS && row * COLS + col in ignore
        }
    }
}
