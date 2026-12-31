package ai.bizino.camera.host

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ScreenRulesTest {
    @Test fun macDinhDongVaPhaiDuCaHaiKhoa() {
        val g = ScreenGate()
        assertFalse("mới cài app", g.open)
        g.granted = true
        assertFalse("mới có quyền Trợ năng, chưa bật công tắc", g.open)
        g.wanted = true
        assertTrue("đủ cả hai", g.open)
        g.granted = false
        assertFalse("Android thu quyền", g.open)
        g.granted = true
        g.wanted = false
        assertFalse("người dùng tắt công tắc", g.open)
    }

    @Test fun chamDungChoVaKhongRaNgoaiManHinh() {
        // Màn trong của Fold 4 khi mở ra, và màn ngoài khi gập lại.
        for ((rong, cao) in listOf(1812 to 2176, 904 to 2316)) {
            assertEquals(0f, pixel(0.0, rong), 0f)
            assertEquals(rong / 2f, pixel(0.5, rong), 1f)
            assertEquals(cao / 4f, pixel(0.25, cao), 1f)
            // Điểm cuối cùng trên màn hình là size - 1; chạm vào size là ra ngoài, Android bỏ cả thao tác.
            assertEquals((rong - 1).toFloat(), pixel(1.0, rong), 0f)
            assertEquals((cao - 1).toFloat(), pixel(1.0, cao), 0f)
        }
    }

    @Test fun khongChupNhanhHonMucAndroidCho() {
        val p = ScreenPace()
        assertEquals("lần đầu chụp ngay", 0L, p.next(10_000))
        val luc = mutableListOf(10_000L)
        for (now in listOf(10_050L, 10_400L, 10_700L)) luc += now + p.next(now)
        luc.zipWithNext().forEach { (a, b) ->
            assertTrue("hai lần chụp cách nhau ${b - a} ms", b - a >= 333)
            assertTrue("chờ quá lâu: ${b - a} ms", b - a <= 400)
        }
        assertEquals("nghỉ lâu rồi thì chụp ngay", 0L, p.next(60_000))
    }
}
