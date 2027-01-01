package ai.bizino.camera.host

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Collections
import java.util.concurrent.CountDownLatch
import java.util.concurrent.CyclicBarrier
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import kotlin.concurrent.thread

private const val GIAY = 1_000L

/**
 * Máy yếu: hỏi máy giúp trước, không được thì tự nhận bằng CPU, vẫn không được thì trả null để Host báo luôn.
 * Advice().score(giờ, máyGiúp hoặc null khi không có ai giúp, tựNhận)
 */
class AdviceTest {
    private val hoi = Advice()
    private val gioHoi = mutableListOf<Long>()
    private var tuNhan = 0

    private fun nhin(gio: Long, giup: () -> Float?, cpu: Float? = 0.2f) =
        hoi.score(gio, { gioHoi += gio; giup() }, { tuNhan++; cpu })

    @Test fun mayGiupTraLoiThiKhongTonCongCuaMayYeu() {
        for (diem in listOf(0f, 0.61f, 1f)) assertEquals(diem, nhin(0, { diem })!!, 0f)
        assertEquals(0, tuNhan)
    }

    @Test fun mayGiupKhongTraLoiThiTuNhanNgayTrenKhungDo() {
        assertEquals(0.8f, nhin(0, { null }, cpu = 0.8f)!!, 0f)
        assertEquals("mất mạng là một lỗi ném ra, không phải null", 0.8f, nhin(250, { error("mất mạng") }, cpu = 0.8f)!!, 0f)
        assertEquals(2, tuNhan)
    }

    @Test fun khongAiGiupThiTuNhan() {
        assertEquals(0.8f, hoi.score(0, null) { 0.8f }!!, 0f)
        assertNull(hoi.score(250, null) { null })
    }

    /** Cả hai đều chịu thua thì luật cũ phải báo chuyển động đó, không được im. */
    @Test fun khongDauNhanDuocThiVanBaoChuyenDong() {
        val canh = PersonGate().apply { on = true }
        assertTrue(canh.look(true, 0) { nhin(0, { null }, cpu = null) })
    }

    /** Máy giúp đã tắt thì mỗi lần hỏi là phí gần nửa giây: hỏng liền ba lần thì nghỉ hỏi 30 giây. */
    @Test fun hongLienBaLanThiNghiHoiNuaPhut() {
        for (gio in 0 until 35 * GIAY step 250) assertEquals(0.2f, nhin(gio, { null })!!, 0f)
        val dau = gioHoi.filter { it < 20 * GIAY }
        assertEquals(listOf(0L, 250L, 500L), dau)
        val hoiLai = gioHoi.first { it > 500 }
        assertTrue("hỏi lại lúc $hoiLai", hoiLai in 30 * GIAY..31 * GIAY)
    }

    @Test fun mayGiupKhoeLaiThiDungTiep() {
        for (gio in 0 until 3 * GIAY step 250) nhin(gio, { null })
        gioHoi.clear()
        tuNhan = 0
        for (gio in 31 * GIAY until 40 * GIAY step 250) assertEquals(0.9f, nhin(gio, { 0.9f })!!, 0f)
        assertEquals(36, gioHoi.size)
        assertEquals(0, tuNhan)
    }

    /** Mạng chập chờn mà vẫn có lúc trả lời thì chưa phải là hỏng. */
    @Test fun hongKhongLienNhauThiVanHoi() {
        var lan = 0
        for (gio in 0 until 20 * GIAY step 250) nhin(gio, { if (++lan % 3 == 0) 0.1f else null })
        assertEquals(80, gioHoi.size)
    }

    /** Chủ thấy hỏng nên tắt giúp rồi bật lại: phải thử ngay, không bắt chờ hết nửa phút. */
    @Test fun tatGiupRoiBatLaiThiHoiNgay() {
        for (gio in 0 until 2 * GIAY step 250) nhin(gio, { null })
        hoi.score(2 * GIAY, null) { 0.2f }
        gioHoi.clear()
        assertEquals(0.9f, nhin(2 * GIAY + 250, { 0.9f })!!, 0f)
        assertEquals(1, gioHoi.size)
    }
}

/**
 * Máy giúp: một mô hình dùng cho camera của chính nó (own) và cho máy khác hỏi (guest).
 * Cả hai trả null khi không nhận được. Với camera nhà, null nghĩa là báo thừa một sự kiện, nên không được null chỉ vì khách đang hỏi.
 */
class TurnsTest {
    private fun choNguoiXepHang(t: Thread) {
        val het = System.nanoTime() + TimeUnit.SECONDS.toNanos(5)
        while (t.state != Thread.State.WAITING && t.state != Thread.State.TIMED_WAITING && System.nanoTime() < het) Thread.sleep(1)
    }

    @Test fun nhanKipThiTraDiemLoiThiTraNull() {
        val luot = Turns()
        assertEquals(0.7f, luot.own { 0.7f }!!, 0f)
        assertEquals(0.6f, luot.guest { 0.6f }!!, 0f)
        assertNull(luot.own<Float> { error("NPU từ chối") })
        assertNull(luot.guest<Float> { error("ảnh hỏng") })
        assertEquals("lỗi xong vẫn dùng tiếp được", 0.6f, luot.guest { 0.6f }!!, 0f)
    }

    /** Cảnh thật dễ hỏng nhất: bốn máy hỏi liên tục trong lúc Fold 4 nhìn cảnh trống của chính nó. */
    @Test(timeout = 60_000) fun khachHoiDonDapThiCameraNhaKhongBaoThua() {
        val luot = Turns()
        val nghi = AtomicBoolean()
        val khachXong = AtomicInteger()
        val khach = List(4) {
            thread { while (!nghi.get()) if (luot.guest { Thread.sleep(15); 0.9f } != null) khachXong.incrementAndGet() }
        }
        try {
            val canh = PersonGate().apply { on = true }
            for (khung in 0 until 80) {
                val bao = canh.look(khung == 0, khung * 250L) { luot.own { 0.05f } }
                assertFalse("khung $khung: báo thừa vì không tới lượt", bao)
                Thread.sleep(5)
            }
        } finally {
            nghi.set(true)
            khach.forEach { it.join() }
        }
        assertTrue("khách phải thật sự được nhận xen kẽ", khachXong.get() > 0)
    }

    @Test(timeout = 20_000) fun cameraNhaDiTruocKhachDangXepHang() {
        val luot = Turns()
        val thuTu = Collections.synchronizedList(mutableListOf<String>())
        val vao = CountDownLatch(1)
        val tha = CountDownLatch(1)
        val dau = thread { luot.guest { vao.countDown(); tha.await(10, TimeUnit.SECONDS); thuTu += "khách đầu"; 0f } }
        assertTrue(vao.await(5, TimeUnit.SECONDS))
        val sau = List(2) { thread { luot.guest { thuTu += "khách sau"; 0f } } }
        sau.forEach(::choNguoiXepHang)
        val nha = thread { luot.own { thuTu += "nhà"; 0f } }
        choNguoiXepHang(nha)
        tha.countDown()
        (sau + dau + nha).forEach { it.join() }
        assertEquals("$thuTu", listOf("khách đầu", "nhà"), thuTu.take(2))
    }

    /** Bốn máy cùng thấy chuyển động một lúc là chuyện thường (sấm chớp, mất điện), không phải là quá tải. */
    @Test(timeout = 20_000) fun bonMayHoiCungLucThiMayNaoCungCoDiem() {
        val luot = Turns()
        val cungLuc = CyclicBarrier(4)
        val diem = Collections.synchronizedList(mutableListOf<Float?>())
        List(4) { i -> thread { cungLuc.await(); diem += luot.guest { Thread.sleep(10); i / 10f } } }.forEach { it.join() }
        assertEquals(listOf(0f, 0.1f, 0.2f, 0.3f), diem.map { it ?: -1f }.sorted())
    }

    /** Khách chờ quá 0,4 giây thì đã bỏ đi tự nhận rồi: từ chối sớm, và đừng nhận hình cũ của họ nữa. */
    @Test(timeout = 20_000) fun dongQuaThiTuChoiSomVaKhongNhanMuon() {
        val luot = Turns()
        val vao = CountDownLatch(1)
        val tha = CountDownLatch(1)
        val muon = AtomicInteger()
        val dau = thread { luot.guest { vao.countDown(); tha.await(10, TimeUnit.SECONDS); 0f } }
        try {
            assertTrue(vao.await(5, TimeUnit.SECONDS))
            val luc = System.nanoTime()
            val traLoi = Collections.synchronizedList(mutableListOf<Float?>())
            List(30) { thread { traLoi += luot.guest { muon.incrementAndGet(); 0.9f } } }.forEach { it.join() }
            val mat = TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - luc)
            assertEquals(List<Float?>(30) { null }, traLoi.toList())
            assertTrue("chờ mất $mat ms", mat < 1_000)
        } finally {
            tha.countDown()
            dau.join()
        }
        assertEquals("dùng tiếp được", 0.5f, luot.own { 0.5f }!!, 0f)
        assertEquals("hình cũ không được nhận muộn", 0, muon.get())
    }

    /** NPU treo trong lúc nhận cho khách: camera nhà không được đứng theo, và hết treo thì chạy lại bình thường. */
    @Test(timeout = 20_000) fun khachLamTreoThiCameraNhaKhongDungTheo() {
        val luot = Turns()
        val vao = CountDownLatch(1)
        val tha = CountDownLatch(1)
        val treo = thread { luot.guest { vao.countDown(); tha.await(15, TimeUnit.SECONDS); 0f } }
        try {
            assertTrue(vao.await(5, TimeUnit.SECONDS))
            val luc = System.nanoTime()
            assertNull(luot.own { 0.9f })
            val mat = TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - luc)
            assertTrue("đứng mất $mat ms", mat < 2_000)
        } finally {
            tha.countDown()
            treo.join()
        }
        var diem: Float? = null
        while (diem == null) diem = luot.own { 0.5f }
        assertEquals(0.5f, diem, 0f)
        assertEquals(0.4f, luot.guest { 0.4f }!!, 0f)
    }
}

/** Ai cần gì: bật giúp là một lần bấm trên máy giúp, hai máy tự hiểu phần còn lại. */
class DutiesTest {
    private fun viec(chiBaoNguoi: Boolean = false, duocGiup: Boolean = false, dangGiup: Boolean = false, nong: Heat = Heat.OK) =
        duties(onlyPeople = chiBaoNguoi, helped = duocGiup, helping = dangGiup, heat = nong)

    @Test fun macDinhThiKhongLamGiThem() = assertEquals(Duties(onlyPeople = false, model = false, answers = false), viec())

    @Test fun chiBaoKhiThayNguoiThiNhuBanCu() = assertEquals(Duties(onlyPeople = true, model = true, answers = false), viec(chiBaoNguoi = true))

    /** Mô hình của máy yếu vẫn phải mở sẵn, để máy giúp vừa tắt là tự nhận được ngay. */
    @Test fun duocGiupThiChiBaoKhiThayNguoiVaGiuMoHinhDuPhong() =
        assertEquals(Duties(onlyPeople = true, model = true, answers = false), viec(duocGiup = true))

    /** Đi giúp máy khác không được đổi cách báo của camera nhà. */
    @Test fun diGiupThiMoMoHinhMaKhongDoiCachBaoCuaMinh() =
        assertEquals(Duties(onlyPeople = false, model = true, answers = true), viec(dangGiup = true))

    @Test fun nongThiThoiGiupNhungVanCanhChoMinh() {
        for (nong in listOf(Heat.HOT, Heat.TOO_HOT)) {
            assertFalse("$nong", viec(dangGiup = true, nong = nong).answers)
            assertEquals("$nong", Duties(onlyPeople = true, model = true, answers = false), viec(chiBaoNguoi = true, dangGiup = true, nong = nong))
        }
    }
}
