package ai.bizino.camera.host

import android.content.Context
import android.util.AttributeSet
import android.view.ViewGroup
import androidx.core.view.children

/** Xếp các ô: lưới đều, hoặc một ô lớn và một dải nhỏ. Đổi bố cục chỉ dời ô, không dựng lại, nên hình không bị ngắt. */
class WallView(context: Context, attrs: AttributeSet?) : ViewGroup(context, attrs) {
    private var big: TileView? = null

    /** [big] null là lưới đều. */
    fun arrange(big: TileView?) {
        if (this.big === big) return
        this.big = big
        requestLayout()
    }

    override fun onMeasure(w: Int, h: Int) {
        val width = MeasureSpec.getSize(w)
        val height = MeasureSpec.getSize(h)
        setMeasuredDimension(width, height)
        eachPlace(width, height) { v, l, t, r, b ->
            v.measure(MeasureSpec.makeMeasureSpec(r - l, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(b - t, MeasureSpec.EXACTLY))
        }
    }

    override fun onLayout(changed: Boolean, l: Int, t: Int, r: Int, b: Int) = eachPlace(r - l, b - t) { v, x, y, x2, y2 -> v.layout(x, y, x2, y2) }

    private inline fun eachPlace(w: Int, h: Int, put: (TileView, Int, Int, Int, Int) -> Unit) {
        val all = children.filterIsInstance<TileView>().toList()
        val main = big?.takeIf { it in all && all.size > 1 }
        val wide = w >= h
        if (main == null) {
            val g = gridFor(all.size).let { if (wide) it else Grid(it.rows, it.columns) }
            all.forEachIndexed { i, v ->
                val c = i % g.columns
                val r = i / g.columns
                put(v, w * c / g.columns, h * r / g.rows, w * (c + 1) / g.columns, h * (r + 1) / g.rows)
            }
            return
        }
        val rest = all - main
        // Dải có ít nhất ba chỗ, để chỉ có một hai máy thì ô nhỏ không bị kéo dài thành khung đen.
        val slots = maxOf(3, rest.size)
        if (wide) {
            val x = w * 3 / 4
            put(main, 0, 0, x, h)
            rest.forEachIndexed { i, v -> put(v, x, h * i / slots, w, h * (i + 1) / slots) }
        } else {
            val y = h * 3 / 4
            put(main, 0, 0, w, y)
            rest.forEachIndexed { i, v -> put(v, w * i / slots, y, w * (i + 1) / slots, h) }
        }
    }
}
