package ai.bizino.camera.remote

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val GIAY = 1_000L
private const val PHUT = 60 * GIAY

class OutageTest {
    /** Các lần thử nối hỏng như app làm thật: cách nhau 1, 2, 4… tới 60 giây. Trả về những lúc phải báo. */
    private fun Outage.hong(tu: Long, bao: Long, coMang: Boolean = true): List<Long> {
        val thu = Retry()
        val luc = mutableListOf<Long>()
        var now = tu
        while (now < tu + bao) {
            if (failed(now, coMang)) luc += now - tu
            now += thu.next()
        }
        return luc
    }

    @Test fun matHostThiBaoMotLanSauBaPhut() {
        val luc = Outage().hong(0, 8 * 60 * PHUT)
        assertEquals("cả đêm mất Host chỉ báo một lần", 1, luc.size)
        assertTrue("báo lúc ${luc[0] / GIAY} giây", luc[0] in 3 * PHUT..4 * PHUT)
    }

    @Test fun rotMangThoangQuaThiThoi() {
        val o = Outage()
        repeat(20) { i ->
            val tu = i * 10 * PHUT
            assertEquals(emptyList<Long>(), o.hong(tu, 2 * PHUT))
            assertNull("chưa báo mất thì cũng không báo có lại", o.connected(tu + 2 * PHUT))
        }
    }

    @Test fun noiLaiThiBietDaMatBaoLau() {
        val o = Outage()
        assertEquals(1, o.hong(0, 40 * PHUT).size)
        assertEquals(40 * PHUT, o.connected(40 * PHUT))
        assertNull("báo có lại một lần thôi", o.connected(41 * PHUT))
        assertEquals("mất lần nữa thì báo lại", 1, o.hong(60 * PHUT, 10 * PHUT).size)
    }

    /** Đi máy bay, vào hầm: chính máy này mất mạng, không phải camera hỏng. */
    @Test fun mayNayMatMangThiKhongDoLoiChoCamera() {
        val o = Outage()
        assertEquals(emptyList<Long>(), o.hong(0, 3 * 60 * PHUT, coMang = false))
        // Vừa có mạng, vài lần đầu Tailscale chưa kịp nối: vẫn phải chờ đủ ba phút tính từ lúc có mạng.
        val luc = o.hong(3 * 60 * PHUT, 10 * PHUT)
        assertEquals(1, luc.size)
        assertTrue("báo lúc ${luc[0] / GIAY} giây sau khi có mạng", luc[0] in 3 * PHUT..4 * PHUT)
    }

    /** Đã báo mất rồi máy này mới mất mạng: có mạng lại mà vẫn hỏng thì không kêu thêm, nối được thì vẫn báo có lại. */
    @Test fun daBaoMatRoiMoiRotMang() {
        val o = Outage()
        assertEquals(1, o.hong(0, 5 * PHUT).size)
        assertEquals(emptyList<Long>(), o.hong(5 * PHUT, 10 * PHUT, coMang = false))
        assertEquals(emptyList<Long>(), o.hong(15 * PHUT, 10 * PHUT))
        assertEquals(25 * PHUT, o.connected(25 * PHUT))
    }

    /** Máy ngủ sâu, đồng hồ chờ đứng mười phút: hỏng hai lần cách nhau lâu chưa đủ để kết luận. */
    @Test fun ngayVuaThucThiChuaKetLuan() {
        val o = Outage()
        assertFalse(o.failed(0, true))
        assertFalse(o.failed(10 * PHUT, true))
        assertTrue("lần thứ ba vẫn hỏng thì báo", o.failed(10 * PHUT + 2 * GIAY, true))
    }
}

class ProblemsTest {
    private fun p(kind: String, camera: String = "host") = Problem(camera, "Cửa trước", kind)

    @Test fun trucTracMoiThiKeuMotLan() {
        val r = Problems()
        assertEquals(Problems.Change(), r.update(emptyList()))
        for (kind in listOf("no_picture", "too_hot", "unplugged", "low_battery"))
            assertEquals(kind, listOf(p(kind)), Problems().update(listOf(p(kind))).ring)
        val rut = p("unplugged")
        assertEquals(Problems.Change(ring = listOf(rut)), r.update(listOf(rut)))
        assertEquals("mất mạng rồi nối lại, Host gửi lại đúng tin cũ", Problems.Change(), r.update(listOf(rut)))
        val can = p("low_battery")
        assertEquals("chỉ kêu cho cái mới", Problems.Change(ring = listOf(can)), r.update(listOf(can, rut)))
    }

    @Test fun hetTrucTracThiGoThongBaoVaLanSauKeuLai() {
        val r = Problems()
        val rut = p("unplugged")
        r.update(listOf(rut))
        assertEquals(Problems.Change(over = listOf(rut)), r.update(emptyList()))
        assertEquals(Problems.Change(ring = listOf(rut)), r.update(listOf(rut)))
    }

    /** Nóng thì máy đã tự giảm chất lượng, báo cho biết chứ không dựng người dậy; nóng tới mức phải dừng quay mới kêu. */
    @Test fun nongThiBaoImQuaNongMoiKeu() {
        val r = Problems()
        assertEquals(Problems.Change(quiet = listOf(p("hot"))), r.update(listOf(p("hot"))))
        assertEquals(Problems.Change(ring = listOf(p("too_hot")), over = listOf(p("hot"))), r.update(listOf(p("too_hot"))))
        assertEquals(Problems.Change(quiet = listOf(p("hot")), over = listOf(p("too_hot"))), r.update(listOf(p("hot"))))
    }

    @Test fun moiCameraTinhRieng() {
        val r = Problems()
        val (cua, san) = p("no_picture") to p("no_picture", "san")
        r.update(listOf(cua))
        assertEquals(Problems.Change(ring = listOf(san)), r.update(listOf(cua, san)))
        assertEquals(Problems.Change(over = listOf(cua)), r.update(listOf(san)))
    }

    @Test fun doiTenCameraKhongPhaiTrucTracMoi() {
        val r = Problems()
        r.update(listOf(p("unplugged")))
        assertEquals(Problems.Change(), r.update(listOf(Problem("host", "Sân sau", "unplugged"))))
    }

    /** Host bản mới hơn có thể báo loại mà app này chưa biết. */
    @Test fun loaiLaThiBoQua() {
        val r = Problems()
        assertEquals(Problems.Change(ring = listOf(p("unplugged"))), r.update(listOf(p("loai-moi"), p("unplugged"))))
        assertEquals(Problems.Change(over = listOf(p("unplugged"))), r.update(listOf(p("loai-moi"))))
    }
}

class StatusReaderTest {
    private fun AlertReader.feed(vararg lines: String) = lines.mapNotNull { line(it) }

    @Test fun docDuocTinhTrangMaKhongXeDichMoc() {
        val r = AlertReader()
        assertNull(r.takeStatus())
        assertEquals(emptyList<AlertMessage>(), r.feed("id: 11_A_host", "", "event: status", "data: {\"problems\":[]}", ""))
        assertEquals("{\"problems\":[]}", r.takeStatus())
        assertNull("mỗi tin chỉ lấy một lần", r.takeStatus())
        assertEquals("11_A_host", r.lastId)
        assertEquals(listOf(AlertMessage("12_B_host", "{}")), r.feed("id: 12_B_host", "data: {}", ""))
        assertNull("tin chuyển động không phải tình trạng", r.takeStatus())
    }

    @Test fun nhanHaiTinhTrangLienThiLayCaiMoi() {
        val r = AlertReader()
        r.feed("event: status", "data: 1", "", "event: status", "data: 2", "")
        assertEquals("2", r.takeStatus())
    }

    @Test fun dutGiuaTinhTrangThiBo() {
        val r = AlertReader()
        r.feed("event: status", "data: 1", "", "event: status", "data: 2")
        assertEquals("cái chưa trọn vẹn thì chưa tính", "1", r.takeStatus())
        r.feed("event: loai-khac", "data: 3", "")
        assertNull("khối loại khác không phải tình trạng", r.takeStatus())
    }
}
