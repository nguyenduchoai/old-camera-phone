package ai.bizino.camera.host

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin

/** Cùng các cảnh quay với hub/web/vung.test.mjs, chạy trên bản Kotlin. */
class WatchAreaTest {
    private val w = MotionDetector.WIDTH
    private val h = MotionDetector.HEIGHT
    private val muc = Sensitivity.entries

    private fun nen(x: Int) = 70 + (x % 24) * 3

    private inner class May(nhay: Sensitivity, boQua: BooleanArray? = null) {
        val d = MotionDetector().apply { configure(nhay, boQua) }
        private var seed = 7L
        private var now = 1_000_000L
        private fun nhieu(): Double {
            seed = (seed * 1103515245 + 12345) % (1L shl 31)
            return seed.toDouble() / (1L shl 31) * 12 - 6
        }

        fun quay(giay: Int, ve: (Int, Int, Int) -> Int = { _, x, _ -> nen(x) }): List<Double> {
            val bao = mutableListOf<Double>()
            for (i in 0 until giay * 4) {
                if (d.check(IntArray(w * h) { (ve(i, it % w, it / w) + nhieu()).roundToInt().coerceIn(0, 255) }, now)) bao += i / 4.0
                now += 250
            }
            return bao
        }
    }

    private fun trong(v: List<Int>, x: Int, y: Int) = x >= v[0] && x < v[0] + v[2] && y >= v[1] && y < v[1] + v[3]
    private fun vat(hop: (Int) -> List<Int>) = { i: Int, x: Int, y: Int -> if (trong(hop(i), x, y)) 190 else nen(x) }
    private fun diNgang(rong: Int, cao: Int, tren: Int) = vat { listOf((40 + 38 * sin(it / 8.0)).roundToInt(), tren, rong, cao) }
    private val nguoi = diNgang(12, 32, 18)
    private val cho = diNgang(10, 8, 40)
    private val meo = diNgang(6, 5, 44)

    private fun cot(a: Int, b: Int) = (0 until 144).filter { it % 16 in a until b }.toSet()
    private fun boQua(o: Set<Int>, rong: Int = 1280, cao: Int = 720) = WatchArea(ignore = o).ignoredPixels(false, 1.0, rong, cao)

    private fun soLan(nhay: Sensitivity, ve: (Int, Int, Int) -> Int) = May(nhay).run { quay(5); quay(10, ve).size }

    @Test fun nhayThapBoQuaCho() = assertEquals(listOf(0, 1, 1), muc.map { soLan(it, cho) })

    @Test fun nhayCaoThayMeo() = assertEquals(listOf(0, 0, 1), muc.map { soLan(it, meo) })

    @Test fun mucNaoCungThayNguoi() = muc.forEach {
        val m = May(it)
        m.quay(5)
        val bao = m.quay(6, nguoi)
        assertTrue("$it báo ở $bao", bao.size == 1 && bao[0] <= 1.5)
    }

    @Test fun mucNaoCungKhongBaoNham() = muc.forEach {
        val m = May(it)
        val khong = emptyList<Double>()
        assertEquals("$it nhiễu hạt", khong, m.quay(60))
        assertEquals("$it loé sáng", khong, m.quay(10) { i, x, y -> if (i == 4 && trong(listOf(20, 10, 30, 30), x, y)) 230 else nen(x) })
        assertEquals("$it bật đèn", khong, m.quay(20) { _, x, _ -> nen(x) + 60 })
    }

    @Test fun chuyenDongTrongVungBoQua() {
        val m = May(Sensitivity.MEDIUM, boQua(cot(0, 8)))
        m.quay(5)
        assertEquals("ngoài đường", emptyList<Double>(), m.quay(20, vat { listOf(it * 2 % 34, 18, 12, 32) }))
        assertEquals("bước vào sân", 1, m.quay(6, vat { listOf(min(30 + it * 2, 80), 18, 12, 32) }).size)
    }

    @Test fun canhDungMotO() {
        val m = May(Sensitivity.MEDIUM, boQua(cot(0, 16) - (4 * 16 + 8)))
        m.quay(5)
        assertEquals("đi chỗ khác", emptyList<Double>(), m.quay(10, vat { listOf(it * 3 % 34, 18, 12, 32) }))
        assertEquals("đứng vào ô", 1, m.quay(6, vat { listOf(45, 18, 12, 32) }).size)
    }

    @Test fun vungBoQuaLonDoiSang() {
        val m = May(Sensitivity.MEDIUM, boQua(cot(0, 11)))
        m.quay(5)
        assertEquals("tivi chớp", emptyList<Double>(), m.quay(20) { i, x, _ -> nen(x) + if (x < 66 && i % 8 < 4) 60 else 0 })
        assertEquals("bật đèn cả phòng", emptyList<Double>(), m.quay(20) { _, x, _ -> nen(x) + 60 })
    }

    @Test fun boVungThiXeDangDauKhongBao() {
        val m = May(Sensitivity.MEDIUM, boQua(cot(0, 8)))
        m.quay(5)
        val xe = vat { listOf(5, 20, 30, 20) }
        assertEquals("xe vào đậu", emptyList<Double>(), m.quay(240, xe))
        m.d.configure(Sensitivity.MEDIUM, null)
        assertEquals("vừa canh lại cả khung", emptyList<Double>(), m.quay(20, xe))
        assertEquals("người đi vào sau đó", 1, m.quay(6) { i, x, y -> if (trong(listOf(50, 18, 12, 32), x, y)) 190 else xe(i, x, y) }.size)
    }

    @Test fun khacOngKinhHoacPhongToThiCanhCaKhung() {
        val sau = WatchArea(ignore = cot(0, 8))
        assertNotNull("đúng ống kính", sau.ignoredPixels(false, 1.0, 1280, 720))
        assertNull("chưa vẽ gì", WatchArea().ignoredPixels(false, 1.0, 1280, 720))
        assertNull("đổi sang ống kính trước", sau.ignoredPixels(true, 1.0, 1280, 720))
        assertNull("đang phóng to", sau.ignoredPixels(false, 1.5, 1280, 720))
        assertNotNull("vẽ ở ống kính trước", sau.copy(front = true).ignoredPixels(true, 1.0, 1280, 720))
    }

    private fun hang(p: BooleanArray, x: Int) = (0 until h).filter { p[it * w + x] }

    @Test fun vungDungChoOHaiCoHinh() {
        val p = boQua(setOf(0, 143))!!
        assertEquals(72, p.count { it })
        assertEquals(listOf((0..5).toList(), emptyList(), emptyList(), (48..53).toList()), listOf(5, 6, 89, 90).map { hang(p, it) })
        // Máy nóng hạ xuống 4:3: hình thấy thêm một dải trên và dưới, vùng phải lùi vào theo.
        val tren = hang(boQua((0..15).toSet(), 640, 480)!!, 40)
        assertTrue("hàng ô đầu phủ $tren", tren.first() == 7 && tren.last() in 10..11)
        assertEquals("hàng ô cuối", 46, hang(boQua((128..143).toSet(), 640, 480)!!, 40).last())
    }
}
