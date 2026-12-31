package ai.bizino.camera.host

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

private const val GIAY = 1_000L
private const val NHIP = 250L // Host nhìn 4 khung mỗi giây

class PersonGateTest {
    private val gate = PersonGate().apply { on = true }
    private var soLanNhan = 0

    /**
     * Chạy từ [tu] tới trước [toi]; [dong] là những giờ bộ bắt chuyển động báo, [diem] là điểm có người lúc đó.
     * Trả về giờ của các sự kiện được ghi.
     */
    private fun chay(tu: Long = 0, toi: Long, dong: Set<Long> = emptySet(), diem: (Long) -> Float?): List<Long> =
        (tu until toi step NHIP).filter { t -> gate.look(t in dong, t) { soLanNhan++; diem(t) } }

    /** Mặc định tắt: mọi máy đang dùng giữ nguyên như cũ và không tốn công nhận hình. */
    @Test fun macDinhTatThiBaoMoiChuyenDongNhuCu() {
        val cu = PersonGate()
        for (moved in listOf(true, false)) assertEquals(moved, cu.look(moved, 0) { soLanNhan++; 0f })
        assertEquals(0, soLanNhan)
    }

    @Test fun khongCoChuyenDongThiKhongGoiMoHinh() {
        assertEquals(emptyList<Long>(), chay(toi = 600 * GIAY) { 0.95f })
        assertEquals(0, soLanNhan)
    }

    @Test fun chuyenDongKhongCoNguoiThiKhongBao() {
        assertEquals(emptyList<Long>(), chay(toi = 120 * GIAY, dong = setOf(0, 30 * GIAY, 60 * GIAY)) { 0.2f })
        assertTrue("phải có nhìn thật", soLanNhan > 0)
    }

    @Test fun coNguoiThiBaoTrongMotGiayVaChiMotLan() {
        val bao = chay(toi = 25 * GIAY, dong = setOf(2 * GIAY)) { 0.8f }
        assertEquals(1, bao.size)
        assertTrue("báo lúc ${bao[0]}", bao[0] in 2 * GIAY..3 * GIAY)
    }

    /** Rèm bay, rồi người mới vào: bộ bắt chuyển động đang nghỉ 30 giây nên sẽ không báo thêm lần nào. */
    @Test fun nguoiVaoSauVanThay() {
        for (vao in listOf(5, 15, 28)) {
            val g = PersonGateTest()
            val bao = g.chay(toi = 31 * GIAY, dong = setOf(0)) { if (it >= vao * GIAY) 0.8f else 0.05f }
            assertEquals("vào lúc giây $vao", 1, bao.size)
            assertTrue("vào lúc giây $vao, báo lúc ${bao[0]}", bao[0] in vao * GIAY..(vao + 1) * GIAY)
        }
    }

    @Test fun hetNuaPhutKhongThayAiThiThoiNhin() {
        chay(toi = 31 * GIAY, dong = setOf(0)) { 0.05f }
        val truoc = soLanNhan
        chay(tu = 31 * GIAY, toi = 300 * GIAY) { 0.05f }
        assertEquals(truoc, soLanNhan)
    }

    /** Mô hình thỉnh thoảng nhìn nhầm đúng một khung (áo treo, bóng đổ): phải thấy hai lần trong một giây. */
    @Test fun motKhungLoeLenThiKhongTinh() {
        assertEquals("một khung", emptyList<Long>(), PersonGateTest().chay(toi = 30 * GIAY, dong = setOf(0)) { if (it == 5 * GIAY) 0.9f else 0.05f })
        assertEquals("hai khung cách nhau 5 giây", emptyList<Long>(),
            PersonGateTest().chay(toi = 30 * GIAY, dong = setOf(0)) { if (it == 5 * GIAY || it == 10 * GIAY) 0.9f else 0.05f })
        assertEquals("hụt một khung ở giữa vẫn tính", 1,
            PersonGateTest().chay(toi = 30 * GIAY, dong = setOf(0)) { if (it == 5 * GIAY || it == 5 * GIAY + 2 * NHIP) 0.9f else 0.05f }.size)
    }

    /** Ngưỡng 0,4: trên 200 ảnh mẫu thấy 98 trong 100 ảnh có người, nhầm 3 trong 100 ảnh không có. */
    @Test fun nguongCoNguoi() {
        assertEquals(0, PersonGateTest().chay(toi = 30 * GIAY, dong = setOf(0)) { 0.39f }.size)
        assertEquals(1, PersonGateTest().chay(toi = 30 * GIAY, dong = setOf(0)) { 0.4f }.size)
    }

    /** Người ở trong nhà cả buổi: báo thưa như cũ, không dồn dập theo từng khung. */
    @Test fun nguoiOLauThiNuaPhutMoiBaoMotLan() {
        val bao = chay(toi = 120 * GIAY, dong = setOf(0, 30 * GIAY, 60 * GIAY, 90 * GIAY)) { 0.8f }
        assertEquals("$bao", 4, bao.size)
        bao.zipWithNext { a, b -> assertTrue("$bao", b - a >= 30 * GIAY) }
    }

    /** Không nhận được hình thì thà báo thừa còn hơn bỏ sót: trở lại báo mọi chuyển động. */
    @Test fun moHinhHongThiBaoNhuCu() {
        val dong = setOf(0, 30 * GIAY, 60 * GIAY)
        assertEquals(dong.toList(), chay(toi = 90 * GIAY, dong = dong) { null })
    }

    @Test fun moHinhHongGiuaChungThiBaoNgayMotLan() {
        val bao = chay(toi = 30 * GIAY, dong = setOf(0)) { if (it < 4 * GIAY) 0.05f else null }
        assertEquals(listOf(4 * GIAY), bao)
    }

    @Test fun tatCongTacGiuaChungThiVeNhuCuNgay() {
        chay(toi = 2 * GIAY, dong = setOf(0)) { 0.05f }
        gate.on = false
        soLanNhan = 0
        assertEquals(listOf(30 * GIAY), chay(tu = 2 * GIAY, toi = 40 * GIAY, dong = setOf(30 * GIAY)) { 0.9f })
        assertEquals(0, soLanNhan)
    }
}

class EraseTest {
    /** Nửa trái là chỗ chủ bảo bỏ qua. */
    private val nuaTrai = BooleanArray(MotionDetector.WIDTH * MotionDetector.HEIGHT) { it % MotionDetector.WIDTH < MotionDetector.WIDTH / 2 }

    @Test fun choBoQuaBiCheChoConLaiGiuNguyen() {
        for ((rong, cao) in listOf(320 to 180, 1280 to 720, 640 to 480)) {
            val goc = IntArray(rong * cao) { 0xFF000000.toInt() or it * 7919 }
            val anh = goc.copyOf()
            erase(anh, rong, cao, nuaTrai)
            val trai = anh.indices.filter { it % rong < rong / 2 }
            assertEquals("$rong x $cao, phần che phải là một màu trơn", 1, trai.map { anh[it] }.toSet().size)
            assertTrue("$rong x $cao, phần còn lại", anh.indices.all { it % rong < rong / 2 || anh[it] == goc[it] })
        }
    }

    @Test fun canhCaKhungThiKhongChe() {
        val goc = IntArray(320 * 180) { it }
        val anh = goc.copyOf()
        erase(anh, 320, 180, null)
        assertArrayEquals(goc, anh)
    }
}

class PatienceTest {
    @Test fun nhanKipThiTraDiem() = assertEquals(0.7f, Patience(5_000).ask { 0.7f }!!, 0f)

    @Test fun loiThiCoiNhuKhongNhanDuoc() = assertNull(Patience(5_000).ask { error("NPU từ chối") })

    /** NPU treo: việc canh chuyển động không được đứng theo, việc mới không dồn lại phía sau, và hết treo thì nhận tiếp. */
    @Test(timeout = 20_000) fun treoThiBoQuaKhongXepHangHetTreoThiChayTiep() {
        val tha = CountDownLatch(1)
        val p = Patience(50)
        var chenVao = false
        try {
            assertNull(p.ask { tha.await(15, TimeUnit.SECONDS); 0.9f })
            assertNull("việc trước còn treo", p.ask { chenVao = true; 0.9f })
        } finally {
            tha.countDown()
        }
        var diem: Float? = null
        while (diem == null) diem = p.ask { 0.5f }
        assertEquals(0.5f, diem, 0f)
        assertEquals("khung hình cũ không được nhận muộn", false, chenVao)
    }
}
