package ai.bizino.camera.remote

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.nio.ByteBuffer
import java.time.LocalDateTime
import java.time.ZoneId

/** Tự lưu đoạn hình có chuyển động về điện thoại xem, để máy camera bị lấy mất thì hình vẫn còn. */
class ClipsTest {
    private val vn = ZoneId.of("Asia/Ho_Chi_Minh")
    private val t0 = LocalDateTime.parse("2027-01-05T21:00:00").atZone(vn).toInstant().toEpochMilli()
    private val phut = 60_000L
    private val gio = 60 * phut

    private fun doan(phutThu: Int, cam: String = "host", may: String = "http://100.64.0.2") = Clip(may, cam, "Sân", t0 + phutThu * phut)

    // ---- khi nào lưu ----

    @Test fun chuaBatThiKhongLuuGi() {
        assertEquals(Saving.OFF, Saving.parse(null))
        assertEquals(Saving.OFF, Saving.parse("la")) // thiết lập hỏng: không tự ý tốn 4G và bộ nhớ của người dùng
        assertEquals(listOf(false, false), listOf(true, false).map(Saving.OFF::allows))
    }

    @Test fun chiWifiHoacLucNaoCungLuu() {
        assertEquals(listOf(true, false), listOf(true, false).map(Saving.WIFI::allows))
        assertEquals(listOf(true, true), listOf(true, false).map(Saving.ALWAYS::allows))
        assertEquals(Saving.entries, Saving.entries.map { Saving.parse(it.save()) })
    }

    @Test fun layTuTruocLucChuyenDongMotChut() {
        val c = doan(0)
        assertEquals(t0 - 5_000, c.from)
        assertEquals(t0 + 20_000, c.to)
    }

    // ---- hàng chờ ----

    @Test fun moiNhatLayTruoc() {
        val q = ClipQueue()
        listOf(1, 3, 2).forEach { q.add(doan(it)) }
        assertEquals(listOf(doan(3), doan(2), doan(1), null), List(4) { q.take(t0 + 4 * phut) })
    }

    /** Báo lại một tin đã nhận (app bị tắt giữa chừng) thì không tải hai lần. */
    @Test fun trungThiChiLayMotLan() {
        val q = ClipQueue()
        q.add(doan(1)); q.add(doan(1))
        assertEquals(doan(1), q.take(t0 + phut))
        q.add(doan(1)) // đang tải dở
        assertNull(q.take(t0 + phut))
        q.add(doan(1, cam = "nCu")) // camera khác, cùng lúc
        assertEquals(doan(1, cam = "nCu"), q.take(t0 + phut))
        q.add(doan(1, may = "http://100.64.0.3"))
        assertEquals(doan(1, may = "http://100.64.0.3"), q.take(t0 + phut))
    }

    @Test fun layDuHoacHostKhongConHinhThiThoi() {
        for (got in listOf(Got.ALL, Got.NOTHING)) {
            val q = ClipQueue()
            q.add(doan(1))
            q.done(q.take(t0 + phut)!!, got, t0 + phut)
            assertNull(q.take(t0 + 10 * phut))
            assertNull(ClipQueue(q.save()).take(t0 + 10 * phut))
        }
    }

    @Test fun dutGiuaChungThiMotPhutSauLayLai() {
        val q = ClipQueue()
        q.add(doan(1))
        q.done(q.take(t0 + phut)!!, Got.PART, t0 + phut + 5_000)
        assertNull(q.take(t0 + 2 * phut + 4_999))
        q.add(doan(2)) // có chuyện mới thì không phải chờ theo đoạn cũ
        assertEquals(doan(2), q.take(t0 + 2 * phut + 4_999))
        assertEquals(doan(1), q.take(t0 + 2 * phut + 5_000))
    }

    @Test fun quaMotNgayThiBo() {
        val q = ClipQueue()
        q.add(doan(0))
        q.done(q.take(t0)!!, Got.PART, t0)
        assertEquals(doan(0), q.take(t0 + 24 * gio))
        q.done(doan(0), Got.PART, t0 + 24 * gio)
        assertNull(q.take(t0 + 24 * gio + 2 * phut))
        assertEquals(ClipQueue().save(), q.save()) // bỏ hẳn, không nằm lại trong máy
    }

    @Test fun tatAppMoLaiVanConHangCho() {
        val q = ClipQueue()
        val la = Clip("http://100.64.0.2", "host", "Cổng \"1\"|2\n\tĐ;,=%", t0 + 3 * phut)
        q.add(doan(1)); q.add(doan(2)); q.add(la)
        assertEquals(la, q.take(t0 + 4 * phut)) // đang tải dở lúc app bị tắt: phải lấy lại
        val sau = ClipQueue(q.save())
        assertEquals(listOf(la, doan(2), doan(1), null), List(4) { sau.take(t0 + 5 * phut) })
    }

    @Test fun hangChoHongThiBatDauLai() {
        for (hong in listOf("", "la", "{\"a\":", "1|2|3", "\n\n", "http://100.64.0.2")) {
            val q = ClipQueue(hong)
            assertNull(hong, q.take(t0))
            q.add(doan(1))
            assertEquals(hong, doan(1), q.take(t0 + phut))
        }
    }

    @Test fun hangChoKhongPhinhMai() {
        val q = ClipQueue()
        repeat(200) { q.add(doan(it)) }
        val lay = generateSequence { q.take(t0 + 200 * phut) }.toList()
        assertEquals((199 downTo 150).map { doan(it) }, lay)
    }

    // ---- tệp đang về ----

    private fun hop(ten: String, n: Int): ByteArray = ByteBuffer.allocate(8 + n).putInt(8 + n).put(ten.toByteArray()).array()
    private val dau = hop("ftyp", 20) + hop("moov", 600)
    private fun manh(n: Int) = hop("moof", 100) + hop("mdat", n)
    private fun giuDuoc(b: ByteArray, khuc: Int = b.size) = PlayablePart().apply {
        for (i in b.indices step maxOf(khuc, 1)) b.copyOfRange(i, minOf(i + khuc, b.size)).let { feed(it) }
    }.length

    @Test fun tepTronVenThiGiuHet() {
        val tep = dau + manh(5000) + manh(300)
        assertEquals(tep.size.toLong(), giuDuoc(tep))
    }

    /** Mạng trả về từng khúc lớn nhỏ bất kỳ, có khi cắt ngang bốn byte độ dài. */
    @Test fun cachMangChiaKhucKhongDoiKetQua() {
        val tep = dau + manh(5000) + manh(300) + manh(7)
        for (khuc in listOf(1, 3, 7, 8, 100, 1024)) assertEquals("khúc $khuc", tep.size.toLong(), giuDuoc(tep, khuc))
        // Vùng đệm dùng lại nên sau phần vừa đọc còn byte của lần trước, trông vẫn như hình thật.
        assertEquals(tep.size.toLong(), PlayablePart().apply { feed(tep + tep, tep.size) }.length)
    }

    @Test fun dutGiuaManhThiBoManhDo() {
        val mot = dau + manh(5000)
        val hai = mot + manh(300)
        for (thieu in listOf(1, 299, 307, 308, 309, 415)) assertEquals("thiếu $thieu byte", mot.size.toLong(), giuDuoc(hai.copyOf(hai.size - thieu), 64))
    }

    @Test fun chuaCoHinhNaoThiKhongGiu() {
        assertEquals(0L, giuDuoc(ByteArray(0)))
        assertEquals(0L, giuDuoc(dau))
        assertEquals(0L, giuDuoc(dau + manh(5000).copyOf(4000)))
        assertEquals(0L, giuDuoc("<html>Không có đoạn này</html>".toByteArray()))
        assertEquals(0L, giuDuoc(manh(5000))) // thiếu phần đầu thì không trình phát nào mở được
        assertEquals((dau + manh(50)).size.toLong(), giuDuoc(dau + manh(50) + ByteArray(40))) // đuôi rác, độ dài 0
    }

    // ---- tên tệp ----

    @Test fun tenTep() {
        assertEquals("Sân 2027-01-05 21.00.00.mp4", doan(0).name(vn))
        assertEquals("Cổng 1 2 A 2027-01-05 21.00.00.mp4", doan(0).copy(camera = "../Cổng: 1/2\n\"A\"").name(vn))
        assertEquals("Camera 2027-01-05 21.00.00.mp4", doan(0).copy(camera = " .. ").name(vn))
        assertTrue(doan(0).copy(camera = "Ổ".repeat(300)).name(vn).toByteArray().size <= 200)
    }

    // ---- không chiếm hết bộ nhớ điện thoại ----

    private fun giu(phutThu: Int, mb: Long) = Kept("doan $phutThu", t0 + phutThu * phut, mb shl 20)

    @Test fun quaMucThiXoaCuNhat() {
        val ds = listOf(giu(3, 40), giu(1, 40), giu(4, 40), giu(2, 40))
        assertEquals(listOf(giu(1, 40), giu(2, 40)), tooMany(ds, 100L shl 20))
        assertEquals(listOf(giu(1, 40)), tooMany(ds, 120L shl 20)) // vừa đúng mức thì giữ
        assertEquals(emptyList<Kept>(), tooMany(ds, 160L shl 20))
    }

    @Test fun doanMoiNhatLuonConLai() {
        assertEquals(listOf(giu(1, 5)), tooMany(listOf(giu(1, 5), giu(2, 500)), 100L shl 20))
        assertEquals(emptyList<Kept>(), tooMany(listOf(giu(2, 500)), 100L shl 20))
        assertEquals(emptyList<Kept>(), tooMany(emptyList(), 100L shl 20))
    }
}
