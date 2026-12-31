package ai.bizino.camera.remote

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AlertsTest {
    private fun AlertReader.feed(vararg lines: String) = lines.mapNotNull { line(it) }

    @Test fun docDuTinVaBoQuaNhipGiuDuong() {
        val r = AlertReader()
        val tin = r.feed("id: 0", "", ":", "id: 11_A_host", "data: {\"camera\":\"Cửa: trước\"}", "", ":", "", "id: 12_B_host", "data: {}", "")
        assertEquals(listOf(AlertMessage("11_A_host", "{\"camera\":\"Cửa: trước\"}"), AlertMessage("12_B_host", "{}")), tin)
        assertEquals("12_B_host", r.lastId)
    }

    /** Chưa có sự kiện nào mà mất mạng thì vẫn phải có mốc để hỏi lại. */
    @Test fun mocDauKhongPhaiLaTinNhungPhaiNho() {
        val r = AlertReader()
        assertEquals(emptyList<AlertMessage>(), r.feed("id: 0", ""))
        assertEquals("0", r.lastId)
    }

    /** Đứt giữa một tin: chưa báo thì cũng chưa được dời mốc, nếu không tin đó mất luôn. */
    @Test fun dutGiuaTinThiKhongDoiMoc() {
        val r = AlertReader("10_Z_host")
        assertEquals(emptyList<AlertMessage>(), r.feed("id: 11_A_host", "data: {}"))
        assertEquals("10_Z_host", r.lastId)
        val noiLai = AlertReader(r.lastId)
        assertEquals(listOf("11_A_host"), noiLai.feed("id: 10_Z_host", "", "id: 11_A_host", "data: {}", "").map { it.id })
    }

    @Test fun motCameraHaiPhutKeuMotLan() {
        val r = Ringer()
        val phut = 60_000L
        assertTrue(r.rings("host", 0))
        assertFalse(r.rings("host", 30_000))
        assertTrue("camera khác kêu riêng", r.rings("san", 31_000))
        assertFalse(r.rings("host", 2 * phut - 1))
        assertTrue("người đi lại liên tục thì vẫn nhắc lại sau 2 phút", r.rings("host", 2 * phut))
        assertFalse(r.rings("host", 3 * phut))
        assertTrue(r.rings("host", 60 * phut))
    }

    /** Máy vừa có mạng lại nhận một loạt tin đã lỡ cùng lúc. */
    @Test fun loatTinDaLoChiKeuMotLan() {
        val r = Ringer()
        assertEquals(1, (0 until 20).count { r.rings("host", 5_000_000L + it) })
    }

    @Test fun matMangThiThuThuaDanToiMotPhut() {
        val r = Retry()
        assertEquals(listOf(1_000L, 2_000L, 4_000L, 8_000L, 16_000L, 32_000L, 60_000L, 60_000L), List(8) { r.next() })
        r.connected()
        assertEquals(1_000L, r.next())
    }
}
