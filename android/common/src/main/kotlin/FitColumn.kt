package ai.bizino.camera.common

import android.view.View
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.updatePadding

/**
 * Chừa thanh hệ thống, và giữ cột vừa mắt đọc trên màn rộng (Fold mở ra, DeX, máy tính bảng).
 * Lấy bề rộng từ cấu hình chứ không từ View: lúc dựng màn thì View chưa đo xong, lề đặt sai rồi sửa lại
 * làm dòng chữ cho chép bị trôi mất một phần.
 */
fun View.fitColumn(maxDp: Int = 560) {
    ViewCompat.setOnApplyWindowInsetsListener(this) { v, w ->
        val i = w.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime())
        val r = v.resources
        val side = maxOf(0, ((r.configuration.screenWidthDp - maxDp) / 2 * r.displayMetrics.density).toInt())
        v.updatePadding(maxOf(i.left, side), i.top, maxOf(i.right, side), i.bottom)
        w
    }
    addOnLayoutChangeListener { v, l, _, r, _, ol, _, or, _ -> if (ol != or && r - l != or - ol) v.post { v.requestApplyInsets() } }
}
