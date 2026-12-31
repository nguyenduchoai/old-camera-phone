package ai.bizino.camera.host

/** Hai khoá của màn hình: công tắc trong app Host và quyền Trợ năng của Android. Thiếu một là đóng. */
class ScreenGate {
    /** Người dùng đã bật "Cho điều khiển màn hình" ngay trên máy này. */
    @Volatile var wanted = false
    /** Android đang cho app dùng quyền Trợ năng. */
    @Volatile var granted = false
    val open: Boolean get() = wanted && granted
}

/** Đổi phần màn hình (0 tới 1) thành điểm ảnh trên một chiều dài [size] điểm. */
fun pixel(part: Double, size: Int): Float = (part * size).toFloat().coerceIn(0f, size - 1f)

/** Android từ chối chụp màn hình hai lần cách nhau dưới 333 ms, nên phải tự giãn ra. */
class ScreenPace {
    private var free = Long.MIN_VALUE

    /** Số mili giây phải chờ trước lần chụp kế tiếp, tính từ [now]; coi như lần chụp đó sẽ diễn ra đúng lúc ấy. */
    @Synchronized fun next(now: Long): Long {
        val at = maxOf(now, free)
        free = at + 350 // Android tính từ lúc nó nhận lệnh, chênh vài mili giây so với giờ của app
        return at - now
    }
}
