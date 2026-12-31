package ai.bizino.camera.person

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Rect
import android.os.Build
import android.util.Log
import com.qualcomm.qti.QnnDelegate
import org.tensorflow.lite.Interpreter
import java.io.Closeable
import java.io.File
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.nio.MappedByteBuffer
import java.nio.channels.FileChannel
import kotlin.math.max

/** Cho biết trong hình có người hay không. Không nhận ra đó là ai và không giữ lại hình. Chỉ dùng từ một luồng một lúc. */
class PersonFinder private constructor(private val model: Interpreter, private val npu: QnnDelegate?) : Closeable {
    companion object {
        private const val SIDE = 320
        private const val PERSON = 0 // lớp đầu tiên trong 90 lớp của mô hình

        /** Chỉ đóng gói phần NPU đời V69: thêm mỗi đời là app nặng thêm khoảng 5 MB. */
        private val CHIPS = setOf("SM8450", "SM8475")

        /** Mở mô hình, mất chừng một giây. [npu] là false thì không thử NPU. */
        fun open(context: Context, npu: Boolean = true): PersonFinder {
            val file = context.assets.openFd("person.tflite").use { f ->
                f.createInputStream().channel.use { it.map(FileChannel.MapMode.READ_ONLY, f.startOffset, f.declaredLength) }
            }
            return (if (npu) openNpu(context, file) else null) ?: PersonFinder(Interpreter(file, Interpreter.Options().setNumThreads(1)), null)
        }

        /**
         * Lỗi trong thư viện NPU có thể đánh sập cả app, mà app sập là camera ngừng quay và không tự quay lại được.
         * Tệp đánh dấu còn nằm đó nghĩa là lần mở trước đã sập: từ đó về sau dùng CPU, tới khi cập nhật app.
         */
        private fun openNpu(context: Context, file: MappedByteBuffer): PersonFinder? {
            if (Build.VERSION.SDK_INT < 31 || Build.SOC_MODEL !in CHIPS) return null
            val installed = context.packageManager.getPackageInfo(context.packageName, 0).lastUpdateTime
            val trying = File(context.noBackupFilesDir, "dang-mo-npu-$installed")
            if (!trying.createNewFile()) return null
            var delegate: QnnDelegate? = null
            var model: Interpreter? = null
            return try {
                delegate = QnnDelegate(QnnDelegate.Options().apply {
                    setBackendType(QnnDelegate.Options.BackendType.HTP_BACKEND)
                    setSkelLibraryDir(context.applicationInfo.nativeLibraryDir)
                    setHtpPerformanceMode(QnnDelegate.Options.HtpPerformanceMode.HTP_PERFORMANCE_BALANCE)
                    setLogLevel(QnnDelegate.Options.LogLevel.LOG_LEVEL_ERROR)
                })
                model = Interpreter(file, Interpreter.Options().addDelegate(delegate))
                PersonFinder(model, delegate).also { it.score(Bitmap.createBitmap(SIDE, SIDE, Bitmap.Config.ARGB_8888)) }
            } catch (e: Throwable) { // thiếu thư viện ném Error, không phải Exception
                Log.w("PersonFinder", "không mở được NPU, dùng CPU", e)
                runCatching { model?.close() }
                runCatching { delegate?.close() }
                null
            } finally {
                trying.delete()
            }
        }
    }

    /** Đang chạy bằng NPU; false là chạy bằng CPU vì máy không có NPU dùng được. */
    val onNpu get() = npu != null

    private val small = Bitmap.createBitmap(SIDE, SIDE, Bitmap.Config.ARGB_8888)
    private val canvas = Canvas(small)
    private val smooth = Paint(Paint.FILTER_BITMAP_FLAG)
    private val pixels = IntArray(SIDE * SIDE)
    private val colors = ByteArray(SIDE * SIDE * 3)
    private val input = ByteBuffer.allocateDirect(SIDE * SIDE * 3)
    private val outputs = List(model.outputTensorCount) { ByteBuffer.allocateDirect(model.getOutputTensor(it).numBytes()).order(ByteOrder.nativeOrder()) }
    private val classes = model.getOutputTensor(scoreOutput()).shape().last()
    private val scores = outputs[scoreOutput()].asFloatBuffer()

    /** Mô hình trả hai bảng: chỗ nằm (4 số mỗi ô) và điểm của từng lớp. Chỉ cần bảng điểm. */
    private fun scoreOutput() = (0 until model.outputTensorCount).maxBy { model.getOutputTensor(it).shape().last() }

    /** Điểm có người từ 0 tới 1. [picture] phải đứng đúng chiều. */
    fun score(picture: Bitmap): Float {
        // Kéo giãn cho kín khung vuông: ngưỡng có người được đo trên hình đưa vào kiểu này.
        canvas.drawBitmap(picture, null, Rect(0, 0, SIDE, SIDE), smooth)
        small.getPixels(pixels, 0, SIDE, 0, 0, SIDE, SIDE)
        // Ghi vào mảng rồi chép một lượt: ghi thẳng từng số vào bộ đệm chậm hơn cả NPU.
        var k = 0
        for (p in pixels) {
            colors[k++] = (p shr 16).toByte()
            colors[k++] = (p shr 8).toByte()
            colors[k++] = p.toByte()
        }
        input.rewind()
        input.put(colors).rewind()
        outputs.forEach { it.rewind() }
        model.runForMultipleInputsOutputs(arrayOf(input), outputs.withIndex().associate { (i, b) -> i to b })
        var best = 0f
        for (i in PERSON until scores.capacity() step classes) best = max(best, scores.get(i))
        return best
    }

    override fun close() {
        model.close()
        npu?.close()
    }
}
