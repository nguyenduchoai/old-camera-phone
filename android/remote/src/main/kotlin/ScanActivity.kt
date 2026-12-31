package ai.bizino.camera.remote

import ai.bizino.camera.remote.databinding.ScanBinding
import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts.RequestPermission
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.core.content.ContextCompat
import com.google.zxing.BinaryBitmap
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import java.util.concurrent.Executors

/** Quét mã QR ngay trong máy, ảnh không gửi đi đâu. */
class ScanActivity : ComponentActivity() {
    companion object {
        const val FOUND = "found"
    }

    private lateinit var ui: ScanBinding
    private val looker = Executors.newSingleThreadExecutor()
    private var done = false

    private val ask = registerForActivityResult(RequestPermission()) { ok ->
        if (ok) start() else ui.line.text = "App cần quyền máy ảnh để quét mã. Bật trong cài đặt, hoặc quay lại và nhập địa chỉ."
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        ui = ScanBinding.inflate(layoutInflater)
        setContentView(ui.root)
        if (checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) start() else ask.launch(Manifest.permission.CAMERA)
    }

    private fun start() {
        val f = ProcessCameraProvider.getInstance(this)
        f.addListener({
            try {
                val p = f.get()
                val back = CameraSelector.DEFAULT_BACK_CAMERA
                val preview = Preview.Builder().build().apply { surfaceProvider = ui.camera.surfaceProvider }
                val look = ImageAnalysis.Builder().build().apply { setAnalyzer(looker, ::look) }
                p.bindToLifecycle(this, if (p.hasCamera(back)) back else CameraSelector.DEFAULT_FRONT_CAMERA, preview, look)
            } catch (e: Exception) {
                ui.line.text = "Không mở được máy ảnh. Quay lại và nhập địa chỉ."
            }
        }, ContextCompat.getMainExecutor(this))
    }

    private fun look(image: ImageProxy) = image.use {
        val plane = image.planes[0]
        val bytes = ByteArray(plane.buffer.remaining()).also(plane.buffer::get)
        // Dòng cuối của ảnh có thể ngắn hơn các dòng trên, nên chỉ lấy phần chắc chắn đủ.
        val rows = minOf(image.height, bytes.size / plane.rowStride)
        val source = PlanarYUVLuminanceSource(bytes, plane.rowStride, rows, 0, 0, image.width, rows, false)
        val text = try {
            QRCodeReader().decode(BinaryBitmap(HybridBinarizer(source))).text
        } catch (e: ReaderException) {
            return@use
        }
        runOnUiThread { found(text) }
    }

    private fun found(text: String) {
        if (done) return
        if (hostAddress(text) == null) {
            ui.line.text = "Đây không phải mã của app Camera Host"
            return
        }
        done = true
        setResult(RESULT_OK, Intent().putExtra(FOUND, text))
        finish()
    }

    override fun onDestroy() {
        looker.shutdown()
        super.onDestroy()
    }
}
