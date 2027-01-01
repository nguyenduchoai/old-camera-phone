package ai.bizino.camera.host

import android.content.Context
import android.os.Build
import android.os.StatFs
import kotlin.math.max
import kotlin.math.min

/** Thiết lập nhớ trong máy. */
class Settings(private val context: Context) {
    private val p = context.getSharedPreferences("host", Context.MODE_PRIVATE)

    var name: String
        get() = p.getString("name", null) ?: Build.MODEL
        set(v) = p.edit().putString("name", v.trim().take(60).ifEmpty { Build.MODEL }).apply()

    /** Mặc định 50 GB như bản máy tính, nhưng chừa lại một phần năm chỗ trống để máy không bị đầy. */
    var keepGB: Int
        get() = p.getInt("gb", max(1, min(50, freeGB() * 4 / 5)))
        set(v) = p.edit().putInt("gb", v.coerceIn(1, 100_000)).apply()

    var keepDays: Int
        get() = p.getInt("days", 7)
        set(v) = p.edit().putInt("days", v.coerceIn(1, 3650)).apply()

    /** Góc chủ bấm thêm, cộng với góc gắn cảm biến của từng ống kính. */
    var turn: Int
        get() = p.getInt("turn", 0)
        set(v) = p.edit().putInt("turn", v % 360).apply()

    var front: Boolean
        get() = p.getBoolean("front", false)
        set(v) = p.edit().putBoolean("front", v).apply()

    var quality: Quality
        get() = Quality.of(p.getString("quality", null))
        set(v) = p.edit().putString("quality", v.id).apply()

    /** Mặc định tắt: vào được màn hình là vào được mọi thứ trong máy. */
    var screen: Boolean
        get() = p.getBoolean("screen", false)
        set(v) = p.edit().putBoolean("screen", v).apply()

    /** Mặc định tắt: hình có thể theo Google Photos lên mạng, nên chủ phải tự chọn. */
    var gallery: Boolean
        get() = p.getBoolean("gallery", false)
        set(v) = p.edit().putBoolean("gallery", v).apply()

    /** Giờ chép vào thư viện ảnh, dạng chữ của Schedule. null là lúc nào cũng chép. */
    var galleryHours: String?
        get() = p.getString("gallery_hours", null)
        set(v) = p.edit().putString("gallery_hours", v).apply()

    /** Mặc định tắt: bật nhầm trên máy còn pin là mất ngưỡng bảo vệ viên pin. */
    var noBattery: Boolean
        get() = p.getBoolean("no_battery", false)
        set(v) = p.edit().putBoolean("no_battery", v).apply()

    /** Mặc định tắt: mô hình có thể bỏ sót người, nên chủ phải tự chọn. */
    var onlyPeople: Boolean
        get() = p.getBoolean("only_people", false)
        set(v) = p.edit().putBoolean("only_people", v).apply()

    /** Những máy khác hiện trên màn này. */
    var cameras: List<WallCamera>
        get() = readCameras(p.getString("cameras", null))
        set(v) = p.edit().putString("cameras", saveCameras(v)).apply()

    /** Địa chỉ những máy mà máy này đang nhận người giúp. */
    var helping: Set<String>
        get() = p.getStringSet("helping", null).orEmpty().toSet()
        set(v) = p.edit().putStringSet("helping", v).apply()

    var evenWall: Boolean
        get() = p.getBoolean("even_wall", false)
        set(v) = p.edit().putBoolean("even_wall", v).apply()

    fun freeBytes() = StatFs(context.filesDir.path).availableBytes
    fun freeGB() = (freeBytes() shr 30).toInt()
}
