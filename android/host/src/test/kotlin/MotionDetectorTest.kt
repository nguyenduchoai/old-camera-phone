package ai.bizino.camera.host

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.roundToInt
import kotlin.math.sin

/** Bảy ca giống hệt hub/web/chuyen-dong.test.mjs, chạy trên bản Kotlin. */
class MotionDetectorTest {
    private val w = MotionDetector.WIDTH
    private val h = MotionDetector.HEIGHT

    private class Canh(val sang: Int = 0, val vat: IntArray? = null, val nen: (Int, Int) -> Int = { x, _ -> 70 + (x % 24) * 3 })

    private inner class May {
        val d = MotionDetector()
        private var seed = 7L
        private var now = 1_000_000L
        private fun nhieu(): Double {
            seed = (seed * 1103515245 + 12345) % (1L shl 31)
            return seed.toDouble() / (1L shl 31) * 12 - 6
        }

        fun quay(giay: Int, ve: (Int) -> Canh = { Canh() }): List<Double> {
            val bao = mutableListOf<Double>()
            for (i in 0 until giay * 4) {
                val c = ve(i)
                val g = IntArray(w * h) { k ->
                    val x = k % w
                    val y = k / w
                    val v = c.vat
                    val trong = v != null && x >= v[0] && x < v[0] + v[2] && y >= v[1] && y < v[1] + v[3]
                    ((if (trong) v!![4] else c.nen(x, y)) + c.sang + nhieu()).roundToInt().coerceIn(0, 255)
                }
                if (d.check(g, now)) bao += i / 4.0
                now += 250
            }
            return bao
        }
    }

    private fun nguoi(i: Int, xam: Int = 190) = intArrayOf((40 + 38 * sin(i / 8.0)).roundToInt(), 18, 12, 32, xam)

    @Test fun canhDungYen() = assertEquals(emptyList<Double>(), May().quay(60))

    @Test fun nguoiDiVao() {
        val m = May()
        assertEquals(emptyList<Double>(), m.quay(5))
        val bao = m.quay(6) { Canh(vat = nguoi(it)) }
        assertEquals(1, bao.size)
        assertTrue("báo ở giây ${bao[0]}", bao[0] <= 1)
    }

    @Test fun batDen() {
        val m = May()
        assertEquals(emptyList<Double>(), m.quay(5))
        assertEquals(emptyList<Double>(), m.quay(20) { Canh(sang = 60) })
    }

    @Test fun diLaiLienTuc() {
        val m = May()
        m.quay(5)
        val bao = m.quay(70) { Canh(vat = nguoi(it)) }
        assertEquals(3, bao.size)
        assertTrue("$bao", bao[1] - bao[0] >= 30 && bao[2] - bao[1] >= 30)
    }

    @Test fun loeSangMotKhung() {
        val m = May()
        m.quay(5)
        assertEquals(emptyList<Double>(), m.quay(10) { if (it == 4) Canh(vat = intArrayOf(20, 10, 30, 30, 230)) else Canh() })
    }

    @Test fun vatNho() {
        val m = May()
        m.quay(5)
        assertEquals(emptyList<Double>(), m.quay(30) { Canh(vat = intArrayOf(30 + it % 20, 20 + it % 3, 3, 3, 190)) })
    }

    @Test fun doiOngKinh() {
        val m = May()
        m.quay(5)
        val moi = { _: Int, y: Int -> 150 - (y % 18) * 4 }
        m.d.reset()
        assertEquals(emptyList<Double>(), m.quay(10) { Canh(nen = moi) })
        assertEquals(1, m.quay(6) { Canh(nen = moi, vat = nguoi(it, 20)) }.size)
    }
}
