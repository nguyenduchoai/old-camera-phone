package ai.bizino.camera.host

import ai.bizino.camera.common.R
import android.content.Context
import android.graphics.Color
import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.graphics.drawable.GradientDrawable
import android.util.Size
import android.view.Gravity
import android.view.Surface
import android.view.TextureView
import android.widget.FrameLayout
import android.widget.TextView
import androidx.core.view.isVisible
import kotlin.math.min

/** Một ô trên màn nhiều camera: hình, tên, và lời giải thích khi không có hình. */
class TileView(context: Context) : FrameLayout(context), TextureView.SurfaceTextureListener {
    private var onSurface: (Surface?) -> Unit = {}
    private var turn = 0
    private var size: Size? = null
    private val picture = TextureView(context)
    private val cover = TextView(context, null, 0, R.style.Body)
    private val label = TextView(context, null, 0, R.style.Soft)
    private var surface: Surface? = null
    private var waiting = false // được phép hiện, chỉ còn chờ khung mới đầu tiên
    private var live = false
    private val border = GradientDrawable().apply { setStroke(dp(3), MOVING) }

    init {
        val fill = LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT)
        picture.surfaceTextureListener = this
        picture.addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> fit() }
        addView(picture, fill)
        cover.setTextColor(SOFT)
        cover.setBackgroundColor(Color.BLACK)
        cover.gravity = Gravity.CENTER
        cover.setPadding(dp(12), dp(12), dp(12), dp(12))
        addView(cover, fill)
        label.setTextColor(Color.WHITE)
        label.setBackgroundColor(SHADE)
        label.setPadding(dp(8), dp(3), dp(8), dp(3))
        label.maxLines = 1
        addView(label, LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT, Gravity.BOTTOM or Gravity.START))
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_YES
    }

    /** [tell] nhận mặt vẽ vừa có, hoặc null khi nó sắp mất và không ai được vẽ lên nữa. Ai tới sau thì được báo ngay mặt đang có. */
    fun drawFrom(tell: (Surface?) -> Unit) {
        onSurface = tell
        surface?.let(tell)
    }

    fun drawFromNobody() { onSurface = {} }

    /** Góc phải xoay cho hình đứng thẳng. */
    fun turnTo(degrees: Int) {
        if (turn == degrees) return
        turn = degrees
        fit()
    }

    fun pictureSize(s: Size) {
        if (size == s) return
        size = s
        fit()
    }

    /** [text] null là đang có hình. [named] tắt khi trên màn chỉ có một camera, tên đã nằm ở thanh trên. */
    fun show(name: String, text: String?, showsPicture: Boolean, moving: Boolean, named: Boolean) {
        // Che bằng lớp đen thay vì giấu khung hình: khung bị giấu thì không nhận hình mới, hiện lại sẽ loé hình cũ.
        if (!showsPicture) live = false
        cover.isVisible = !live
        put(cover, text ?: "Đang nối")
        val edge = if (named) dp(3) else 0 // chừa sẵn chỗ cho viền, để viền hiện lên không xô hình
        if (paddingLeft != edge) setPadding(edge, edge, edge, edge)
        label.isVisible = named
        put(label, if (moving) "$name · Chuyển động" else name)
        foreground = border.takeIf { moving && named }
        val said = listOfNotNull(name, text ?: "đang có hình", "có chuyển động".takeIf { moving }).joinToString(", ")
        if (contentDescription != said) contentDescription = said
        waiting = showsPicture
    }

    private fun put(v: TextView, s: String) { if (v.text.toString() != s) v.text = s }

    private fun dp(n: Int) = (n * resources.displayMetrics.density + 0.5f).toInt()

    /** Khung vẽ luôn bị kéo giãn cho đầy, nên phải tính lại để hình đúng tỉ lệ và đứng thẳng. */
    private fun fit() {
        val v = size ?: return
        val w = picture.width.toFloat()
        val h = picture.height.toFloat()
        if (w == 0f || h == 0f) return
        val lying = turn % 180 != 0
        val scale = min(w / if (lying) v.height else v.width, h / if (lying) v.width else v.height)
        picture.setTransform(Matrix().apply {
            postScale(v.width * scale / w, v.height * scale / h, w / 2, h / 2)
            postRotate(turn.toFloat(), w / 2, h / 2)
        })
        picture.invalidate()
    }

    override fun onSurfaceTextureAvailable(t: SurfaceTexture, w: Int, h: Int) {
        surface = Surface(t)
        onSurface(surface)
    }

    override fun onSurfaceTextureDestroyed(t: SurfaceTexture): Boolean {
        onSurface(null)
        surface?.release()
        surface = null
        return true
    }

    override fun onSurfaceTextureSizeChanged(t: SurfaceTexture, w: Int, h: Int) = fit()

    override fun onSurfaceTextureUpdated(t: SurfaceTexture) {
        if (!waiting || live) return
        live = true
        cover.isVisible = false
    }

    private companion object {
        val SHADE = Color.parseColor("#B3000000")
        val SOFT = Color.parseColor("#C9D1CC")
        val MOVING = Color.parseColor("#F5B301")
    }
}
