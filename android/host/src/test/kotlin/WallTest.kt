package ai.bizino.camera.host

import ai.bizino.camera.host.Wall.Companion.OWN
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalDateTime
import java.time.ZoneId

private const val GIAY = 1000L
private const val SAN = "http://100.64.0.2"
private const val CONG = "http://100.64.0.3"
private const val KHO = "http://100.64.0.4"

/** Danh sách máy chủ đã thêm vào màn nhiều camera. */
class WallListTest {
    private val nha = "http://100.64.0.9"
    private fun them(vararg chu: String) = chu.fold(emptyList<WallCamera>()) { ds, c -> addCamera(ds, c, nha).list }

    @Test fun themBangDiaChiDuoiMaQr() {
        val a = addCamera(emptyList(), " 100.64.0.2 \n", nha)
        assertEquals(Added.OK, a.result)
        assertEquals("chưa biết tên thì ghi địa chỉ", listOf(WallCamera(SAN, "100.64.0.2")), a.list)
        val b = addCamera(a.list, "https://cong.abc-def.ts.net/", nha)
        assertEquals(Added.OK, b.result)
        assertEquals("máy thêm sau đứng sau", listOf(SAN, "https://cong.abc-def.ts.net"), b.list.map { it.url })
    }

    @Test fun diaChiSaiThiKhongThemVaGiuDanhSachCu() {
        val cu = listOf(WallCamera(SAN, "Sân"))
        for (chu in listOf("", "xin chao", "https://example.com", "http://192.168.1.5", "http://100.64.0.2:8080", "http://100.64.0.2.trang-la.example", "javascript:alert(1)"))
            assertEquals(chu, Adding(cu, Added.NOT_HOST), addCamera(cu, chu, nha))
        assertEquals("chính máy này đã có sẵn trên màn", Adding(cu, Added.SELF), addCamera(cu, "100.64.0.9", nha))
        assertEquals("thêm lại thì giữ nguyên tên đang có", Adding(cu, Added.ALREADY), addCamera(cu, "http://100.64.0.2/xem-lai", nha))
    }

    @Test fun moLaiAppVanConDuMay() {
        val ds = listOf(WallCamera(SAN, "Sân trước"), WallCamera(CONG, "Cổng \"to\" | 1, 2; a\\b"), WallCamera(KHO, "Kho\t1\nphụ"))
        val doc = readCameras(saveCameras(ds))
        assertEquals(ds.map { it.url }, doc.map { it.url })
        assertEquals(ds.take(2), doc.take(2))
        assertTrue("tên có dấu xuống dòng không được làm hỏng danh sách", doc[2].name.startsWith("Kho"))
        assertEquals(them("100.64.0.2", "100.64.0.3"), readCameras(saveCameras(them("100.64.0.2", "100.64.0.3"))))
    }

    /** Bản 0.9 chưa có danh sách này. Phần lưu bị hỏng thì bỏ dòng hỏng, không làm app tắt ngang. */
    @Test fun chuaCoHoacHongThiKhongSap() {
        for (chu in listOf(null, "", "abc", "\n\n", "[]", "{\"a\":")) assertEquals("«$chu»", emptyList<WallCamera>(), readCameras(chu))
        val tot = saveCameras(listOf(WallCamera(SAN, "Sân"), WallCamera(CONG, "Cổng")))
        assertEquals("một dòng hỏng không kéo theo dòng tốt", listOf(SAN, CONG), readCameras("rác\n$tot\nrác").map { it.url })
        for (n in 0..tot.length) for (m in readCameras(tot.take(n))) assertTrue("cắt còn $n chữ mà đọc ra ${m.url}", m.url == SAN || m.url == CONG)
        assertFalse("địa chỉ lạ lọt vào phần lưu thì không được gọi tới", readCameras(tot.replace("100.64.0.3", "192.168.1.5")).any { "192.168" in it.url })
    }
}

/** Ô nào lớn, ô nào viền vàng. */
class WallTest {
    private val giu = Wall.HOLD
    private fun man() = Wall(listOf(SAN, CONG, KHO))

    /** Máy camera báo chuyển động thưa nhất 30 giây một lần khi cảnh động liên tục, nên giữ đúng 30 giây thì hình nhảy qua nhảy lại. */
    @Test fun giuLauHonNhipBaoCuaMayCamera() = assertEquals(40 * GIAY, giu)

    @Test fun binhThuongThiMayNayLon() {
        val m = man()
        assertFalse("mở lên là một hình lớn", m.even)
        assertEquals(OWN, m.big(0))
        assertEquals(emptySet<String>(), m.moving(0))
        assertEquals("chưa thêm máy nào", OWN, Wall(emptyList()).big(0))
    }

    @Test fun coChuyenDongThiLenHinhLonRoiTroVe() {
        val m = man()
        m.motion(SAN, 100 * GIAY)
        assertEquals(SAN, m.big(100 * GIAY))
        assertEquals(setOf(SAN), m.moving(100 * GIAY))
        assertEquals(SAN, m.big(100 * GIAY + giu - 1))
        assertEquals("hết chuyển động thì về hình cũ", OWN, m.big(100 * GIAY + giu))
        assertEquals(emptySet<String>(), m.moving(100 * GIAY + giu))
    }

    @Test fun dongLienTucThiHinhKhongNhayQuaNhayLai() {
        val m = man()
        for (s in 0L..300L) {
            if (s % 31 == 0L) m.motion(SAN, s * GIAY)
            assertEquals("giây $s", SAN, m.big(s * GIAY))
        }
    }

    @Test fun haiNoiCungDongThiGiuNoiTruocToiKhiHet() {
        val m = man()
        m.motion(SAN, 0)
        m.motion(KHO, 20 * GIAY)
        assertEquals("Sân lên trước nên giữ chỗ", SAN, m.big(20 * GIAY))
        assertEquals("cả hai đều viền vàng", setOf(SAN, KHO), m.moving(20 * GIAY))
        assertEquals("Sân hết thì tới Kho", KHO, m.big(giu))
        assertEquals("Kho cũng hết thì về hình cũ", OWN, m.big(20 * GIAY + giu))
    }

    @Test fun anhBamThiTheoAnh() {
        val m = man()
        m.pick(CONG, 0)
        assertEquals(CONG, m.big(0))
        assertEquals("không có gì thì giữ mãi", CONG, m.big(3600 * GIAY))
        m.motion(SAN, 4000 * GIAY)
        assertEquals(SAN, m.big(4000 * GIAY))
        assertEquals("hết chuyển động thì về đúng hình anh đã bấm", CONG, m.big(4000 * GIAY + giu))
    }

    /** Đang có người ở Sân mà bấm xem Kho: phải được xem Kho, không bị giật lại ngay. */
    @Test fun vuaBamThiChuyenDongKhongCuopHinh() {
        val m = man()
        m.motion(SAN, 0)
        m.pick(KHO, 5 * GIAY)
        m.motion(CONG, 10 * GIAY)
        m.motion(SAN, 31 * GIAY)
        for (s in listOf(5, 10, 31, 44)) assertEquals("giây $s", KHO, m.big(s * GIAY))
        assertEquals("ô khác vẫn viền vàng cho anh biết", setOf(SAN, CONG), m.moving(31 * GIAY))
        assertEquals("đủ lâu rồi mà vẫn còn động thì mới lên", true, m.big(5 * GIAY + giu) in setOf(SAN, CONG))
    }

    @Test fun luoiDeuThiChuyenDongChiVienVang() {
        val m = man()
        m.even = true
        m.motion(SAN, 0)
        assertTrue("đang xem lưới thì không tự đổi bố cục", m.even)
        assertEquals(setOf(SAN), m.moving(0))
        m.pick(KHO, 1 * GIAY)
        assertFalse("bấm một ô trong lưới là phóng lớn ô đó", m.even)
        assertEquals(KHO, m.big(1 * GIAY))
    }

    @Test fun matMayDangDongThiKhongGiuOTrong() {
        val m = man()
        m.motion(SAN, 0)
        m.motion(KHO, 1 * GIAY)
        m.gone(SAN)
        assertEquals("Sân mất thì nhường cho Kho", KHO, m.big(2 * GIAY))
        assertEquals(setOf(KHO), m.moving(2 * GIAY))
        m.pick(CONG, 100 * GIAY)
        m.gone(CONG)
        assertEquals("ô anh tự chọn thì vẫn để đó, ghi rõ là mất kết nối", CONG, m.big(200 * GIAY))
    }

    @Test fun boMayDangLonThiVeMayNay() {
        val m = man()
        m.pick(CONG, 0)
        m.motion(SAN, 0)
        m.set(listOf(KHO))
        assertEquals(OWN, m.big(100 * GIAY))
        assertEquals("máy đã bỏ thì thôi viền vàng", emptySet<String>(), m.moving(1 * GIAY))
        m.motion(SAN, 200 * GIAY) // tin tới trễ của máy vừa bỏ
        assertEquals(OWN, m.big(200 * GIAY))
        m.pick(KHO, 300 * GIAY)
        m.set(listOf(KHO, SAN))
        assertEquals("thêm máy khác không làm đổi hình đang xem", KHO, m.big(301 * GIAY))
    }

    @Test fun luoiVuaVoiManHinhNgang() {
        val muon = listOf(1 to Grid(1, 1), 2 to Grid(2, 1), 3 to Grid(2, 2), 4 to Grid(2, 2), 5 to Grid(3, 2), 6 to Grid(3, 2), 7 to Grid(3, 3), 9 to Grid(3, 3), 10 to Grid(4, 3))
        for ((n, g) in muon) assertEquals("$n ô", g, gridFor(n))
    }
}

/** Chữ trên ô: phải phân biệt được máy mất, máy đang tạm dừng và máy không cho xem. */
class TileTextTest {
    private val vn = ZoneId.of("Asia/Ho_Chi_Minh")
    private fun luc(chu: String) = LocalDateTime.parse(chu).atZone(vn).toInstant().toEpochMilli()
    private fun chu(tinhTrang: String, tu: String = "2027-01-05T13:05:40", nay: String = "2027-01-05T18:00:00", noi: ZoneId = vn) = tileText(tinhTrang, luc(tu), luc(nay), noi)

    @Test fun chiCoHinhThatMoiDuocHienHinh() {
        assertEquals(null, chu("live"))
        assertTrue(tileShowsPicture("live"))
        val khac = listOf("connecting", "paused", "no_picture", "lost", "refused", "mot-ban-sau-nay-moi-co")
        for (s in khac) {
            assertFalse("$s mà vẫn để hình cũ", tileShowsPicture(s))
            assertTrue("$s phải có chữ", !chu(s).isNullOrBlank())
        }
        assertEquals("mỗi tình trạng một câu khác nhau", 5, khac.take(5).map { chu(it) }.toSet().size)
    }

    @Test fun matKetNoiThiGhiTuMayGio() {
        assertEquals("Mất kết nối từ 13:05", chu("lost"))
        assertEquals("sang ngày khác thì phải ghi ngày", "Mất kết nối từ 23:10 ngày 31/12", chu("lost", tu = "2026-12-31T23:10:00", nay = "2027-01-01T00:20:00"))
        assertEquals("Mất kết nối từ 07:05", chu("lost", noi = ZoneId.of("Europe/Paris")))
        assertNotNull(chu("lost", nay = "2027-01-05T13:05:40"))
    }
}
