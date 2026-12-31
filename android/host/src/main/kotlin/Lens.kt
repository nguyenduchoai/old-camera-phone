package ai.bizino.camera.host

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Matrix
import android.os.Handler
import android.os.HandlerThread
import android.os.SystemClock
import android.util.Log
import android.util.Range
import android.util.Size
import android.view.Surface
import androidx.camera.core.Camera
import androidx.camera.core.CameraSelector
import androidx.camera.core.CameraState
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.core.resolutionselector.AspectRatioStrategy
import androidx.camera.core.resolutionselector.ResolutionSelector
import androidx.camera.core.resolutionselector.ResolutionStrategy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.core.content.ContextCompat
import androidx.lifecycle.LifecycleOwner
import com.google.common.util.concurrent.ListenableFuture
import java.io.ByteArrayOutputStream
import java.util.concurrent.Executors
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import org.json.JSONObject

/** Lỗi nói được cho người xem hiểu, hiện nguyên văn trên máy xem. */
class Refused(message: String) : Exception(message)

/**
 * Mở và chỉnh máy ảnh. Mọi hàm chạy trên luồng chính; riêng hình và ảnh ra ở luồng nền.
 * Không biết gì về mạng.
 */
class Lens(private val context: Context, private val owner: LifecycleOwner, private val out: Output) {
    interface Output {
        fun frame(data: ByteArray, micros: Long)
        fun motion(jpeg: ByteArray)
        fun peek(image: Bitmap)
        fun changed()
        fun trouble(message: String?)
    }

    @Volatile var front = false // luồng canh chuyển động cũng đọc
        private set
    var quality = Quality.MEDIUM
        private set
    var capturing = false
        private set
    var torch: Boolean? = null // null: ống kính này không có đèn
        private set
    @Volatile var zoom = 1.0
        private set
    var zoomMax = 1.0
        private set
    var sensorTurn = 0
        private set

    /** Có người đang nhìn màn hình Host thì mới tốn công dựng ảnh xem trước. */
    @Volatile var peeking = false

    /** Góc xoay đang dùng, để ảnh sự kiện đứng thẳng. */
    @Volatile var rotation = 0

    private val main = ContextCompat.getMainExecutor(context)
    private val codecThread = HandlerThread("nen-hinh").apply { start() }
    private val codecHandler = Handler(codecThread.looper)
    private val looker = Executors.newSingleThreadExecutor()
    private val clock = FrameClock()
    private var provider: ProcessCameraProvider? = null
    private var camera: Camera? = null
    @Volatile private var encoder: Encoder? = null
    private var zoomBase = 1.0

    private val detector = MotionDetector()
    private val gate = PersonGate()
    private val people = People(context)
    @Volatile private var area = WatchArea()
    private var applied: View? = null
    @Volatile private var forget = false
    private var lookedAt = 0L
    private var peekedAt = 0L

    fun start(front: Boolean, quality: Quality, done: (Exception?) -> Unit) {
        this.front = front
        this.quality = quality
        val f = ProcessCameraProvider.getInstance(context)
        f.addListener({
            try {
                provider = f.get()
                if (!has(this.front)) this.front = !this.front
                resume()
                done(null)
            } catch (e: Exception) {
                done(e)
            }
        }, main)
    }

    private fun selector(front: Boolean) = if (front) CameraSelector.DEFAULT_FRONT_CAMERA else CameraSelector.DEFAULT_BACK_CAMERA
    private fun has(front: Boolean) = provider?.hasCamera(selector(front)) == true

    /** Dùng độ nhạy và vùng canh chủ vừa đặt; có tác dụng từ lần nhìn kế tiếp. */
    fun watch(settings: JSONObject) {
        area = WatchArea.of(settings)
    }

    /** Chỉ ghi sự kiện khi thấy người, hay ghi mọi chuyển động. */
    fun onlyPeople(on: Boolean) {
        gate.on = on
        if (on) people.open() else people.close()
    }

    fun requestKeyframe() {
        encoder?.requestKeyframe()
    }

    fun pause() {
        close()
        capturing = false
        out.changed()
    }

    fun resume() {
        open()
        capturing = true
        out.changed()
    }

    fun setFront(front: Boolean) {
        if (front == this.front) return
        if (!has(front)) throw Refused("Máy chỉ có một ống kính")
        change({ this.front = front }, { this.front = !front })
    }

    fun setQuality(q: Quality) {
        val old = quality
        if (q != old) change({ quality = q }, { quality = old })
    }

    private fun change(apply: () -> Unit, undo: () -> Unit) {
        apply()
        if (capturing) {
            try {
                open()
            } catch (e: Exception) {
                Log.w("Lens", "không mở được theo thiết lập mới", e)
                undo()
                open()
                throw Refused("Máy không nhận thiết lập này")
            }
        }
        out.changed()
    }

    fun setTorch(on: Boolean): ListenableFuture<Void> {
        val c = camera ?: throw Refused("Đang tạm dừng quay")
        if (torch == null) throw Refused("Ống kính này không có đèn")
        return c.cameraControl.enableTorch(on).also { f ->
            f.addListener({
                if (runCatching { f.get() }.isSuccess && camera === c) {
                    torch = on
                    forget = true
                    out.changed()
                }
            }, main)
        }
    }

    fun setZoom(times: Double): ListenableFuture<Void> {
        val c = camera ?: throw Refused("Đang tạm dừng quay")
        if (times > zoomMax) throw Refused(if (zoomMax > 1) "Máy chỉ phóng tới $zoomMax lần" else "Máy không phóng to được")
        return c.cameraControl.setZoomRatio((times * zoomBase).toFloat()).also { f ->
            f.addListener({
                if (runCatching { f.get() }.isSuccess && camera === c) {
                    zoom = times
                    forget = true
                    out.changed()
                }
            }, main)
        }
    }

    private fun close() {
        camera?.cameraInfo?.cameraState?.removeObservers(owner)
        camera = null
        provider?.unbindAll()
        torch = null
        zoom = 1.0
        zoomMax = 1.0
        forget = true
    }

    @SuppressLint("RestrictedApi")
    private fun open() {
        val p = provider ?: throw Refused("Máy ảnh chưa sẵn sàng")
        close()
        val want = Size(quality.width, quality.height)
        val aspect = if (quality.width * 3 == quality.height * 4) AspectRatioStrategy.RATIO_4_3_FALLBACK_AUTO_STRATEGY else AspectRatioStrategy.RATIO_16_9_FALLBACK_AUTO_STRATEGY
        fun near(s: Size) = ResolutionSelector.Builder().setAspectRatioStrategy(aspect)
            .setResolutionStrategy(ResolutionStrategy(s, ResolutionStrategy.FALLBACK_RULE_CLOSEST_LOWER_THEN_HIGHER)).build()

        val preview = Preview.Builder().setResolutionSelector(near(want)).setTargetRotation(Surface.ROTATION_0)
            .setTargetFrameRate(Range(min(15, quality.fps), max(15, quality.fps))).build()
        val q = quality
        preview.setSurfaceProvider(main) { request ->
            val e = try {
                Encoder(request.resolution, q, codecHandler, { data, us -> out.frame(data, clock.steady(us)) }) { fail ->
                    Log.e("Lens", "bộ nén hỏng", fail)
                    main.execute { if (capturing) runCatching { open() }.onFailure { out.trouble("Bộ nén hình của máy bị lỗi") } }
                }
            } catch (e: Exception) {
                Log.e("Lens", "không dựng được bộ nén ${request.resolution}", e)
                request.willNotProvideSurface()
                out.trouble("Máy không nén được hình cỡ ${request.resolution.width}×${request.resolution.height}")
                return@setSurfaceProvider
            }
            encoder = e
            request.provideSurface(e.surface, main) {
                if (encoder === e) encoder = null
                e.release()
            }
        }
        val look = ImageAnalysis.Builder().setResolutionSelector(near(Size(1280, 720))).setTargetRotation(Surface.ROTATION_0)
            .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST).build()
        look.setAnalyzer(looker, ::look)

        val c = p.bindToLifecycle(owner, selector(front), preview, look)
        camera = c
        val info = c.cameraInfo
        sensorTurn = info.getSensorRotationDegrees(Surface.ROTATION_0)
        torch = if (info.hasFlashUnit()) false else null
        info.zoomState.value?.let {
            zoomBase = max(1.0, it.minZoomRatio.toDouble())
            zoomMax = max(1.0, floor(min(10.0, it.maxZoomRatio / zoomBase) * 10) / 10)
        }
        info.cameraState.observe(owner) { st ->
            out.trouble(when (st.error?.code) {
                null -> null
                CameraState.ERROR_CAMERA_IN_USE, CameraState.ERROR_MAX_CAMERAS_IN_USE -> "App khác đang dùng máy ảnh"
                CameraState.ERROR_CAMERA_DISABLED -> "Máy ảnh đang bị khoá trong cài đặt"
                CameraState.ERROR_DO_NOT_DISTURB_MODE_ENABLED -> "Tắt chế độ Không làm phiền để mở được máy ảnh"
                else -> "Máy ảnh đang lỗi, app tự thử lại"
            })
        }
    }

    private fun look(image: ImageProxy) = image.use {
        val now = SystemClock.elapsedRealtime()
        if (forget) {
            forget = false
            detector.reset()
        }
        if (peeking && now - peekedAt >= 500) {
            peekedAt = now
            out.peek(upright(image, 480))
        }
        if (now - lookedAt < 250) return@use
        lookedAt = now
        configure(View(area, front, zoom, image.width, image.height))
        val moved = detector.check(shrink(image), now)
        if (moved) Log.i("Lens", "có chuyển động")
        if (gate.look(moved, now) { people.score(forPeople(image)).also { Log.d("Lens", "điểm có người $it") } }) {
            Log.i("Lens", "ghi sự kiện")
            val jpeg = ByteArrayOutputStream()
            upright(image, 1280).compress(Bitmap.CompressFormat.JPEG, 80, jpeg)
            out.motion(jpeg.toByteArray())
        }
    }

    /** Những thứ quyết định chỗ nào phải bỏ qua. */
    private data class View(val area: WatchArea, val front: Boolean, val zoom: Double, val width: Int, val height: Int)

    private fun configure(v: View) {
        if (v == applied) return
        applied = v
        detector.configure(v.area.sensitivity, v.area.ignoredPixels(v.front, v.zoom, v.width, v.height))
    }

    /** Hình nhỏ, đứng thẳng, đã che chỗ chủ bảo bỏ qua. Che trước khi xoay vì vùng canh tính theo chiều của ống kính. */
    private fun forPeople(image: ImageProxy): Bitmap {
        val b = upright(image, 480, 0)
        val skip = applied?.let { it.area.ignoredPixels(it.front, it.zoom, it.width, it.height) }
        if (skip != null) {
            val pixels = IntArray(b.width * b.height)
            b.getPixels(pixels, 0, b.width, 0, 0, b.width, b.height)
            erase(pixels, b.width, b.height, skip)
            b.setPixels(pixels, 0, b.width, 0, 0, b.width, b.height)
        }
        return if (rotation == 0) b else Bitmap.createBitmap(b, 0, 0, b.width, b.height, Matrix().apply { postRotate(rotation.toFloat()) }, true)
    }

    private fun upright(image: ImageProxy, longest: Int, rotation: Int = this.rotation): Bitmap {
        val b = image.toBitmap()
        val scale = min(1f, longest.toFloat() / max(b.width, b.height))
        return Bitmap.createBitmap(b, 0, 0, b.width, b.height, Matrix().apply { postScale(scale, scale); postRotate(rotation.toFloat()) }, true)
    }

    /** Lấy trung bình 9 điểm trong mỗi ô, vì một điểm đơn lẻ quá nhiễu khi trời tối. */
    private fun shrink(image: ImageProxy): IntArray {
        val y = image.planes[0]
        val b = y.buffer
        val w = MotionDetector.WIDTH
        val h = MotionDetector.HEIGHT
        return IntArray(w * h) { k ->
            var sum = 0
            for (n in 0 until 9) {
                val px = ((k % w + (n % 3 + 0.5) / 3) * image.width / w).toInt()
                val py = ((k / w + (n / 3 + 0.5) / 3) * image.height / h).toInt()
                sum += b.get(py * y.rowStride + px * y.pixelStride).toInt() and 255
            }
            (sum / 9.0).roundToInt()
        }
    }

    fun shutdown() {
        capturing = false
        close()
        looker.shutdown()
        people.close()
        codecHandler.postDelayed({ codecThread.quitSafely() }, 1000) // chờ máy ảnh trả lại bộ nén
    }
}

/**
 * Giờ trên khung hình của hai ống kính có thể tính từ hai mốc khác nhau. Khi giờ của máy ảnh không
 * khớp thời gian đã trôi thì nối tiếp theo đồng hồ thật, để giờ không lùi và hình không bị dồn trễ.
 */
class FrameClock(private val real: () -> Long = { SystemClock.elapsedRealtimeNanos() / 1000 }) {
    private var last = 0L
    private var lastReal = 0L
    private var shift = 0L

    @Synchronized
    fun steady(us: Long): Long {
        val now = real()
        val passed = now - lastReal
        var t = us + shift
        if (t <= last || kotlin.math.abs(t - last - passed) > 1_000_000) {
            t = last + max(1_000, passed)
            shift = t - us
        }
        last = t
        lastReal = now
        return t
    }
}
