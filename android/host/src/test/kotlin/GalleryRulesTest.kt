package ai.bizino.camera.host

import ai.bizino.camera.common.Kept
import org.junit.Assert.assertEquals
import org.junit.Test
import java.time.LocalDateTime
import java.time.ZoneId

/** Máy camera tự chép đoạn có chuyển động vào thư viện ảnh của nó. */
class GalleryRulesTest {
    private val vn = ZoneId.of("Asia/Ho_Chi_Minh")
    private val mb = 1L shl 20
    private val gb = 1L shl 30

    private fun luc(gio: String) = LocalDateTime.parse(gio).atZone(vn).toInstant().toEpochMilli()
    private fun doan(gio: String, nang: Long) = Kept("Sân $gio.mp4", luc(gio), nang * mb)

    // ---- album không được tranh chỗ của phần ghi hình ----

    @Test fun mayConRongThiAlbumToiDa2GB() {
        for (dung in listOf(0L, gb, 2 * gb, 5 * gb)) assertEquals("đang dùng $dung", 2 * gb, albumLimit(dung, 100 * gb))
        assertEquals(2 * gb, albumLimit(0, 3 * gb))
    }

    /** Đầy máy là camera thôi ghi được, nên album phải tự nhỏ lại để luôn chừa 1 GB. */
    @Test fun mayGanDayThiAlbumNhoLai() {
        assertEquals(gb + gb / 2, albumLimit(gb, gb + gb / 2))
        assertEquals(gb, albumLimit(gb, gb)) // vừa đúng mức thì giữ nguyên
        assertEquals(200 * mb, albumLimit(gb, 200 * mb))
        assertEquals(0L, albumLimit(gb, 0))
        assertEquals(0L, albumLimit(100 * mb, 200 * mb)) // không bao giờ âm
    }

    // ---- hôm nay đã chép bao nhiêu ----

    @Test fun chiDemDoanCuaHomNayTheoGioMay() {
        val ds = listOf(
            doan("2027-01-04T08:00:00", 100),
            doan("2027-01-04T23:59:59", 10),
            doan("2027-01-05T00:00:00", 4),
            doan("2027-01-05T06:30:00", 5), // giờ quốc tế vẫn còn là hôm trước
            doan("2027-01-05T07:59:00", 6),
        )
        assertEquals(Today(3, 15 * mb), today(ds, luc("2027-01-05T08:00:00"), vn))
        assertEquals(Today(3, 15 * mb), today(ds.reversed(), luc("2027-01-05T23:59:59"), vn))
        assertEquals(Today(0, 0), today(ds, luc("2027-01-06T00:00:00"), vn))
        assertEquals(Today(0, 0), today(emptyList(), luc("2027-01-05T08:00:00"), vn))
    }
}
