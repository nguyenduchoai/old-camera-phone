package ai.bizino.camera.host

import ai.bizino.camera.host.Heat.HOT
import ai.bizino.camera.host.Heat.OK
import ai.bizino.camera.host.Heat.TOO_HOT
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val PHUT = 60_000L

/**
 * Máy đã tháo pin, nuôi bằng nguồn gắn ở chân pin. Android vẫn đưa ra "nhiệt độ pin" và "phần trăm pin", nhưng số thứ nhất là
 * nhiệt của bo mạch, số thứ hai là số ảo. Fold 4 lúc chỉ quay đã 42,5 độ, làm nặng 44,8 độ, mà Android vẫn báo mức nhiệt 0:
 * giữ ngưỡng của viên pin thì kẹt ở hình xấu, bỏ hẳn con số thì không còn gì bảo vệ máy.
 */
class NoBatteryTest {
    private class May(var thaoPin: Boolean = true, val r: PhoneRules = PhoneRules(), var now: Long = 0) {
        fun do1(doC: Double?, thermal: Int = 0, level: Int = 80, plugged: Boolean = true): Health =
            r.update(level, plugged, doC, thermal, now, thaoPin).also { now += PHUT }
        fun giu(doC: Double?, phut: Int): List<Heat> = List(phut) { do1(doC).heat }
    }

    @Test fun nguongCuaBoMach() {
        for ((doC, muon) in listOf(42.5 to OK, 44.8 to OK, 49.9 to OK, 50.0 to HOT, 59.9 to HOT, 60.0 to TOO_HOT, 75.0 to TOO_HOT))
            assertEquals("bo mạch $doC độ", muon, May().do1(doC).heat)
    }

    /** Đúng dải nhiệt đo được trên Fold 4: quay cả ngày không được tự hạ hình. */
    @Test fun quayCaNgayODaiNhietBinhThuongThiKhongHaHinh() {
        val m = May()
        val muc = (0 until 24 * 60).map { m.do1(42.5 + it % 24 * 0.1).heat }
        assertEquals(List(24 * 60) { OK }, muc)
    }

    @Test fun nguoiDuoi47DoDuNamPhutThiTroLai() {
        val m = May()
        assertEquals(HOT, m.do1(51.0).heat)
        assertEquals("48 độ là chưa nguội hẳn", List(30) { HOT }, m.giu(48.0, 30))
        assertEquals(List(5) { HOT } + OK, m.giu(46.9, 6))
    }

    @Test fun quaNongThiNguoiTungNac() {
        val m = May()
        assertEquals(TOO_HOT, m.do1(61.0).heat)
        assertEquals("52 độ vẫn chưa được quay lại", List(30) { TOO_HOT }, m.giu(52.0, 30))
        assertEquals("dưới 50 độ đủ 5 phút thì quay lại ở chất lượng thấp", List(5) { TOO_HOT } + HOT, m.giu(49.0, 6))
        assertEquals("nguội hẳn", OK, m.giu(43.0, 7).last())
    }

    /** Máy khác có thể báo đúng: Android bảo nóng thì vẫn phải nghe, kể cả khi số đo hỏng. */
    @Test fun androidBaoNongThiVanNghe() {
        for (doC in listOf(42.5, null, -300.0, 3000.0)) {
            assertEquals("$doC, Android bình thường", OK, May().do1(doC, 0).heat)
            assertEquals("$doC, Android báo SEVERE", HOT, May().do1(doC, 3).heat)
            assertEquals("$doC, Android báo CRITICAL", TOO_HOT, May().do1(doC, 4).heat)
        }
    }

    /** Đang kẹt ở hình xấu thì bật công tắc là thoát, không phải dừng quay rồi mở lại. */
    @Test fun batCongTacLucDangKetThiTroLaiSauNamPhut() {
        val m = May(thaoPin = false)
        assertEquals(HOT, m.do1(44.8).heat)
        assertEquals("ngưỡng của pin thì 42,5 độ kẹt mãi", List(30) { HOT }, m.giu(42.5, 30))
        m.thaoPin = true
        assertEquals(List(5) { HOT } + OK, m.giu(42.5, 6))
    }

    /** Lắp pin lại mà tắt công tắc thì viên pin được bảo vệ ngay. */
    @Test fun tatCongTacThiVeNguongCuaPinNgay() {
        val m = May()
        assertEquals(OK, m.do1(44.8).heat)
        m.thaoPin = false
        assertEquals(HOT, m.do1(44.8).heat)
    }

    /** Phần trăm là số ảo; mất nguồn thật thì cả máy tắt và máy xem tự báo mất camera. */
    @Test fun khongBaoSapHetPinHayMatSac() {
        val m = May()
        m.do1(42.5, level = 32)
        for (level in listOf(32, 20, 5, 0)) repeat(10) {
            assertEquals("$level%", PowerRules.Trouble(), m.do1(42.5, level = level, plugged = false).power)
        }
    }

    @Test fun khongGoiNhietBoMachLaPin() {
        val h = May().do1(51.2)
        assertNull("máy xem ghi số này là Pin", h.celsius)
        assertEquals(51.2, h.board!!, 0.01)
        val chu = describe(h)!!
        assertTrue(chu, "51 °C" in chu)
        assertFalse(chu, chu.contains("pin", ignoreCase = true))
    }

    /** Mặc định là máy còn pin: mọi máy khác giữ nguyên ngưỡng và lời báo cũ. */
    @Test fun mayConPinGiuNguyenNhuCu() {
        fun mot(doC: Double) = PhoneRules().update(80, true, doC, 0, 0)
        for ((doC, muon) in listOf(42.9 to OK, 43.0 to HOT, 47.9 to HOT, 48.0 to TOO_HOT)) assertEquals("pin $doC độ", muon, mot(doC).heat)
        val h = mot(44.0)
        assertEquals(44.0, h.celsius!!, 0.01)
        assertNull(h.board)
        assertTrue(describe(h)!!, "pin 44 °C" in describe(h)!!)
        val r = PhoneRules()
        r.update(50, true, 35.0, 0, 0)
        r.update(50, false, 35.0, 0, PHUT)
        assertEquals(PowerRules.Trouble(unplugged = true, low = true), r.update(20, false, 35.0, 0, 3 * PHUT).power)
    }
}
