package ai.bizino.camera.host

import ai.bizino.camera.host.Heat.HOT
import ai.bizino.camera.host.Heat.OK
import ai.bizino.camera.host.Heat.TOO_HOT
import org.junit.Assert.assertEquals
import org.junit.Test

private const val PHUT = 60_000L

/** Mức nhiệt của Android: 3 là SEVERE (nên giảm hình, tắt đèn), 4 là CRITICAL (nên đóng máy ảnh). */
class HeatRulesTest {
    /** Đưa cùng một số đo mỗi phút trong [phut] phút, trả về mức nóng của từng phút. */
    private class Do(val r: HeatRules = HeatRules(), var now: Long = 0) {
        fun giu(doC: Double?, thermal: Int = 0, phut: Int): List<Heat> = List(phut) { r.update(doC, thermal, now).also { now += PHUT } }
        fun mot(doC: Double?, thermal: Int = 0) = giu(doC, thermal, 1)[0]
    }

    @Test fun nguongTheoNhietDoPin() {
        for ((doC, muon) in listOf(25.0 to OK, 38.0 to OK, 42.9 to OK, 43.0 to HOT, 47.9 to HOT, 48.0 to TOO_HOT, 60.0 to TOO_HOT))
            assertEquals("pin $doC độ", muon, Do().mot(doC))
    }

    @Test fun nguongTheoAndroid() {
        for ((thermal, muon) in listOf(0 to OK, 1 to OK, 2 to OK, 3 to HOT, 4 to TOO_HOT, 5 to TOO_HOT, 6 to TOO_HOT))
            assertEquals("pin mát, Android báo mức $thermal", muon, Do().mot(35.0, thermal))
    }

    @Test fun layMucNangHonTrongHaiNguon() {
        assertEquals(TOO_HOT, Do().mot(48.5, 0))
        assertEquals(TOO_HOT, Do().mot(43.5, 4))
        assertEquals(HOT, Do().mot(44.0, 1))
    }

    /** Nguội xuống dưới 40 độ và giữ đủ 5 phút mới quay lại như cũ. */
    @Test fun nguoiHanMoiTroLaiNhuCu() {
        val d = Do()
        assertEquals(HOT, d.mot(43.5))
        assertEquals("41 độ là chưa nguội hẳn", List(30) { HOT }, d.giu(41.0, phut = 30))
        assertEquals(List(5) { HOT } + OK, d.giu(39.5, phut = 6))
    }

    @Test fun quaNongThiNguoiTungNac() {
        val d = Do()
        assertEquals(TOO_HOT, d.mot(48.0))
        assertEquals("45 độ vẫn chưa được quay lại", List(30) { TOO_HOT }, d.giu(45.0, phut = 30))
        assertEquals("dưới 43 độ đủ 5 phút thì quay lại ở chất lượng thấp", List(5) { TOO_HOT } + HOT, d.giu(42.5, phut = 6))
        assertEquals("nguội hẳn", OK, d.giu(38.0, phut = 7).last())
    }

    /** Giảm chất lượng thì máy nguội đi, trả lại thì lại nóng: không được bật tắt mỗi vài phút. */
    @Test fun lenXuongQuanhNguongKhongNhapNhay() {
        val pin = Do()
        val muc = (0 until 60).map { pin.mot(if (it % 2 == 0) 43.2 else 42.6) }
        assertEquals("quanh 43 độ", List(60) { HOT }, muc)
        val may = Do()
        assertEquals("Android lúc báo nóng lúc không", List(60) { HOT }, (0 until 60).map { may.mot(35.0, if (it % 3 == 0) 3 else 0) })
    }

    /** Một số máy trả số vô nghĩa khi cảm biến hỏng: không vì thế mà dừng quay, cũng không vì thế mà bỏ qua Android. */
    @Test fun soDoVoLyThiChiTinAndroid() {
        for (doC in listOf(null, -300.0, 200.0, 3000.0)) {
            assertEquals("$doC", OK, Do().mot(doC))
            assertEquals("$doC, Android báo nóng", HOT, Do().mot(doC, 3))
        }
    }
}

class PlanTest {
    private val cao = Plan(capture = true, quality = Quality.HIGH, torch = true)

    @Test fun nongThiGiamHinhTatDenQuaNongThiDung() {
        assertEquals(cao, plan(cao, OK))
        assertEquals(Plan(capture = true, quality = Quality.LOW, torch = false), plan(cao, HOT))
        assertEquals(false, plan(cao, TOO_HOT).capture)
        assertEquals("đèn cũng phải tắt", false, plan(cao, TOO_HOT).torch)
    }

    /** Người dùng tự tạm dừng thì nóng hay nguội cũng không được tự quay. */
    @Test fun khongTuQuayKhiNguoiDungDaTamDung() {
        for (h in Heat.entries) assertEquals("$h", false, plan(cao.copy(capture = false), h).capture)
    }

    @Test fun khongBatDenGiup() {
        for (h in Heat.entries) assertEquals("$h", false, plan(cao.copy(torch = false), h).torch)
    }
}

class PowerRulesTest {
    private val on = PowerRules.Trouble()

    @Test fun matSacMotPhutThiBaoCamLaiThiThoiNgay() {
        val r = PowerRules()
        assertEquals(on, r.update(90, true, 0))
        assertEquals("vừa rút", on, r.update(90, false, 10 * PHUT))
        assertEquals("rút 59 giây", on, r.update(90, false, 11 * PHUT - 1_000))
        assertEquals(PowerRules.Trouble(unplugged = true), r.update(89, false, 11 * PHUT))
        assertEquals(PowerRules.Trouble(unplugged = true), r.update(70, false, 60 * PHUT))
        assertEquals("cắm lại", on, r.update(70, true, 61 * PHUT))
    }

    /** Ổ cắm lỏng hoặc điện nháy: mỗi lần chập là tính lại từ đầu. */
    @Test fun dienNhayKhongBao() {
        val r = PowerRules()
        repeat(60) { assertEquals("lần $it", on, r.update(90, it % 2 == 0, it * 40_000L)) }
    }

    /** Ngay từ đầu đã chạy bằng pin thì người dùng biết rồi, chỉ cần báo khi sắp hết. */
    @Test fun chuaTungCamSacThiKhongBaoMatSac() {
        val r = PowerRules()
        assertEquals(on, r.update(90, false, 0))
        assertEquals(on, r.update(60, false, 120 * PHUT))
        assertEquals(PowerRules.Trouble(low = true), r.update(20, false, 240 * PHUT))
    }

    @Test fun pinYeuTuHaiMuoiPhanTramToiKhiLenBaMuoi() {
        val r = PowerRules()
        assertEquals(on, r.update(21, true, 0))
        assertEquals("sạc yếu, vừa cắm vừa tụt pin", PowerRules.Trouble(low = true), r.update(20, true, PHUT))
        assertEquals("lên xuống quanh 20 thì không báo đi báo lại", PowerRules.Trouble(low = true), r.update(22, true, 2 * PHUT))
        assertEquals(PowerRules.Trouble(low = true), r.update(29, true, 3 * PHUT))
        assertEquals(on, r.update(30, true, 4 * PHUT))
    }

    @Test fun matSacRoiCanPinThiBaoCaHai() {
        val r = PowerRules()
        r.update(50, true, 0)
        r.update(50, false, PHUT)
        assertEquals(PowerRules.Trouble(unplugged = true, low = true), r.update(20, false, 90 * PHUT))
    }
}
