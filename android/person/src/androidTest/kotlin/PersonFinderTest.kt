package ai.bizino.camera.person

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.SystemClock
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith

private const val NGUONG = 0.4f // cùng ngưỡng với PersonGate của Host

/** Chạy trên máy có Snapdragon 8+ Gen 1 (Fold 4). Cài thành gói riêng, không đụng tới app Host trên máy. */
@RunWith(AndroidJUnit4::class)
class PersonFinderTest {
    private val may = InstrumentationRegistry.getInstrumentation()
    private val coNguoi = listOf("nguoi-281032.jpg", "nguoi-397133.jpg", "nguoi-66231.jpg")
    private val khongNguoi = listOf("khong-232088.jpg", "khong-29596.jpg", "khong-446522.jpg")

    private fun anh(ten: String): Bitmap = may.context.assets.open(ten).use(BitmapFactory::decodeStream)

    private fun kiemDungSai(f: PersonFinder) {
        for (t in coNguoi) f.score(anh(t)).let { assertTrue("$t có người, được $it", it in NGUONG..1f) }
        for (t in khongNguoi) f.score(anh(t)).let { assertTrue("$t không có ai, được $it", it >= 0f && it < NGUONG) }
    }

    @Test fun chayBangNpuVaNhanDung() = PersonFinder.open(may.targetContext).use {
        assertTrue("phải chạy bằng NPU", it.onNpu)
        kiemDungSai(it)
    }

    /** CPU của Fold 4 cần khoảng 29 ms: dưới 15 ms mới chắc là NPU làm thật, không phải lặng lẽ rơi về CPU. */
    @Test fun npuNhanhHonHanCpu() = PersonFinder.open(may.targetContext).use { f ->
        val a = anh(coNguoi[0]).let { Bitmap.createScaledBitmap(it, 1280, 720, true) } // cỡ hình Host đưa vào
        repeat(5) { f.score(a) }
        val mot = List(40) { SystemClock.elapsedRealtimeNanos().let { t -> f.score(a); (SystemClock.elapsedRealtimeNanos() - t) / 1e6 } }.sorted()[20]
        assertTrue("mỗi ảnh $mot ms", mot < 15)
    }

    /** Máy cũ khác không có NPU này: vẫn nhận người được. */
    @Test fun khongCoNpuThiDungCpuVanNhanDung() = PersonFinder.open(may.targetContext, npu = false).use {
        assertFalse(it.onNpu)
        kiemDungSai(it)
    }

    /** Host bật tắt công tắc hay khởi động lại dịch vụ thì mô hình đóng mở nhiều lần. */
    @Test fun dongMoNhieuLanVanChay() {
        repeat(5) { lan ->
            PersonFinder.open(may.targetContext).use {
                assertTrue("lần $lan phải chạy bằng NPU", it.onNpu)
                assertTrue("lần $lan", it.score(anh(coNguoi[1])) >= NGUONG)
            }
        }
    }
}
